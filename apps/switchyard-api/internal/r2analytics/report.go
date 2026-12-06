package r2analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxRange is the longest period Cloudflare answers for the R2 datasets.
	MaxRange = 31 * 24 * time.Hour

	// pageLimit is the row limit of Cloudflare's own R2 examples. A result of
	// exactly this many rows is reported as possibly truncated.
	pageLimit = 10000

	// hourlyChunk bounds one hour-dimension query so hour x action x status
	// stays well under pageLimit.
	hourlyChunk = 120 * time.Hour

	// windowsPerRequest is how many one-hour aliases the fallback sends per
	// request when the API has no hour dimension.
	windowsPerRequest = 24

	// maxWindowFallback bounds the fallback, which costs one request per day
	// read: a caller waits on these, so a month of them is not attempted.
	maxWindowFallback = 7 * 24 * time.Hour

	// MaxPrefixes bounds the optional per-prefix section.
	MaxPrefixes = 12

	opsDataset     = "r2OperationsAdaptiveGroups"
	storageDataset = "r2StorageAdaptiveGroups"
)

// Params selects what to read. Bucket empty means the whole account.
type Params struct {
	Bucket   string
	Since    time.Time
	Until    time.Time
	Prefixes []string
}

// Totals sums the period.
type Totals struct {
	Requests          int64   `json:"requests"`
	ClassA            int64   `json:"class_a"`
	ClassAList        int64   `json:"class_a_list"`
	ClassAWrite       int64   `json:"class_a_write"`
	ClassAOther       int64   `json:"class_a_other"`
	ClassB            int64   `json:"class_b"`
	Free              int64   `json:"free"`
	Unknown           int64   `json:"unknown_class"`
	ListShareOfClassA float64 `json:"list_share_of_class_a"`
	UserErrors        int64   `json:"user_errors"`
	InternalErrors    int64   `json:"internal_errors"`
	// ClassAPer30Days scales the period's Class A count to thirty days. It is
	// an extrapolation, not a reading.
	ClassAPer30Days int64 `json:"class_a_per_30_days_extrapolated"`
}

// ActionRow is one call type.
type ActionRow struct {
	Action   string           `json:"action"`
	Class    string           `json:"class"`
	Kind     string           `json:"kind"`
	Requests int64            `json:"requests"`
	ByStatus map[string]int64 `json:"by_status,omitempty"`
}

// StatusCodeRow is one response status code of one call type.
type StatusCodeRow struct {
	StatusCode string `json:"status_code"`
	Action     string `json:"action"`
	Class      string `json:"class"`
	Requests   int64  `json:"requests"`
}

