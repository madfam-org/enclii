package januastagemigrate

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastagedb"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

const reviewedPublicStagingImage = ImageRepository + "@sha256:13752c4c797136affb2c5b5ce20718bcff59e604add89d608f4090d0bfc5d2f6"

func publicProbeInputs(t *testing.T) (januastage.Authority, SourceObservation, PublicProbeBinding) {
	t.Helper()
	migration := planFixture(t)
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	authority, source := migration.Database.Authority, migration.Source
	authority.ObservedAt, source.ObservedAt = stamp, stamp
	// The signed image reference is real; the graph and native bindings are synthetic.
	authority.SourceRevision = "e3ae0942c90e7f4299ee657f4b739d43b410e4d3"
	source.ManifestSourceRevision = authority.SourceRevision
	descriptor, err := BuildDescriptor(reviewedPublicStagingImage, "9f15a03c585bc08faaf9febd74f692a48a6df3f9", sourceFixture())
	require.NoError(t, err)
	source.Descriptor, source.PublicImage = descriptor, reviewedPublicStagingImage
	return authority, source, PublicProbeBinding{
		NamespaceUID: ktypes.UID(authority.NamespaceUID), NamespaceSHA256: strings.Repeat("a", 64),
		RegistryPolicySHA256: strings.Repeat("b", 64), ServiceAccountUID: "probe-sa", ServiceAccountVersion: "1",
	}
}

func TestPublicProbePlanBindsExactHeldImageAndNamespaceScope(t *testing.T) {
	authority, source, binding := publicProbeInputs(t)
	operation, actor := uuid.New(), uuid.New()
	app, err := BuildPublicProbePlan(operation, actor, PublicProbeApplication, authority, source, binding)
	require.NoError(t, err)
	want, err := app.Job()
	require.NoError(t, err)
	require.Equal(t, januastage.Namespace, want.Namespace)
	require.True(t, *want.Spec.Suspend)
	pack := want.Spec.Template.Spec
	require.Equal(t, PublicProbeServiceAccount, pack.ServiceAccountName)
	require.False(t, *pack.AutomountServiceAccountToken)
	require.Empty(t, pack.ImagePullSecrets)
	require.Empty(t, pack.Volumes)
	require.Empty(t, pack.InitContainers)
	require.Len(t, pack.Containers, 1)
	container := pack.Containers[0]
	require.Equal(t, []string{"python", "-I", "-S", "-B", "-c", "pass"}, container.Command)
	require.Equal(t, reviewedPublicStagingImage, container.Image)
	require.Equal(t, corev1.PullAlways, container.ImagePullPolicy)
	require.Empty(t, container.Env)
	require.Empty(t, container.EnvFrom)
	_, err = BuildPublicProbePlan(operation, actor, PublicProbeMigration, authority, source, binding)
	require.ErrorIs(t, err, ErrRefused)
	binding.NamespaceUID = "prepared-addon-namespace"
	p, err := BuildPublicProbePlan(operation, actor, PublicProbeMigration, authority, source, binding)
	require.NoError(t, err)
	migrationJob, err := p.Job()
	require.NoError(t, err)
	require.Equal(t, januastagedb.Namespace(authority.ProjectID), migrationJob.Namespace)
	require.NotEqual(t, app.SHA256, p.SHA256)
	for _, invalid := range []string{"", ImageRepository + "@sha256:" + strings.Repeat("d", 64)} {
		source.PublicImage = invalid
		_, err = BuildPublicProbePlan(operation, actor, PublicProbeMigration, authority, source, binding)
		require.ErrorIs(t, err, ErrRefused)
	}
}

