package r2analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	stubToken   = "analytics-token-fixture"
	stubAccount = "acct-fixture"
	stubBucket  = "backups-fixture"
)

// cfStub answers the slice of the GraphQL Analytics API the reader uses. The
// refusals are switches, so "Cloudflare does not offer this" is a tested path
// and not a hope.
type cfStub struct {
	mu               sync.Mutex // the sections query concurrently
	slowStorageClass time.Duration
	server           *httptest.Server
	refuseHourDim    bool
	refuseStorageCls bool
	refuseLike       bool
	unauthorized     bool
	rateLimitHourly  bool
	noAccount        bool
	queries          []string
	variables        []map[string]any
}

var windowAlias = regexp.MustCompile(`(w\d\d): r2OperationsAdaptiveGroups`)
var prefixAlias = regexp.MustCompile(`(p\d+): r2OperationsAdaptiveGroups`)

func groupJSON(requests int64, dims map[string]any) map[string]any {
	return map[string]any{"sum": map[string]any{"requests": requests}, "dimensions": dims}
}

func newCFStub(t *testing.T) *cfStub {
	t.Helper()
	s := &cfStub{}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+stubToken {
			t.Errorf("the token travels as a bearer header, got %q", got)
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		s.mu.Lock()
		s.queries = append(s.queries, body.Query)
		s.variables = append(s.variables, body.Variables)
		s.mu.Unlock()
		if body.Variables["accountTag"] != stubAccount {
			t.Errorf("accountTag variable missing: %v", body.Variables)
		}
		refuse := func(status int, message string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []map[string]any{{"message": message}}})
		}
		answer := func(account map[string]any) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":   map[string]any{"viewer": map[string]any{"accounts": []any{account}}},
				"errors": nil,
			})
		}
		q := body.Query
		switch {
		case s.unauthorized:
			refuse(http.StatusForbidden, "not authorized for that account")
		case s.noAccount:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"viewer": map[string]any{"accounts": []any{}}}, "errors": nil})
		case strings.Contains(q, "query Probe"):
			answer(map[string]any{"probe": []any{groupJSON(1, nil)}})
		case strings.Contains(q, "query R2ByAction"):
			answer(map[string]any{"g": []any{
				groupJSON(900, map[string]any{"actionType": "ListObjects", "actionStatus": "success"}),
				groupJSON(40, map[string]any{"actionType": "PutObject", "actionStatus": "success"}),
				groupJSON(10, map[string]any{"actionType": "PutObject", "actionStatus": "userError"}),
				groupJSON(300, map[string]any{"actionType": "HeadObject", "actionStatus": "userError"}),
				groupJSON(200, map[string]any{"actionType": "GetObject", "actionStatus": "success"}),
				groupJSON(50, map[string]any{"actionType": "DeleteObject", "actionStatus": "success"}),
				groupJSON(7, map[string]any{"actionType": "ListObjectsV9", "actionStatus": "success"}),
			}})
		case strings.Contains(q, "query R2ByStatusCode"):
			answer(map[string]any{"g": []any{
				groupJSON(300, map[string]any{"responseStatusCode": 404, "actionType": "HeadObject"}),
				groupJSON(900, map[string]any{"responseStatusCode": 200, "actionType": "ListObjects"}),
			}})
		case strings.Contains(q, "query R2ByStorageClass"):
			if s.slowStorageClass > 0 {
				select {
				case <-time.After(s.slowStorageClass):
				case <-r.Context().Done():
					return
				}
			}
			if s.refuseStorageCls {
				refuse(http.StatusOK, `unknown field "storageClass"`)
				return
			}
			answer(map[string]any{"g": []any{
				groupJSON(900, map[string]any{"storageClass": "Standard", "actionType": "ListObjects"}),
			}})
		case strings.Contains(q, "query R2Hourly"):
			if s.rateLimitHourly {
				refuse(http.StatusTooManyRequests, "rate limiter budget depleted")
				return
			}
			if s.refuseHourDim {
				refuse(http.StatusOK, `unknown field "datetimeHour"`)
				return
			}
			start, _ := time.Parse(time.RFC3339, body.Variables["start"].(string))
			end, _ := time.Parse(time.RFC3339, body.Variables["end"].(string))
			var rows []any
			for t0 := start; t0.Before(end); t0 = t0.Add(time.Hour) {
				hour := t0.Format(time.RFC3339)
				rows = append(rows,
					groupJSON(100, map[string]any{"datetimeHour": hour, "actionType": "ListObjects", "responseStatusCode": 200}),
					groupJSON(5, map[string]any{"datetimeHour": hour, "actionType": "PutObject", "responseStatusCode": 200}))
				if t0.Hour() == 3 {
					rows = append(rows,
						groupJSON(400, map[string]any{"datetimeHour": hour, "actionType": "ListObjects", "responseStatusCode": 200}),
						groupJSON(30, map[string]any{"datetimeHour": hour, "actionType": "HeadObject", "responseStatusCode": 404}))
				}
			}
			answer(map[string]any{"g": rows})
		case strings.Contains(q, "query R2HourWindows"):
			account := map[string]any{}
			for _, m := range windowAlias.FindAllStringSubmatch(q, -1) {
				account[m[1]] = []any{
					groupJSON(100, map[string]any{"actionType": "ListObjects", "responseStatusCode": 200}),
					groupJSON(2, map[string]any{"actionType": "HeadObject", "responseStatusCode": 404}),
				}
			}
			answer(account)
		case strings.Contains(q, "query R2ByPrefix"):
			if s.refuseLike {
				refuse(http.StatusOK, `unknown arg objectName_like`)
				return
			}
			account := map[string]any{}
			for _, m := range prefixAlias.FindAllStringSubmatch(q, -1) {
				account[m[1]] = []any{
					groupJSON(20, map[string]any{"actionType": "PutObject"}),
					groupJSON(15, map[string]any{"actionType": "GetObject"}),
				}
			}
			answer(account)
		case strings.Contains(q, "query R2Storage"):
			answer(map[string]any{"s": []any{map[string]any{
				"max":        map[string]any{"objectCount": 453010, "uploadCount": 3, "payloadSize": 459000000000, "metadataSize": 1200},
				"dimensions": map[string]any{"datetime": "2026-12-05T00:00:00Z"},
			}}})
		default:
			t.Errorf("unexpected query: %s", q)
			refuse(http.StatusBadRequest, "unexpected query")
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *cfStub) client() *Client { return NewClient(stubToken, stubAccount, s.server.URL) }