// StatusCodeSection is the breakdown by response status code.
type StatusCodeSection struct {
	Available bool            `json:"available"`
	Detail    string          `json:"detail,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Rows      []StatusCodeRow `json:"rows,omitempty"`
}

// HourRow is one UTC hour.
type HourRow struct {
	Hour        string `json:"hour"`
	ClassA      int64  `json:"class_a"`
	ClassAList  int64  `json:"class_a_list"`
	ClassAWrite int64  `json:"class_a_write"`
	ClassB      int64  `json:"class_b"`
	Free        int64  `json:"free"`
	NotFound    int64  `json:"not_found_404"`
}

// HourOfDayRow averages every reading of one UTC hour of the day.
type HourOfDayRow struct {
	HourUTC       int     `json:"hour_utc"`
	Hours         int     `json:"hours"`
	AvgClassA     float64 `json:"avg_class_a"`
	AvgClassAList float64 `json:"avg_class_a_list"`
	AvgNotFound   float64 `json:"avg_not_found_404"`
}

// Distribution describes the hourly Class A counts.
type Distribution struct {
	Min    int64 `json:"min"`
	P10    int64 `json:"p10"`
	Median int64 `json:"median"`
	P90    int64 `json:"p90"`
	Max    int64 `json:"max"`
}

// HourlySection is the hourly shape. Method says how it was obtained:
// "hour_dimension" (one grouped query) or "hour_windows" (one filtered query
// per hour, used when the dataset has no hour dimension).
type HourlySection struct {
	Available     bool           `json:"available"`
	Method        string         `json:"method,omitempty"`
	Detail        string         `json:"detail,omitempty"`
	Truncated     bool           `json:"truncated,omitempty"`
	ClassAPerHour *Distribution  `json:"class_a_per_hour,omitempty"`
	HourOfDay     []HourOfDayRow `json:"hour_of_day,omitempty"`
	Rows          []HourRow      `json:"rows,omitempty"`
}

// StorageClassRow is one storage class of one call type.
type StorageClassRow struct {
	StorageClass string `json:"storage_class"`
	Action       string `json:"action"`
	Class        string `json:"class"`
	Requests     int64  `json:"requests"`
}

// StorageClassSection is the breakdown by storage class. Cloudflare's
// documentation does not list a storage-class field on the operations dataset,
// so this section says whether the API answered it.
type StorageClassSection struct {
	Available bool              `json:"available"`
	Detail    string            `json:"detail,omitempty"`
	Rows      []StorageClassRow `json:"rows,omitempty"`
}

// PrefixRow is the operations whose object name starts with one prefix.
type PrefixRow struct {
	Prefix      string           `json:"prefix"`
	Requests    int64            `json:"requests"`
	ClassA      int64            `json:"class_a"`
	ClassAList  int64            `json:"class_a_list"`
	ClassAWrite int64            `json:"class_a_write"`
	ByAction    map[string]int64 `json:"by_action,omitempty"`
}

// PrefixSection is the optional breakdown by key prefix. The dataset has no
// prefix dimension; this filters on the documented objectName field, and a
// listing may carry no object name at all, so ClassAUnattributed is reported.
type PrefixSection struct {
	Requested          bool        `json:"requested"`
	Offered            bool        `json:"offered"`
	Detail             string      `json:"detail,omitempty"`
	Rows               []PrefixRow `json:"rows,omitempty"`
	ClassAUnattributed int64       `json:"class_a_not_under_any_prefix,omitempty"`
}

// StorageSection is the latest storage reading of one bucket.
type StorageSection struct {
	Available     bool   `json:"available"`
	Detail        string `json:"detail,omitempty"`
	At            string `json:"at,omitempty"`
	ObjectCount   int64  `json:"object_count,omitempty"`
	PendingUpload int64  `json:"pending_multipart_uploads,omitempty"`
	PayloadBytes  int64  `json:"payload_bytes,omitempty"`
	MetadataBytes int64  `json:"metadata_bytes,omitempty"`
}

// Report is everything one read returns.
type Report struct {
	Scope          string              `json:"scope"`
	Bucket         string              `json:"bucket,omitempty"`
	Since          string              `json:"since"`
	Until          string              `json:"until"`
	Hours          float64             `json:"hours"`
	Totals         Totals              `json:"totals"`
	ByAction       []ActionRow         `json:"by_action"`
	ByStatusCode   StatusCodeSection   `json:"by_status_code"`
	Hourly         HourlySection       `json:"hourly"`
	ByStorageClass StorageClassSection `json:"by_storage_class"`
	ByPrefix       PrefixSection       `json:"by_prefix"`
	Storage        StorageSection      `json:"storage"`
	Notes          []string            `json:"notes"`
}

type group struct {
	Sum struct {
		Requests int64 `json:"requests"`
	} `json:"sum"`
	Dimensions map[string]any `json:"dimensions"`
}

func dim(g group, name string) string {
	switch v := g.Dimensions[name].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

// ValidatePrefix accepts a literal key prefix. The filter is a LIKE pattern,
// so the two wildcard characters are refused rather than silently matching
// more than was asked.
func ValidatePrefix(prefix string) error {
	switch {
	case prefix == "":
		return errors.New("a prefix cannot be empty")
	case len(prefix) > 200:
		return errors.New("a prefix is at most 200 characters")
	case strings.ContainsAny(prefix, "%_\\"):
		return fmt.Errorf("prefix %q contains a pattern character (%%, _ or \\); only literal prefixes are read", prefix)
	}
	return nil
}

// Validate checks the request before anything is sent to Cloudflare.
func (p Params) Validate() error {
	if p.Since.IsZero() || p.Until.IsZero() {
		return errors.New("since and until are required")
	}
	if !p.Until.After(p.Since) {
		return errors.New("until must be after since")
	}
	if p.Until.Sub(p.Since) > MaxRange {
		return errors.New("Cloudflare answers R2 metrics for at most 31 days per read")
	}
	if len(p.Prefixes) > MaxPrefixes {
		return fmt.Errorf("at most %d prefixes per read", MaxPrefixes)
	}
	for i, prefix := range p.Prefixes {
		if err := ValidatePrefix(prefix); err != nil {
			return err
		}
		// Overlapping prefixes would count the same operations twice.
		for j, other := range p.Prefixes {
			if i != j && strings.HasPrefix(prefix, other) {
				return fmt.Errorf("prefix %q is inside prefix %q; pass prefixes that do not overlap", prefix, other)
			}
		}
	}
	return nil
}

// opsSelection renders one aliased selection of the operations dataset.
// start and end are inlined RFC 3339 literals when given, else the $start and
// $end variables; extra is appended to the filter.
func opsSelection(alias string, dims []string, bucket bool, start, end, extra string) string {
	startExpr, endExpr := "$start", "$end"
	if start != "" {
		startExpr, endExpr = strconv.Quote(start), strconv.Quote(end)
	}
	filter := fmt.Sprintf("datetime_geq: %s, datetime_lt: %s", startExpr, endExpr)
	if bucket {
		filter += ", bucketName: $bucket"
	}
	if extra != "" {
		filter += ", " + extra
	}
	selection := "sum { requests }"
	if len(dims) > 0 {
		selection += " dimensions { " + strings.Join(dims, " ") + " }"
	}
	return fmt.Sprintf("    %s: %s(limit: %d, filter: {%s}) { %s }\n", alias, opsDataset, pageLimit, filter, selection)
}

func wrapQuery(name string, declarations []string, selections string) string {
	decl := append([]string{"$accountTag: string!"}, declarations...)
	return fmt.Sprintf("query %s(%s) {\n  viewer { accounts(filter: {accountTag: $accountTag}) {\n%s  } }\n}",
		name, strings.Join(decl, ", "), selections)
}

func (p Params) baseVars(start, end time.Time) (map[string]any, []string) {
	vars := map[string]any{"start": start.UTC().Format(time.RFC3339), "end": end.UTC().Format(time.RFC3339)}
	decl := []string{"$start: Time", "$end: Time"}
	if p.Bucket != "" {
		vars["bucket"] = p.Bucket
		decl = append(decl, "$bucket: string")
	}
	return vars, decl
}

// groups runs one grouped query of the operations dataset over [start, end).
func (c *Client) groups(ctx context.Context, p Params, name string, dims []string, start, end time.Time) ([]group, error) {
	vars, decl := p.baseVars(start, end)
	doc := wrapQuery(name, decl, opsSelection("g", dims, p.Bucket != "", "", "", ""))
	account, err := c.query(ctx, doc, vars)
	if err != nil {
		return nil, err
	}
	return decodeGroups(account["g"])
}

func decodeGroups(raw json.RawMessage) ([]group, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []group
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode analytics rows: %w", err)
	}
	return out, nil
}

// BuildReport reads the period. The by-call-type totals are required; every
// other section is tried on its own and reports why it is missing.
func BuildReport(ctx context.Context, c *Client, p Params) (*Report, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	p.Since, p.Until = p.Since.UTC(), p.Until.UTC()
	report := &Report{
		Scope:  "account",
		Bucket: p.Bucket,
		Since:  p.Since.Format(time.RFC3339),
		Until:  p.Until.Format(time.RFC3339),
		Hours:  p.Until.Sub(p.Since).Hours(),
		Notes: []string{
			"classes follow Cloudflare's R2 pricing page; a call type it does not list is counted as unknown_class",
			"counts include failed requests; Cloudflare bills some failures and not others, so the invoice can be lower",
			"Cloudflare's R2 operations dataset has no key-prefix dimension; by_prefix filters on the object name and is only read when prefixes are passed",
		},
	}
	if p.Bucket != "" {
		report.Scope = "bucket"
	}

	rows, err := c.groups(ctx, p, "R2ByAction", []string{"actionType", "actionStatus"}, p.Since, p.Until)
	if err != nil {
		return nil, err
	}
	report.ByAction, report.Totals = summarizeActions(rows, p.Until.Sub(p.Since))
	if len(rows) >= pageLimit {
		report.Notes = append(report.Notes, "the by-call-type query returned the row limit; totals may be incomplete")
	}

	// The remaining sections are independent of each other and each writes
	// its own field, so they are read at once: a caller waits on this read,
	// and one slow section must not cost the others.
	classA := report.Totals.ClassA
	var wg sync.WaitGroup
	for _, section := range []func(){
		func() { report.ByStatusCode = c.statusCodes(ctx, p) },
		func() { report.Hourly = c.hourly(ctx, p) },
		func() { report.ByStorageClass = c.storageClasses(ctx, p) },
		func() { report.ByPrefix = c.prefixes(ctx, p, classA) },
		func() { report.Storage = c.storage(ctx, p) },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			section()
		}()
	}
	wg.Wait()
	return report, nil
}

func summarizeActions(rows []group, period time.Duration) ([]ActionRow, Totals) {
	byAction := map[string]*ActionRow{}
	var totals Totals
	for _, g := range rows {
		action, status, n := dim(g, "actionType"), dim(g, "actionStatus"), g.Sum.Requests
		row := byAction[action]
		if row == nil {
			row = &ActionRow{Action: action, Class: ClassOf(action), Kind: KindOf(action), ByStatus: map[string]int64{}}
			byAction[action] = row
		}
		row.Requests += n
		if status != "" {
			row.ByStatus[status] += n
		}
		totals.Requests += n
		switch status {
		case "userError":
			totals.UserErrors += n
		case "internalError":
			totals.InternalErrors += n
		}
		addToClassTotals(&totals, action, n)
	}
	out := make([]ActionRow, 0, len(byAction))
	for _, row := range byAction {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Requests != out[j].Requests {
			return out[i].Requests > out[j].Requests
		}
		return out[i].Action < out[j].Action
	})
	if totals.ClassA > 0 {
		totals.ListShareOfClassA = round4(float64(totals.ClassAList) / float64(totals.ClassA))
	}
	if period > 0 {
		totals.ClassAPer30Days = int64(float64(totals.ClassA) * (30 * 24 * float64(time.Hour)) / float64(period))
	}
	return out, totals
}

func addToClassTotals(t *Totals, action string, n int64) {
	switch ClassOf(action) {
	case ClassA:
		t.ClassA += n
		switch KindOf(action) {
		case KindList:
			t.ClassAList += n
		case KindWrite:
			t.ClassAWrite += n
		default:
			t.ClassAOther += n
		}
	case ClassB:
		t.ClassB += n
	case ClassFree:
		t.Free += n
	default:
		t.Unknown += n
	}
}

func round4(v float64) float64 { return float64(int64(v*10000+0.5)) / 10000 }

func sectionDetail(err error) string {
	var qe *QueryError
	if errors.As(err, &qe) {
		return "Cloudflare did not answer this breakdown: " + strings.Join(qe.Messages, "; ") + fmt.Sprintf(" (HTTP %d)", qe.Status)
	}
	return err.Error()
}

func (c *Client) statusCodes(ctx context.Context, p Params) StatusCodeSection {
	rows, err := c.groups(ctx, p, "R2ByStatusCode", []string{"responseStatusCode", "actionType"}, p.Since, p.Until)
	if err != nil {
		return StatusCodeSection{Detail: sectionDetail(err)}
	}
	section := StatusCodeSection{Available: true, Truncated: len(rows) >= pageLimit}
	for _, g := range rows {
		action := dim(g, "actionType")
		section.Rows = append(section.Rows, StatusCodeRow{
			StatusCode: dim(g, "responseStatusCode"), Action: action, Class: ClassOf(action), Requests: g.Sum.Requests,
		})
	}
	sort.Slice(section.Rows, func(i, j int) bool {
		a, b := section.Rows[i], section.Rows[j]
		if a.Requests != b.Requests {
			return a.Requests > b.Requests
		}
		if a.StatusCode != b.StatusCode {
			return a.StatusCode < b.StatusCode
		}
		return a.Action < b.Action
	})
	return section
}

func (c *Client) storageClasses(ctx context.Context, p Params) StorageClassSection {
	rows, err := c.groups(ctx, p, "R2ByStorageClass", []string{"storageClass", "actionType"}, p.Since, p.Until)
	if err != nil {
		return StorageClassSection{Detail: "Cloudflare's documentation lists no storage-class field on the operations dataset. " + sectionDetail(err)}
	}
	section := StorageClassSection{Available: true}
	for _, g := range rows {
		action := dim(g, "actionType")
		section.Rows = append(section.Rows, StorageClassRow{
			StorageClass: dim(g, "storageClass"), Action: action, Class: ClassOf(action), Requests: g.Sum.Requests,
		})
	}
	sort.Slice(section.Rows, func(i, j int) bool {
		a, b := section.Rows[i], section.Rows[j]
		if a.Requests != b.Requests {
			return a.Requests > b.Requests
		}
		if a.StorageClass != b.StorageClass {
			return a.StorageClass < b.StorageClass
		}
		return a.Action < b.Action
	})
	return section
}

// hourly tries the hour dimension first and falls back to one filtered window
// per hour, which uses documented fields only.
func (c *Client) hourly(ctx context.Context, p Params) HourlySection {
	start := p.Since.Truncate(time.Hour)
	if start.Before(p.Since) {
		start = start.Add(time.Hour)
	}
	end := p.Until.Truncate(time.Hour)
	if !end.After(start) {
		return HourlySection{Detail: "the period holds no whole UTC hour"}
	}
	hours := map[time.Time]*HourRow{}
	truncated, dimErr := c.hourlyByDimension(ctx, p, start, end, hours)
	method := "hour_dimension"
	var detail string
	if dimErr != nil {
		// Only a refusal of the dimension itself is worth a second attempt
		// with documented fields. A rejected token, a rate limit or a server
		// fault would fail the same way, many requests later.
		var qe *QueryError
		if !errors.As(dimErr, &qe) || !qe.Unsupported() {
			return HourlySection{Detail: sectionDetail(dimErr)}
		}
		if end.Sub(start) > maxWindowFallback {
			return HourlySection{Detail: "the dataset refused an hour dimension, and reading each hour with its own time filter is limited to 7 days: narrow the period. " + sectionDetail(dimErr)}
		}
		hours = map[time.Time]*HourRow{}
		method = "hour_windows"
		detail = "the dataset refused an hour dimension, so each hour was read with its own time filter. " + sectionDetail(dimErr)
		var winErr error
		truncated, winErr = c.hourlyByWindows(ctx, p, start, end, hours)
		if winErr != nil {
			return HourlySection{Detail: sectionDetail(winErr)}
		}
	}
	section := HourlySection{Available: true, Method: method, Detail: detail, Truncated: truncated}
	for t := start; t.Before(end); t = t.Add(time.Hour) {
		row := hours[t]
		if row == nil {
			row = &HourRow{}
		}
		row.Hour = t.Format(time.RFC3339)
		section.Rows = append(section.Rows, *row)
	}
	section.ClassAPerHour, section.HourOfDay = hourlyShape(section.Rows, start)
	return section
}

func addHour(hours map[time.Time]*HourRow, t time.Time, action, statusCode string, n int64) {
	row := hours[t]
	if row == nil {
		row = &HourRow{}
		hours[t] = row
	}
	switch ClassOf(action) {
	case ClassA:
		row.ClassA += n
		switch KindOf(action) {
		case KindList:
			row.ClassAList += n
		case KindWrite:
			row.ClassAWrite += n
		}
	case ClassB:
		row.ClassB += n
	case ClassFree:
		row.Free += n
	}
	if statusCode == "404" {
		row.NotFound += n
	}
}

func (c *Client) hourlyByDimension(ctx context.Context, p Params, start, end time.Time, hours map[time.Time]*HourRow) (bool, error) {
	truncated := false
	for from := start; from.Before(end); from = from.Add(hourlyChunk) {
		to := from.Add(hourlyChunk)
		if to.After(end) {
			to = end
		}
		rows, err := c.groups(ctx, p, "R2Hourly", []string{"datetimeHour", "actionType", "responseStatusCode"}, from, to)
		if err != nil {
			return false, err
		}
		truncated = truncated || len(rows) >= pageLimit
		for _, g := range rows {
			t, err := time.Parse(time.RFC3339, dim(g, "datetimeHour"))
			if err != nil {
				return false, fmt.Errorf("unreadable hour %q in the analytics answer", dim(g, "datetimeHour"))
			}
			addHour(hours, t.UTC().Truncate(time.Hour), dim(g, "actionType"), dim(g, "responseStatusCode"), g.Sum.Requests)
		}
	}
	return truncated, nil
}

func (c *Client) hourlyByWindows(ctx context.Context, p Params, start, end time.Time, hours map[time.Time]*HourRow) (bool, error) {
	truncated := false
	for from := start; from.Before(end); from = from.Add(windowsPerRequest * time.Hour) {
		var selections strings.Builder
		aliases := map[string]time.Time{}
		for i := 0; i < windowsPerRequest; i++ {
			t := from.Add(time.Duration(i) * time.Hour)
			if !t.Before(end) {
				break
			}
			alias := fmt.Sprintf("w%02d", i)
			aliases[alias] = t
			selections.WriteString(opsSelection(alias, []string{"actionType", "responseStatusCode"}, p.Bucket != "",
				t.Format(time.RFC3339), t.Add(time.Hour).Format(time.RFC3339), ""))
		}
		vars := map[string]any{}
		var decl []string
		if p.Bucket != "" {
			vars["bucket"] = p.Bucket
			decl = append(decl, "$bucket: string")
		}
		account, err := c.query(ctx, wrapQuery("R2HourWindows", decl, selections.String()), vars)
		if err != nil {
			return false, err
		}
		for alias, t := range aliases {
			rows, err := decodeGroups(account[alias])
			if err != nil {
				return false, err
			}
			truncated = truncated || len(rows) >= pageLimit
			for _, g := range rows {
				addHour(hours, t, dim(g, "actionType"), dim(g, "responseStatusCode"), g.Sum.Requests)
			}
		}
	}
	return truncated, nil
}

func hourlyShape(rows []HourRow, start time.Time) (*Distribution, []HourOfDayRow) {
	if len(rows) == 0 {
		return nil, nil
	}
	values := make([]int64, 0, len(rows))
	type acc struct {
		hours                 int
		classA, list, missing int64
	}
	byHour := map[int]*acc{}
	for i, row := range rows {
		values = append(values, row.ClassA)
		h := start.Add(time.Duration(i) * time.Hour).Hour()
		a := byHour[h]
		if a == nil {
			a = &acc{}
			byHour[h] = a
		}
		a.hours++
		a.classA += row.ClassA
		a.list += row.ClassAList
		a.missing += row.NotFound
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	at := func(q float64) int64 { return values[int(q*float64(len(values)-1)+0.5)] }
	dist := &Distribution{Min: values[0], P10: at(0.10), Median: at(0.50), P90: at(0.90), Max: values[len(values)-1]}
	hourOfDay := make([]HourOfDayRow, 0, len(byHour))
	for h := 0; h < 24; h++ {
		a := byHour[h]
		if a == nil {
			continue
		}
		n := float64(a.hours)
		hourOfDay = append(hourOfDay, HourOfDayRow{
			HourUTC: h, Hours: a.hours,
			AvgClassA:     round1(float64(a.classA) / n),
			AvgClassAList: round1(float64(a.list) / n),
			AvgNotFound:   round1(float64(a.missing) / n),
		})
	}
	return dist, hourOfDay
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

func (c *Client) prefixes(ctx context.Context, p Params, classATotal int64) PrefixSection {
	if len(p.Prefixes) == 0 {
		return PrefixSection{Detail: "no prefixes were passed; the dataset has no key-prefix dimension to group by"}
	}
	vars, decl := p.baseVars(p.Since, p.Until)
	var selections strings.Builder
	for i, prefix := range p.Prefixes {
		name := fmt.Sprintf("p%d", i)
		vars[name] = prefix + "%"
		decl = append(decl, "$"+name+": string")
		selections.WriteString(opsSelection(name, []string{"actionType"}, p.Bucket != "", "", "", "objectName_like: $"+name))
	}
	account, err := c.query(ctx, wrapQuery("R2ByPrefix", decl, selections.String()), vars)
	if err != nil {
		return PrefixSection{Requested: true, Detail: "a breakdown by key prefix is not offered. " + sectionDetail(err)}
	}
	section := PrefixSection{Requested: true, Offered: true,
		Detail: "filtered on the object name of each operation; a listing may carry no object name, so compare class_a_not_under_any_prefix"}
	var attributed int64
	for i, prefix := range p.Prefixes {
		rows, err := decodeGroups(account[fmt.Sprintf("p%d", i)])
		if err != nil {
			return PrefixSection{Requested: true, Detail: err.Error()}
		}
		row := PrefixRow{Prefix: prefix, ByAction: map[string]int64{}}
		var t Totals
		for _, g := range rows {
			action := dim(g, "actionType")
			row.ByAction[action] += g.Sum.Requests
			row.Requests += g.Sum.Requests
			addToClassTotals(&t, action, g.Sum.Requests)
		}
		row.ClassA, row.ClassAList, row.ClassAWrite = t.ClassA, t.ClassAList, t.ClassAWrite
		attributed += row.ClassA
		section.Rows = append(section.Rows, row)
	}
	section.ClassAUnattributed = classATotal - attributed
	return section
}

func (c *Client) storage(ctx context.Context, p Params) StorageSection {
	if p.Bucket == "" {
		return StorageSection{Detail: "storage is read per bucket; pass a bucket"}
	}
	doc := wrapQuery("R2Storage", []string{"$start: Time", "$end: Time", "$bucket: string"},
		fmt.Sprintf("    s: %s(limit: 1, filter: {datetime_geq: $start, datetime_leq: $end, bucketName: $bucket}, orderBy: [datetime_DESC]) { max { objectCount uploadCount payloadSize metadataSize } dimensions { datetime } }\n", storageDataset))
	account, err := c.query(ctx, doc, map[string]any{
		"start":  p.Until.Add(-48 * time.Hour).Format(time.RFC3339),
		"end":    p.Until.Format(time.RFC3339),
		"bucket": p.Bucket,
	})
	if err != nil {
		return StorageSection{Detail: sectionDetail(err)}
	}
	var rows []struct {
		Max struct {
			ObjectCount  int64 `json:"objectCount"`
			UploadCount  int64 `json:"uploadCount"`
			PayloadSize  int64 `json:"payloadSize"`
			MetadataSize int64 `json:"metadataSize"`
		} `json:"max"`
		Dimensions struct {
			Datetime string `json:"datetime"`
		} `json:"dimensions"`
	}
	if raw := account["s"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &rows); err != nil {
			return StorageSection{Detail: "decode storage rows: " + err.Error()}
		}
	}
	if len(rows) == 0 {
		return StorageSection{Detail: "Cloudflare returned no storage reading for the last 48 hours of the period"}
	}
	return StorageSection{
		Available: true, At: rows[0].Dimensions.Datetime,
		ObjectCount: rows[0].Max.ObjectCount, PendingUpload: rows[0].Max.UploadCount,
		PayloadBytes: rows[0].Max.PayloadSize, MetadataBytes: rows[0].Max.MetadataSize,
	}
}
