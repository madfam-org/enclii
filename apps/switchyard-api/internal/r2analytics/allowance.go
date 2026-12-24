package r2analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// The free monthly allowance of R2 Standard storage, from
// https://developers.cloudflare.com/r2/pricing/ as read on 2026-12-16. It is
// account-wide and does not apply to Infrequent Access storage.
const (
	FreeStorageBytesPerMonth = 10 * 1000 * 1000 * 1000 // 10 GB-month
	FreeClassAPerMonth       = 1_000_000
	FreeClassBPerMonth       = 10_000_000
)

// ClassCounts is the operations of one scope in the period, by billing class.
type ClassCounts struct {
	Available      bool   `json:"available"`
	Detail         string `json:"detail,omitempty"`
	Requests       int64  `json:"requests"`
	ClassA         int64  `json:"class_a"`
	ClassB         int64  `json:"class_b"`
	Free           int64  `json:"free"`
	Unknown        int64  `json:"unknown_class"`
	UserErrors     int64  `json:"user_errors"`
	InternalErrors int64  `json:"internal_errors"`
}

// AccountStorage is the latest stored bytes of every bucket, summed.
type AccountStorage struct {
	Available    bool   `json:"available"`
	Detail       string `json:"detail,omitempty"`
	Buckets      int    `json:"buckets"`
	PayloadBytes int64  `json:"payload_bytes"`
	ObjectCount  int64  `json:"object_count"`
}

// Allowance is Cloudflare's published free monthly allowance.
type Allowance struct {
	StorageBytes int64  `json:"storage_bytes_month"`
	ClassA       int64  `json:"class_a"`
	ClassB       int64  `json:"class_b"`
	Source       string `json:"source"`
}

// MonthUsage is one bucket's usage in the current calendar month, next to the
// whole account's and the free allowance the account's usage counts against.
type MonthUsage struct {
	Bucket         string         `json:"bucket"`
	Since          string         `json:"since"`
	Until          string         `json:"until"`
	BucketOps      ClassCounts    `json:"bucket_operations"`
	AccountOps     ClassCounts    `json:"account_operations"`
	BucketStorage  StorageSection `json:"bucket_storage"`
	AccountStorage AccountStorage `json:"account_storage"`
	FreeAllowance  Allowance      `json:"free_allowance"`
	Notes          []string       `json:"notes"`
}

// MonthStart returns the first instant of now's calendar month, in UTC.
func MonthStart(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// ReadMonthUsage reads one bucket's month to date. Every section is read at
// once and reports its own failure; the read as a whole fails only when the
// bucket name is missing.
func ReadMonthUsage(ctx context.Context, c *Client, bucket string, now time.Time) (*MonthUsage, error) {
	if bucket == "" {
		return nil, fmt.Errorf("a bucket is required")
	}
	since := MonthStart(now)
	until := now.UTC()
	if !until.After(since) {
		until = since.Add(time.Minute)
	}
	usage := &MonthUsage{
		Bucket: bucket,
		Since:  since.Format(time.RFC3339),
		Until:  until.Format(time.RFC3339),
		FreeAllowance: Allowance{
			StorageBytes: FreeStorageBytesPerMonth,
			ClassA:       FreeClassAPerMonth,
			ClassB:       FreeClassBPerMonth,
			Source:       "https://developers.cloudflare.com/r2/pricing/ (free tier, read 2026-12-16)",
		},
		Notes: []string{
			"the period is the calendar month in UTC; Cloudflare's billing period can start on another day",
			"the free allowance is the account's, shared by every bucket, and applies to Standard storage only",
			"storage is the latest reading; Cloudflare bills storage as the month's average (GB-month)",
			"operation counts include failed requests, some of which Cloudflare does not bill",
		},
	}
	bucketParams := Params{Bucket: bucket, Since: since, Until: until}
	accountParams := Params{Since: since, Until: until}
	var wg sync.WaitGroup
	for _, section := range []func(){
		func() { usage.BucketOps = c.classCounts(ctx, bucketParams) },
		func() { usage.AccountOps = c.classCounts(ctx, accountParams) },
		func() { usage.BucketStorage = c.storage(ctx, bucketParams) },
		func() { usage.AccountStorage = c.accountStorage(ctx, until) },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			section()
		}()
	}
	wg.Wait()
	return usage, nil
}

func (c *Client) classCounts(ctx context.Context, p Params) ClassCounts {
	rows, err := c.groups(ctx, p, "R2ClassCounts", []string{"actionType", "actionStatus"}, p.Since, p.Until)
	if err != nil {
		return ClassCounts{Detail: sectionDetail(err)}
	}
	_, totals := summarizeActions(rows, p.Until.Sub(p.Since))
	out := ClassCounts{
		Available: true, Requests: totals.Requests, ClassA: totals.ClassA, ClassB: totals.ClassB,
		Free: totals.Free, Unknown: totals.Unknown, UserErrors: totals.UserErrors, InternalErrors: totals.InternalErrors,
	}
	if len(rows) >= pageLimit {
		out.Detail = "the query returned the row limit; counts may be incomplete"
	}
	return out
}

// accountStorage sums the latest storage reading of every bucket in the 48
// hours before until.
func (c *Client) accountStorage(ctx context.Context, until time.Time) AccountStorage {
	doc := wrapQuery("R2AccountStorage", []string{"$start: Time", "$end: Time"},
		fmt.Sprintf("    s: %s(limit: %d, filter: {datetime_geq: $start, datetime_leq: $end}, orderBy: [datetime_DESC]) { max { objectCount payloadSize } dimensions { bucketName datetime } }\n", storageDataset, pageLimit))
	account, err := c.query(ctx, doc, map[string]any{
		"start": until.Add(-48 * time.Hour).Format(time.RFC3339),
		"end":   until.Format(time.RFC3339),
	})
	if err != nil {
		return AccountStorage{Detail: sectionDetail(err)}
	}
	var rows []struct {
		Max struct {
			ObjectCount int64 `json:"objectCount"`
			PayloadSize int64 `json:"payloadSize"`
		} `json:"max"`
		Dimensions struct {
			BucketName string `json:"bucketName"`
		} `json:"dimensions"`
	}
	if raw := account["s"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &rows); err != nil {
			return AccountStorage{Detail: "decode storage rows: " + err.Error()}
		}
	}
	if len(rows) == 0 {
		return AccountStorage{Detail: "Cloudflare returned no storage reading for the last 48 hours"}
	}
	// Rows come newest first, so the first row seen for a bucket is its
	// latest reading.
	seen := map[string]bool{}
	out := AccountStorage{Available: true}
	for _, row := range rows {
		name := row.Dimensions.BucketName
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out.Buckets++
		out.PayloadBytes += row.Max.PayloadSize
		out.ObjectCount += row.Max.ObjectCount
	}
	if len(rows) >= pageLimit {
		out.Detail = "the query returned the row limit; buckets without a reading in the newest rows are missing from the sum"
	}
	return out
}