func twoDays() Params {
	until := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	return Params{Bucket: stubBucket, Since: until.Add(-48 * time.Hour), Until: until}
}

func TestBuildReportSplitsClassAIntoListAndWrite(t *testing.T) {
	s := newCFStub(t)
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)

	assert.Equal(t, "bucket", report.Scope)
	assert.Equal(t, stubBucket, report.Bucket)
	assert.Equal(t, 48.0, report.Hours)
	tot := report.Totals
	assert.EqualValues(t, 1507, tot.Requests)
	assert.EqualValues(t, 950, tot.ClassA, "ListObjects and PutObject, whatever their status")
	assert.EqualValues(t, 900, tot.ClassAList)
	assert.EqualValues(t, 50, tot.ClassAWrite)
	assert.EqualValues(t, 500, tot.ClassB)
	assert.EqualValues(t, 50, tot.Free)
	assert.EqualValues(t, 7, tot.Unknown, "a call type the pricing page does not list is never folded into a class")
	assert.InDelta(t, 0.9474, tot.ListShareOfClassA, 0.0001)
	assert.EqualValues(t, 310, tot.UserErrors)
	assert.EqualValues(t, 950*15, tot.ClassAPer30Days, "two days scaled to thirty")

	require.NotEmpty(t, report.ByAction)
	assert.Equal(t, "ListObjects", report.ByAction[0].Action, "largest first")
	assert.Equal(t, ClassA, report.ByAction[0].Class)
	assert.Equal(t, KindList, report.ByAction[0].Kind)
	var put ActionRow
	for _, row := range report.ByAction {
		if row.Action == "PutObject" {
			put = row
		}
	}
	assert.EqualValues(t, 50, put.Requests)
	assert.Equal(t, map[string]int64{"success": 40, "userError": 10}, put.ByStatus)

	require.True(t, report.ByStatusCode.Available)
	assert.Equal(t, "200", report.ByStatusCode.Rows[0].StatusCode, "a numeric status code is rendered as text")
	assert.Equal(t, "404", report.ByStatusCode.Rows[1].StatusCode)

	require.True(t, report.Storage.Available)
	assert.EqualValues(t, 453010, report.Storage.ObjectCount)
	assert.EqualValues(t, 3, report.Storage.PendingUpload)

	for i, vars := range s.variables {
		if strings.Contains(s.queries[i], "$bucket") {
			assert.Equal(t, stubBucket, vars["bucket"], "the bucket is a variable, never spliced into the query")
		}
		assert.NotContains(t, s.queries[i], stubBucket)
	}
	raw, err := json.Marshal(report)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), stubToken, "the report never carries the token")
}

