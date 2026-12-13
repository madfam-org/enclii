package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	fluentBitNamespace = "logging"
	fluentBitTarget    = `{job="fluent-bit",namespace="logging"}`
	fluentBitStorage   = `{job="fluent-bit-storage",namespace="logging"}`
	fluentBitLoki      = `{job="fluent-bit",namespace="logging",name=~"loki[.][0-9]+"}`
	maxDeliveryBody    = 128 * 1024
)

var loggingDeliverySignals = []struct{ name, expression string }{
	{"scrapeUp", "up" + fluentBitTarget},
	{"scrapedAtUnix", "timestamp(up" + fluentBitTarget + ")"},
	{"processedRecordsTotal", "fluentbit_output_proc_records_total" + fluentBitLoki},
	{"droppedRecordsTotal", "fluentbit_output_dropped_records_total" + fluentBitLoki},
	{"errorsTotal", "fluentbit_output_errors_total" + fluentBitLoki},
	{"retriesTotal", "fluentbit_output_retries_total" + fluentBitLoki},
	{"retriesFailedTotal", "fluentbit_output_retries_failed_total" + fluentBitLoki},
	{"filesystemChunks", "fluentbit_storage_fs_chunks" + fluentBitStorage},
	{"filesystemScrapedAtUnix", "timestamp(fluentbit_storage_fs_chunks" + fluentBitStorage + ")"},
}

var loggingDeliveryHTTP = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type loggingDeliverySnapshot struct {
	Namespace  string               `json:"namespace"`
	ObservedAt time.Time            `json:"observedAt"`
	Pods       []loggingDeliveryPod `json:"pods"`
}

type loggingDeliveryPod struct {
	Pod     string             `json:"pod"`
	Samples map[string]float64 `json:"samples"`
}

func (h *Handler) readLoggingDelivery(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	if len(req.Args) != 0 || len(req.Scope) != 0 {
		return operatorReadFailed(operation, "logging", "delivery", errors.New("logging delivery is a fixed platform read without arguments or scope"))
	}
	if h.config == nil || strings.TrimSpace(h.config.LoggingDeliveryPrometheusURL) == "" {
		return operatorReadUnavailable(operation, "logging", "delivery", "the fixed Prometheus service is not configured")
	}
	snapshot, err := queryLoggingDelivery(ctx, h.config.LoggingDeliveryPrometheusURL, time.Now().UTC())
	if err != nil {
		return operatorReadFailed(operation, "logging", "delivery", err)
	}
	return operatorReadSuccess(operation, "logging", "delivery", snapshot)
}

func queryLoggingDelivery(ctx context.Context, baseURL string, now time.Time) (loggingDeliverySnapshot, error) {
	endpoint, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return loggingDeliverySnapshot{}, errors.New("invalid configured Prometheus service URL")
	}
	var expressions []string
	allowedSignals := make(map[string]bool, len(loggingDeliverySignals))
	for _, signal := range loggingDeliverySignals {
		expressions = append(expressions, fmt.Sprintf(`label_replace(%s,"enclii_signal","%s","pod",".+")`, signal.expression, signal.name))
		allowedSignals[signal.name] = true
	}
	endpoint.Path = "/api/v1/query"
	endpoint.RawQuery = url.Values{
		"query":   {strings.Join(expressions, " or ")},
		"time":    {now.Format(time.RFC3339Nano)},
		"timeout": {"4s"},
	}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return loggingDeliverySnapshot{}, errors.New("could not construct the fixed Prometheus request")
	}
	response, err := loggingDeliveryHTTP.Do(request)
	if err != nil {
		return loggingDeliverySnapshot{}, errors.New("could not reach the configured Prometheus service")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return loggingDeliverySnapshot{}, fmt.Errorf("Prometheus returned HTTP %d for logging delivery", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDeliveryBody+1))
	if err != nil || len(body) > maxDeliveryBody {
		return loggingDeliverySnapshot{}, errors.New("could not read the bounded Prometheus response")
	}
	var result struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
		Data     struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric struct {
					Pod    string `json:"pod"`
					Signal string `json:"enclii_signal"`
				} `json:"metric"`
				Value []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Status != "success" ||
		len(result.Warnings) != 0 || result.Data.ResultType != "vector" || result.Data.Result == nil {
		return loggingDeliverySnapshot{}, errors.New("Prometheus returned an incomplete or invalid logging delivery vector")
	}
	observations := make(map[string]map[string]float64)
	for _, sample := range result.Data.Result {
		pod, signal := sample.Metric.Pod, sample.Metric.Signal
		if !allowedSignals[signal] || len(validation.IsDNS1123Subdomain(pod)) != 0 || len(sample.Value) != 2 {
			return loggingDeliverySnapshot{}, errors.New("Prometheus returned an unexpected logging delivery sample")
		}
		var raw string
		if err := json.Unmarshal(sample.Value[1], &raw); err != nil {
			return loggingDeliverySnapshot{}, errors.New("Prometheus returned an invalid logging delivery value")
		}
		value, err := strconv.ParseFloat(raw, 64)
		timestamp := signal == "scrapedAtUnix" || signal == "filesystemScrapedAtUnix"
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 ||
			(!timestamp && value != math.Trunc(value)) || (signal == "scrapeUp" && value > 1) {
			return loggingDeliverySnapshot{}, errors.New("Prometheus returned an invalid logging delivery value")
		}
		if observations[pod] == nil {
			observations[pod] = make(map[string]float64)
		}
		if _, duplicate := observations[pod][signal]; duplicate {
			return loggingDeliverySnapshot{}, errors.New("Prometheus returned multiple samples for the same forwarder signal")
		}
		observations[pod][signal] = value
	}
	pods := make([]loggingDeliveryPod, 0, len(observations))
	for pod, samples := range observations {
		pods = append(pods, loggingDeliveryPod{Pod: pod, Samples: samples})
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Pod < pods[j].Pod })
	return loggingDeliverySnapshot{Namespace: fluentBitNamespace, ObservedAt: now, Pods: pods}, nil
}