func TestPublicProbeReceiptRefusesWrongImageUIDAndInheritedCredentials(t *testing.T) {
	authority, source, binding := publicProbeInputs(t)
	p, err := BuildPublicProbePlan(uuid.New(), uuid.New(), PublicProbeApplication, authority, source, binding)
	require.NoError(t, err)
	job, err := p.Job()
	require.NoError(t, err)
	job.UID, job.ResourceVersion, job.Spec.Suspend = "retained-job", "1", ptr.To(false)
	job.Status = batchv1.JobStatus{Succeeded: 1, Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}
	account := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name: PublicProbeServiceAccount, Namespace: job.Namespace, UID: binding.ServiceAccountUID, ResourceVersion: binding.ServiceAccountVersion,
	}}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pull-proof-pod", Namespace: job.Namespace, UID: "probe-pod", ResourceVersion: "1",
			Labels: job.Spec.Template.Labels, Annotations: job.Spec.Template.Annotations,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: job.Name, UID: job.UID, Controller: ptr.To(true)}},
		},
		Spec: *job.Spec.Template.Spec.DeepCopy(),
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{{
			Name: publicProbeContainer, ImageID: p.Source.PublicImage,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ContainerID: "synthetic", StartedAt: metav1.Now(), FinishedAt: metav1.Now()}},
		}}},
	}
	pod.Spec.DeprecatedServiceAccount = PublicProbeServiceAccount // Native API compatibility alias.
	receipt, err := ObservePublicProbeReceipt(p, job.UID, job, pod, account)
	require.NoError(t, err)
	require.Equal(t, p.SHA256, receipt.PlanSHA256)
	require.Equal(t, PublicProbeApplication, receipt.Scope)
	require.Equal(t, binding.NamespaceUID, receipt.NamespaceUID)
	_, err = ObservePublicProbeReceipt(p, "unretained-job", job, pod, account)
	require.ErrorIs(t, err, ErrRefused)
	bad := pod.DeepCopy()
	bad.Status.ContainerStatuses[0].ImageID = ImageRepository + "@sha256:" + strings.Repeat("d", 64)
	_, err = ObservePublicProbeReceipt(p, job.UID, job, bad, account)
	require.ErrorIs(t, err, ErrRefused)
	bad = pod.DeepCopy()
	bad.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "inherited-custody"}}
	_, err = ObservePublicProbeReceipt(p, job.UID, job, bad, account)
	require.ErrorIs(t, err, ErrRefused)
	badJob := job.DeepCopy()
	badJob.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "explicit-custody"}}
	_, err = ObservePublicProbeReceipt(p, job.UID, badJob, pod, account)
	require.ErrorIs(t, err, ErrRefused)
	_, err = ObservePublicProbeReceipt(p, job.UID, job, pod, nil)
	require.ErrorIs(t, err, ErrRefused)
	for name, change := range map[string]func(*corev1.ServiceAccount){
		"different name":      func(a *corev1.ServiceAccount) { a.Name = "default" },
		"different namespace": func(a *corev1.ServiceAccount) { a.Namespace = "other-namespace" },
		"recreated account":   func(a *corev1.ServiceAccount) { a.UID = "unretained-account" },
		"changed version":     func(a *corev1.ServiceAccount) { a.ResourceVersion = "2" },
		"deleting account":    func(a *corev1.ServiceAccount) { a.DeletionTimestamp = ptr.To(metav1.Now()) },
		"registry pull binding": func(a *corev1.ServiceAccount) {
			a.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "account-custody"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			badAccount := account.DeepCopy()
			change(badAccount)
			_, err := ObservePublicProbeReceipt(p, job.UID, job, pod, badAccount)
			require.ErrorIs(t, err, ErrRefused)
		})
	}
	binding.NamespaceUID = "prepared-addon-namespace"
	migration, err := BuildPublicProbePlan(p.OperationID, p.ActorID, PublicProbeMigration, authority, source, binding)
	require.NoError(t, err)
	_, err = ObservePublicProbeReceipt(migration, job.UID, job, pod, account)
	require.ErrorIs(t, err, ErrRefused)
}

func TestPublicProbeRefusesStaleHeldAuthorityWithFreshPublicSource(t *testing.T) {
	authority, source, binding := publicProbeInputs(t)
	authority.ObservedAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	require.NoError(t, januastage.ValidateAuthorityShape(authority))
	_, err := BuildPublicProbePlan(uuid.New(), uuid.New(), PublicProbeApplication, authority, source, binding)
	require.ErrorIs(t, err, ErrRefused)
}