func TestBuildReportAccountScopeDeclaresNoBucketVariable(t *testing.T) {
	s := newCFStub(t)
	p := twoDays()
	p.Bucket = ""
	report, err := BuildReport(context.Background(), s.client(), p)
	require.NoError(t, err)
	assert.Equal(t, "account", report.Scope)
	assert.False(t, report.Storage.Available, "storage is read per bucket")
	for _, q := range s.queries {
		assert.NotContains(t, q, "$bucket", "an unused variable is a GraphQL validation error")
	}
}

func TestHourlyShapeFromTheHourDimension(t *testing.T) {
	s := newCFStub(t)
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	h := report.Hourly
	require.True(t, h.Available, h.Detail)
	assert.Equal(t, "hour_dimension", h.Method)
	require.Len(t, h.Rows, 48)
	assert.Equal(t, "2026-12-03T00:00:00Z", h.Rows[0].Hour)
	assert.EqualValues(t, 105, h.Rows[0].ClassA)
	assert.EqualValues(t, 505, h.Rows[3].ClassA, "the 03:00 block")
	assert.EqualValues(t, 500, h.Rows[3].ClassAList)
	assert.EqualValues(t, 30, h.Rows[3].NotFound)
	require.NotNil(t, h.ClassAPerHour)
	assert.EqualValues(t, 105, h.ClassAPerHour.Median, "the floor")
	assert.EqualValues(t, 505, h.ClassAPerHour.Max)
	require.Len(t, h.HourOfDay, 24)
	assert.Equal(t, 3, h.HourOfDay[3].HourUTC)
	assert.Equal(t, 2, h.HourOfDay[3].Hours)
	assert.Equal(t, 505.0, h.HourOfDay[3].AvgClassA)
	assert.Equal(t, 30.0, h.HourOfDay[3].AvgNotFound)
}

func TestHourlyFallsBackToOneWindowPerHourWhenTheDimensionIsRefused(t *testing.T) {
	s := newCFStub(t)
	s.refuseHourDim = true
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	h := report.Hourly
	require.True(t, h.Available, h.Detail)
	assert.Equal(t, "hour_windows", h.Method)
	assert.Contains(t, h.Detail, "refused an hour dimension")
	require.Len(t, h.Rows, 48)
	assert.EqualValues(t, 100, h.Rows[0].ClassA)
	assert.EqualValues(t, 2, h.Rows[0].NotFound)
	windows := 0
	for _, q := range s.queries {
		if strings.Contains(q, "query R2HourWindows") {
			windows++
			assert.Contains(t, q, `datetime_geq: "2026-12-0`, "window bounds are generated literals")
		}
	}
	assert.Equal(t, 2, windows, "48 hours in requests of 24 windows")
}

