package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoggingDeliveryProjectsOnlyFixedSamples(t *testing.T) {
	const body = `{"status":"success","data":{"resultType":"vector","result":[
		{"metric":{"pod":"fluent-bit-z","enclii_signal":"scrapeUp","instance":"private-address-sentinel"},"value":[10,"0"]},
		{"metric":{"pod":"fluent-bit-a","enclii_signal":"scrapeUp"},"value":[10,"1"]},
		{"metric":{"pod":"fluent-bit-a","enclii_signal":"scrapedAtUnix"},"value":[10,"9.2"]},
		{"metric":{"pod":"fluent-bit-a","enclii_signal":"processedRecordsTotal"},"value":[10,"42"]},
		{"metric":{"pod":"fluent-bit-a","enclii_signal":"filesystemChunks"},"value":[10,"0"]},
		{"metric":{"pod":"fluent-bit-a","enclii_signal":"filesystemScrapedAtUnix"},"value":[10,"8.7"]}
	]}}`
	prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/query", r.URL.Path)
		query := r.URL.Query().Get("query")
		assert.Contains(t, query, `timestamp(up{job="fluent-bit",namespace="logging"})`)
		assert.Contains(t, query, `fluentbit_output_proc_records_total{job="fluent-bit",namespace="logging",name=~"loki[.][0-9]+"}`)
		assert.Contains(t, query, `fluentbit_storage_fs_chunks{job="fluent-bit-storage",namespace="logging"}`)
		assert.Contains(t, query, `timestamp(fluentbit_storage_fs_chunks{job="fluent-bit-storage",namespace="logging"})`)
		assert.Equal(t, "4s", r.URL.Query().Get("timeout"))
		assert.NotEmpty(t, r.URL.Query().Get("time"))
		fmt.Fprint(w, body)
	}))
	t.Cleanup(prometheus.Close)

	h := &Handler{config: &config.Config{LoggingDeliveryPrometheusURL: prometheus.URL}}
	engine := gin.New()
	engine.POST("/v1/ops/:domain/:action", h.HandleOpsOperation)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/ops/logging/delivery", strings.NewReader(`{"dry_run":true}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"status":"succeeded"`)
	require.NotContains(t, w.Body.String(), "private-address-sentinel")
	require.Contains(t, w.Body.String(), `"pod":"fluent-bit-a","samples":{"filesystemChunks":0,"filesystemScrapedAtUnix":8.7,"processedRecordsTotal":42,"scrapeUp":1,"scrapedAtUnix":9.2}`)
	require.Contains(t, w.Body.String(), `"pod":"fluent-bit-z","samples":{"scrapeUp":0}`)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/ops/logging/delivery", strings.NewReader(`{"dry_run":true,"args":{"query":"unexpected"}}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	require.Contains(t, w.Body.String(), `"status":"failed"`)
	require.NotContains(t, w.Body.String(), "unexpected")
}

func TestLoggingDeliveryDoesNotInventMissingSamples(t *testing.T) {
	prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}))
	t.Cleanup(prometheus.Close)
	now := time.Unix(100, 0).UTC()
	got, err := queryLoggingDelivery(t.Context(), prometheus.URL, now)
	require.NoError(t, err)
	require.Equal(t, loggingDeliverySnapshot{Namespace: "logging", ObservedAt: now, Pods: []loggingDeliveryPod{}}, got)
}

func TestLoggingDeliveryRejectsUnusablePrometheusResponses(t *testing.T) {
	const sample = `{"metric":{"pod":"fluent-bit-a","enclii_signal":"scrapeUp"},"value":[10,"1"]}`
	vector := func(samples string) string {
		return `{"status":"success","data":{"resultType":"vector","result":[` + samples + `]}}`
	}
	tests := map[string]string{
		"duplicate signal": vector(sample + "," + sample),
		"missing result":   `{"status":"success","data":{"resultType":"vector"}}`,
		"warning":          `{"status":"success","warnings":["private-warning"],"data":{"resultType":"vector","result":[]}}`,
		"unknown signal":   vector(strings.Replace(sample, "scrapeUp", "other", 1)),
		"nonfinite value":  vector(strings.Replace(sample, `"1"`, `"NaN"`, 1)),
		"oversized body":   strings.Repeat(" ", maxDeliveryBody+1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, body)
			}))
			t.Cleanup(prometheus.Close)
			got, err := queryLoggingDelivery(t.Context(), prometheus.URL, time.Now())
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-warning")
			require.Empty(t, got)
		})
	}
}
