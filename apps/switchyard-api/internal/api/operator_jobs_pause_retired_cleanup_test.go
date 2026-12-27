package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// The original script is deliberately absent. Nothing in this suite runs a Job.
func cleanupFixture() (*batchv1.CronJob, string) {
	job := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{
		Namespace: "enclii", Name: "replicaset-cleanup", UID: "fixture-uid", ResourceVersion: "42",
		CreationTimestamp: metav1.NewTime(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
		Labels: map[string]string{"app": "replicaset-cleanup", "app.kubernetes.io/name": "replicaset-cleanup",
			"app.kubernetes.io/component": "maintenance", "app.kubernetes.io/part-of": "enclii"},
	}}
	job.Spec.Schedule, job.Spec.ConcurrencyPolicy = "0 4 * * 0", batchv1.ForbidConcurrent
	seconds := int64(300)
	job.Spec.JobTemplate.Spec.ActiveDeadlineSeconds = &seconds
	job.Spec.JobTemplate.Spec.Template.Spec = corev1.PodSpec{
		ServiceAccountName: "replicaset-cleanup", RestartPolicy: corev1.RestartPolicyNever,
		Containers: []corev1.Container{{Name: "cleanup", Image: cleanupImage, Command: []string{"/bin/sh", "-c", "true"}}},
	}
	return job, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("true")))
}

func TestPauseRetiredCleanupIdentity(t *testing.T) {
	job, digest := cleanupFixture()
	require.True(t, retiredCleanupMatches(job, digest))
	require.False(t, retiredCleanupMatches(job, cleanupScriptSHA))
	for name, change := range map[string]func(*batchv1.CronJob){
		"name":      func(j *batchv1.CronJob) { j.Name = "another" },
		"namespace": func(j *batchv1.CronJob) { j.Namespace = "another" },
		"replacement": func(j *batchv1.CronJob) {
			j.CreationTimestamp = metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
		},
		"owner":    func(j *batchv1.CronJob) { j.OwnerReferences = []metav1.OwnerReference{{Name: "managed"}} },
		"service":  func(j *batchv1.CronJob) { j.Labels["enclii.dev/managed-by"] = "switchyard" },
		"tracking": func(j *batchv1.CronJob) { j.Annotations = map[string]string{"argocd.argoproj.io/tracking-id": "app"} },
		"active":   func(j *batchv1.CronJob) { j.Status.Active = []corev1.ObjectReference{{Name: "one"}} },
		"schedule": func(j *batchv1.CronJob) { j.Spec.Schedule = "0 * * * *" },
		"account":  func(j *batchv1.CronJob) { j.Spec.JobTemplate.Spec.Template.Spec.ServiceAccountName = "another" },
		"image":    func(j *batchv1.CronJob) { j.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Image = "another" },
		"command":  func(j *batchv1.CronJob) { j.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Command[2] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			current := job.DeepCopy()
			change(current)
			require.False(t, retiredCleanupMatches(current, digest))
		})
	}
}