func TestHourlyFallbackIsOnlyForARefusedDimensionAndIsBounded(t *testing.T) {
	s := newCFStub(t)
	s.refuseHourDim = true
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	assert.Contains(t, report.Hourly.Detail, `unknown field "datetimeHour"`, "Cloudflare's own answer is kept")

	// A rate limit is not a missing dimension: no fallback, and the reason is reported.
	s.refuseHourDim, s.rateLimitHourly = false, true
	before := len(s.queries)
	report, err = BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	assert.False(t, report.Hourly.Available)
	assert.Contains(t, report.Hourly.Detail, "rate limiter budget depleted")
	for _, q := range s.queries[before:] {
		assert.NotContains(t, q, "query R2HourWindows", "a rate limit must not trigger dozens more requests")
	}

	// The fallback costs a request per day, so it is not attempted for a month.
	s.refuseHourDim, s.rateLimitHourly = true, false
	month := twoDays()
	month.Since = month.Until.Add(-30 * 24 * time.Hour)
	before = len(s.queries)
	report, err = BuildReport(context.Background(), s.client(), month)
	require.NoError(t, err)
	assert.False(t, report.Hourly.Available)
	assert.Contains(t, report.Hourly.Detail, "limited to 7 days")
	for _, q := range s.queries[before:] {
		assert.NotContains(t, q, "query R2HourWindows")
	}
	assert.EqualValues(t, 950, report.Totals.ClassA, "the rest of the read is unaffected")
}

func TestASlowSectionIsReportedAndDoesNotCostTheOthers(t *testing.T) {
	s := newCFStub(t)
	s.slowStorageClass = 30 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	started := time.Now()
	report, err := BuildReport(ctx, s.client(), twoDays())
	require.NoError(t, err)
	assert.Less(t, time.Since(started), 10*time.Second, "the read ends with its budget, not with its slowest section")
	assert.False(t, report.ByStorageClass.Available)
	assert.Contains(t, report.ByStorageClass.Detail, "deadline exceeded")
	assert.True(t, report.Hourly.Available, "the sections are read at once, so the others are complete")
	assert.True(t, report.ByStatusCode.Available)
	assert.True(t, report.Storage.Available)
	assert.EqualValues(t, 950, report.Totals.ClassA)
}

func TestAnAnswerThatNamesNoAccountIsNotReadAsZeroOperations(t *testing.T) {
	s := newCFStub(t)
	s.noAccount = true
	_, err := BuildReport(context.Background(), s.client(), twoDays())
	require.Error(t, err, "a token that does not see the account must not yield an all-zero report")
	var qe *QueryError
	require.True(t, errors.As(err, &qe))
	assert.True(t, qe.Unauthorized())
	assert.Error(t, s.client().Probe(context.Background(), time.Now()), "and the mint's probe must not pass on it")
}

func TestStorageClassIsReportedUnavailableWithCloudflaresAnswer(t *testing.T) {
	s := newCFStub(t)
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	require.True(t, report.ByStorageClass.Available)
	assert.Equal(t, "Standard", report.ByStorageClass.Rows[0].StorageClass)

	s.refuseStorageCls = true
	report, err = BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err, "a refused optional breakdown does not fail the read")
	assert.False(t, report.ByStorageClass.Available)
	assert.Contains(t, report.ByStorageClass.Detail, "documentation lists no storage-class field")
	assert.Contains(t, report.ByStorageClass.Detail, `unknown field "storageClass"`)
	assert.EqualValues(t, 950, report.Totals.ClassA)
}

func TestPrefixBreakdownIsOnlyReadWhenAskedAndSaysWhenItIsNotOffered(t *testing.T) {
	s := newCFStub(t)
	report, err := BuildReport(context.Background(), s.client(), twoDays())
	require.NoError(t, err)
	assert.False(t, report.ByPrefix.Requested)
	assert.Contains(t, report.ByPrefix.Detail, "no key-prefix dimension")

	p := twoDays()
	p.Prefixes = []string{"backupstore/", "pgbackrest/"}
	report, err = BuildReport(context.Background(), s.client(), p)
	require.NoError(t, err)
	require.True(t, report.ByPrefix.Offered, report.ByPrefix.Detail)
	require.Len(t, report.ByPrefix.Rows, 2)
	assert.Equal(t, "backupstore/", report.ByPrefix.Rows[0].Prefix)
	assert.EqualValues(t, 20, report.ByPrefix.Rows[0].ClassA)
	assert.EqualValues(t, 950-40, report.ByPrefix.ClassAUnattributed, "listings that carry no object name stay visible")
	last := s.variables[len(s.variables)-2]
	for i, q := range s.queries {
		if strings.Contains(q, "query R2ByPrefix") {
			last = s.variables[i]
			assert.Contains(t, q, "objectName_like: $p0")
			assert.NotContains(t, q, "backupstore/", "a prefix is a variable, never spliced into the query")
		}
	}
	assert.Equal(t, "backupstore/%", last["p0"])

	s.refuseLike = true
	report, err = BuildReport(context.Background(), s.client(), p)
	require.NoError(t, err)
	assert.True(t, report.ByPrefix.Requested)
	assert.False(t, report.ByPrefix.Offered)
	assert.Contains(t, report.ByPrefix.Detail, "not offered")
	assert.Contains(t, report.ByPrefix.Detail, "objectName_like")
}

