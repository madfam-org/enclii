package r2analytics

import "strings"

// Billing classes, from https://developers.cloudflare.com/r2/pricing/ as read
// on 2026-12-05. An action the page does not list is reported as "unknown",
// never folded into a class.
const (
	ClassA       = "A"
	ClassB       = "B"
	ClassFree    = "free"
	ClassUnknown = "unknown"
)

// Kinds group actions by what they do, independent of how they are billed.
const (
	KindList   = "list"
	KindWrite  = "write"
	KindRead   = "read"
	KindDelete = "delete"
	KindOther  = "other"
)

var actionClass = map[string]string{
	"ListBuckets":                     ClassA,
	"PutBucket":                       ClassA,
	"ListObjects":                     ClassA,
	"PutObject":                       ClassA,
	"CopyObject":                      ClassA,
	"CompleteMultipartUpload":         ClassA,
	"CreateMultipartUpload":           ClassA,
	"LifecycleStorageTierTransition":  ClassA,
	"ListMultipartUploads":            ClassA,
	"UploadPart":                      ClassA,
	"UploadPartCopy":                  ClassA,
	"ListParts":                       ClassA,
	"PutBucketEncryption":             ClassA,
	"PutBucketCors":                   ClassA,
	"PutBucketLifecycleConfiguration": ClassA,

	"HeadBucket":                      ClassB,
	"HeadObject":                      ClassB,
	"GetObject":                       ClassB,
	"UsageSummary":                    ClassB,
	"GetBucketEncryption":             ClassB,
	"GetBucketLocation":               ClassB,
	"GetBucketCors":                   ClassB,
	"GetBucketLifecycleConfiguration": ClassB,

	"DeleteObject":         ClassFree,
	"DeleteBucket":         ClassFree,
	"AbortMultipartUpload": ClassFree,
}

// ClassOf returns the billing class of an action type.
func ClassOf(action string) string {
	if c, ok := actionClass[action]; ok {
		return c
	}
	return ClassUnknown
}

// KindOf returns what an action does. It is derived from the action's name, so
// an action the pricing page does not list still lands in the right kind.
func KindOf(action string) string {
	switch {
	case strings.HasPrefix(action, "List"):
		return KindList
	case strings.HasPrefix(action, "Delete"), strings.HasPrefix(action, "Abort"):
		return KindDelete
	case strings.HasPrefix(action, "Get"), strings.HasPrefix(action, "Head"), action == "UsageSummary":
		return KindRead
	case strings.HasPrefix(action, "Put"), strings.HasPrefix(action, "Copy"), strings.HasPrefix(action, "Upload"),
		strings.HasPrefix(action, "Create"), strings.HasPrefix(action, "Complete"),
		action == "LifecycleStorageTierTransition":
		return KindWrite
	default:
		return KindOther
	}
}