func TestPauseRetiredCleanupClosedRequest(t *testing.T) {
	const plan = `{"operation":"ops.jobs.pause-retired-cleanup","dry_run":true}`
	const apply = `{"operation":"ops.jobs.pause-retired-cleanup","dry_run":false,"reason":"reviewed","args":{"expect_uid":"fixture-uid","expect_resource_version":"42"}}`
	for _, body := range []string{
		`{}`, plan + plan, strings.Replace(plan, `,"dry_run":true`, "", 1),
		strings.Replace(plan, "true", `true,"dry_run":false`, 1),
		strings.Replace(plan, "true", `true,"scope":{"namespace":"other"}`, 1),
		strings.Replace(plan, "pause-retired-cleanup", "suspend", 1),
		strings.Replace(apply, "reviewed", " ", 1),
		strings.Replace(apply, "fixture-uid", "", 1),
		strings.Replace(apply, `"42"`, `"42","target":"other"`, 1),
		strings.Replace(apply, "reviewed", strings.Repeat("a", 4096), 1),
		apply + " invalid",
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		(&Handler{}).pauseRetiredCleanup(c)
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
}

func TestPauseRetiredCleanupPlanAndApply(t *testing.T) {
	for _, scenario := range []string{"plan", "apply", "stale UID", "stale version", "already paused", "missing audit",
		"audit fail", "patch conflict", "readback fail", "readback unchanged", "outcome audit fail"} {
		t.Run(scenario, func(t *testing.T) {
			job, digest := cleanupFixture()
			if scenario == "already paused" {
				paused := true
				job.Spec.Suspend = &paused
			}
			client := fake.NewSimpleClientset(job)
			h := &Handler{k8sClient: &k8sclient.Client{KubeClient: client}}
			actor := opsActor{ID: uuid.NewString()}
			var req pauseCleanupRequest
			require.NoError(t, json.Unmarshal([]byte(`{"operation":"ops.jobs.pause-retired-cleanup","dry_run":false,"reason":"reviewed","args":{"expect_uid":"fixture-uid","expect_resource_version":"42"}}`), &req))
			if scenario == "plan" {
				*req.DryRun = true
				req.Args = nil
				req.Reason = ""
			}
			if scenario == "stale UID" {
				req.Args.UID = "another"
			}
			if scenario == "stale version" {
				req.Args.Version = "41"
			}
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer database.Close()
			if scenario != "missing audit" {
				h.repos = db.NewRepositories(database)
			}
			audit := func(outcome string) *sqlmock.ExpectedExec {
				anyArg := sqlmock.AnyArg()
				return mock.ExpectExec(`INSERT INTO audit_logs`).WithArgs(anyArg, anyArg, anyArg, anyArg, anyArg, pauseCleanupOp,
					"cronjob", "fixture-uid", cleanupJob, nil, nil, anyArg, anyArg, outcome, anyArg, anyArg)
			}
			wantStatus := http.StatusOK
			wantVerbs := []string{"get"}
			switch scenario {
			case "plan":
			case "stale UID", "stale version", "already paused":
				wantStatus = http.StatusConflict
			case "missing audit":
				wantStatus = http.StatusServiceUnavailable
			case "audit fail":
				wantStatus = http.StatusServiceUnavailable
				audit("requested").WillReturnError(errors.New("offline"))
			default:
				audit("requested").WillReturnResult(sqlmock.NewResult(1, 1))
				wantVerbs = append(wantVerbs, "patch", "get")
				switch scenario {
				case "patch conflict", "readback fail", "readback unchanged":
					wantStatus = http.StatusFailedDependency
					audit("failure").WillReturnResult(sqlmock.NewResult(1, 1))
					if scenario == "patch conflict" {
						wantVerbs = wantVerbs[:2]
						client.PrependReactor("patch", "cronjobs", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("resource changed") })
					} else {
						n := 0
						client.PrependReactor("get", "cronjobs", func(ktesting.Action) (bool, runtime.Object, error) {
							n++
							if n == 1 {
								return false, nil, nil
							}
							if scenario == "readback fail" {
								return true, nil, errors.New("offline")
							}
							return true, job.DeepCopy(), nil
						})
					}
				case "outcome audit fail":
					audit("success").WillReturnError(errors.New("offline"))
				default:
					audit("success").WillReturnResult(sqlmock.NewResult(1, 1))
				}
			}
			resp, code := h.reviewCleanupPause(context.Background(), req, actor, digest)
			require.Equal(t, wantStatus, code, resp.Summary)
			require.NoError(t, mock.ExpectationsWereMet())
			require.Len(t, client.Actions(), len(wantVerbs))
			for i, action := range client.Actions() {
				require.Equal(t, "enclii", action.GetNamespace())
				require.Equal(t, "cronjobs", action.GetResource().Resource)
				require.Equal(t, wantVerbs[i], action.GetVerb())
				if a, ok := action.(ktesting.PatchAction); ok {
					require.Equal(t, "replicaset-cleanup", a.GetName())
					require.Equal(t, types.JSONPatchType, a.GetPatchType())
					require.JSONEq(t, `[{"op":"test","path":"/metadata/uid","value":"fixture-uid"},{"op":"test","path":"/metadata/resourceVersion","value":"42"},{"op":"add","path":"/spec/suspend","value":true}]`, string(a.GetPatch()))
				}
			}
			if scenario == "plan" {
				require.Equal(t, "planned", resp.Status)
				require.Empty(t, resp.AuditID)
			}
			if scenario == "outcome audit fail" {
				require.NotEmpty(t, resp.Warnings)
				require.NotEmpty(t, resp.AuditID)
			}
		})
	}
}