func TestARejectedTokenFailsTheReadAndIsRecognisable(t *testing.T) {
	s := newCFStub(t)
	s.unauthorized = true
	_, err := BuildReport(context.Background(), s.client(), twoDays())
	require.Error(t, err)
	var qe *QueryError
	require.True(t, errors.As(err, &qe))
	assert.True(t, qe.Unauthorized())
	assert.NotContains(t, err.Error(), stubToken)
	assert.Error(t, s.client().Probe(context.Background(), time.Now()))
}

func TestProbeAsksForOneRow(t *testing.T) {
	s := newCFStub(t)
	require.NoError(t, s.client().Probe(context.Background(), time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)))
	require.Len(t, s.queries, 1)
	assert.Contains(t, s.queries[0], "limit: 1")
	assert.Equal(t, "2026-12-05T10:00:00Z", s.variables[0]["end"])
}

func TestParamsAreValidatedBeforeAnyCall(t *testing.T) {
	s := newCFStub(t)
	until := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	cases := map[string]Params{
		"more than 31 days":  {Since: until.Add(-32 * 24 * time.Hour), Until: until},
		"until before since": {Since: until, Until: until.Add(-time.Hour)},
		"missing period":     {},
		"pattern in prefix":  {Since: until.Add(-time.Hour), Until: until, Prefixes: []string{"cnpg/%"}},
		"underscore prefix":  {Since: until.Add(-time.Hour), Until: until, Prefixes: []string{"a_b/"}},
		"empty prefix":       {Since: until.Add(-time.Hour), Until: until, Prefixes: []string{""}},
		"overlapping":        {Since: until.Add(-time.Hour), Until: until, Prefixes: []string{"backupstore/", "backupstore/volumes/"}},
		"too many prefixes":  {Since: until.Add(-time.Hour), Until: until, Prefixes: strings.Split(strings.Repeat("a/,", MaxPrefixes+1), ",")[:MaxPrefixes+1]},
	}
	for name, p := range cases {
		_, err := BuildReport(context.Background(), s.client(), p)
		assert.Error(t, err, name)
	}
	assert.Empty(t, s.queries, "nothing is sent for an invalid request")
}

func TestClassAndKindFollowThePricingPage(t *testing.T) {
	for action, want := range map[string][2]string{
		"ListObjects":                    {ClassA, KindList},
		"ListMultipartUploads":           {ClassA, KindList},
		"PutObject":                      {ClassA, KindWrite},
		"UploadPartCopy":                 {ClassA, KindWrite},
		"CompleteMultipartUpload":        {ClassA, KindWrite},
		"LifecycleStorageTierTransition": {ClassA, KindWrite},
		"HeadObject":                     {ClassB, KindRead},
		"GetObject":                      {ClassB, KindRead},
		"UsageSummary":                   {ClassB, KindRead},
		"DeleteObject":                   {ClassFree, KindDelete},
		"AbortMultipartUpload":           {ClassFree, KindDelete},
		"ListObjectsV9":                  {ClassUnknown, KindList},
		"SomethingNew":                   {ClassUnknown, KindOther},
	} {
		assert.Equal(t, want[0], ClassOf(action), action)
		assert.Equal(t, want[1], KindOf(action), action)
	}
	assert.Len(t, actionClass, 26, fmt.Sprintf("15 Class A, 8 Class B and 3 free operations on the pricing page, have %d", len(actionClass)))
}
