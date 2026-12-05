package januastagemigrate

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastagedb"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

const PublicProbeProfile = "janua-public-image-v1"
const PublicProbeServiceAccount = "janua-public-image-probe"
const publicProbeContainer = "pull-proof"

type PublicProbeScope string

const (
	PublicProbeApplication PublicProbeScope = "application"
	PublicProbeMigration   PublicProbeScope = "migration"
)

// PublicProbeBinding is server-observed evidence, never caller-supplied proof.
// NamespaceSHA256 binds the owned DNS baseline or the completed migration
// namespace preparation. RegistryPolicySHA256 must bind the exact anonymous
// admission rule and the expected absence of ambient worker registry custody.
type PublicProbeBinding struct {
	NamespaceUID          ktypes.UID `json:"namespace_uid"`
	NamespaceSHA256       string     `json:"namespace_sha256"`
	RegistryPolicySHA256  string     `json:"registry_policy_sha256"`
	ServiceAccountUID     ktypes.UID `json:"service_account_uid"`
	ServiceAccountVersion string     `json:"service_account_resource_version"`
}

type PublicProbePlan struct {
	OperationID uuid.UUID            `json:"operation_id"`
	ActorID     uuid.UUID            `json:"actor_id"`
	Profile     string               `json:"profile"`
	Scope       PublicProbeScope     `json:"scope"`
	Authority   januastage.Authority `json:"authority"`
	Source      SourceObservation    `json:"source"`
	Binding     PublicProbeBinding   `json:"binding"`
	SHA256      string               `json:"plan_sha256"`
}

// BuildPublicProbePlan binds the fixed profile to a freshly verified public
// source and held authority. The eventual executor must reobserve the binding
// and current operator before effect, with a durable claim before native writes.
func BuildPublicProbePlan(operation, actor uuid.UUID, scope PublicProbeScope, authority januastage.Authority, source SourceObservation, binding PublicProbeBinding) (PublicProbePlan, error) {
	if januastage.ValidateAuthorityShape(authority) != nil {
		return PublicProbePlan{}, ErrRefused
	}
	now := time.Now()
	for _, observedAt := range []string{authority.ObservedAt, source.ObservedAt} {
		stamp, err := time.Parse(time.RFC3339Nano, observedAt)
		age := now.Sub(stamp)
		if err != nil || age < 0 || age > 30*time.Second {
			return PublicProbePlan{}, ErrRefused
		}
	}
	authority.ObservedAt, source.ObservedAt = "", ""
	p := PublicProbePlan{OperationID: operation, ActorID: actor, Profile: PublicProbeProfile, Scope: scope, Authority: authority, Source: source, Binding: binding}
	p.SHA256 = hash(p)
	if p.Validate() != nil {
		return PublicProbePlan{}, ErrRefused
	}
	return p, nil
}

func (p PublicProbePlan) Validate() error {
	authority := p.Authority
	authority.ObservedAt = "2026-01-01T00:00:00Z" // retained shape validation, not a freshness observation
	if p.OperationID == uuid.Nil || p.ActorID == uuid.Nil || p.Profile != PublicProbeProfile ||
		p.Authority.ObservedAt != "" || p.Source.ObservedAt != "" || januastage.ValidateAuthorityShape(authority) != nil ||
		p.Source.AuthorityID != authority.ID || p.Source.ManifestSourceRevision != authority.SourceRevision || p.Source.ManifestSourceSHA256 != authority.SourceSHA256 ||
		p.Source.Descriptor.Validate() != nil || p.Source.PublicImage == "" || p.Source.PublicImage != p.Source.Descriptor.Image ||
		p.Binding.NamespaceUID == "" || p.Binding.ServiceAccountUID == "" || p.Binding.ServiceAccountVersion == "" ||
		!digest.MatchString(p.Binding.NamespaceSHA256) || !digest.MatchString(p.Binding.RegistryPolicySHA256) {
		return ErrRefused
	}
	switch p.Scope {
	case PublicProbeApplication:
		if p.Binding.NamespaceUID != ktypes.UID(authority.NamespaceUID) {
			return ErrRefused
		}
	case PublicProbeMigration:
		if p.Binding.NamespaceUID == ktypes.UID(authority.NamespaceUID) {
			return ErrRefused
		}
	default:
		return ErrRefused
	}
	sha := p.SHA256
	p.SHA256 = ""
	if hash(p) != sha {
		return ErrRefused
	}
	return nil
}

func (p PublicProbePlan) Job() (*batchv1.Job, error) {
	if p.Validate() != nil {
		return nil, ErrRefused
	}
	namespace := januastage.Namespace
	if p.Scope == PublicProbeMigration {
		namespace = januastagedb.Namespace(p.Authority.ProjectID)
	}
	labels := map[string]string{"enclii.dev/managed-by": PublicProbeProfile, "enclii.dev/project": p.Authority.ProjectID.String()}
	annotations := map[string]string{"enclii.dev/public-probe-plan-sha256": p.SHA256}
	pod := corev1.PodSpec{
		ServiceAccountName: PublicProbeServiceAccount, AutomountServiceAccountToken: ptr.To(false), EnableServiceLinks: ptr.To(false),
		RestartPolicy: corev1.RestartPolicyNever,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(1001)), RunAsGroup: ptr.To(int64(1001)),
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name: publicProbeContainer, Image: p.Source.PublicImage, ImagePullPolicy: corev1.PullAlways,
			WorkingDir: "/app", Command: []string{"python", "-I", "-S", "-B", "-c", "pass"},
			SecurityContext: &corev1.SecurityContext{
				Privileged: ptr.To(false), AllowPrivilegeEscalation: ptr.To(false), ReadOnlyRootFilesystem: ptr.To(true),
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("25m"), corev1.ResourceMemory: resource.MustParse("32Mi")},
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
			},
		}},
	}
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: "janua-pull-" + strings.ReplaceAll(p.OperationID.String(), "-", ""), Namespace: namespace, Labels: labels, Annotations: annotations,
		},
		Spec: batchv1.JobSpec{
			Suspend: ptr.To(true), PodReplacementPolicy: ptr.To(batchv1.Failed), BackoffLimit: ptr.To(int32(0)),
			Completions: ptr.To(int32(1)), Parallelism: ptr.To(int32(1)), ActiveDeadlineSeconds: ptr.To(int64(90)),
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations}, Spec: pod},
		},
	}, nil
}

type PublicProbeReceipt struct {
	PlanSHA256   string           `json:"plan_sha256"`
	Scope        PublicProbeScope `json:"scope"`
	NamespaceUID ktypes.UID       `json:"namespace_uid"`
	JobUID       ktypes.UID       `json:"job_uid"`
	PodUID       ktypes.UID       `json:"pod_uid"`
	ImageID      string           `json:"image_id"`
	FinishedAt   time.Time        `json:"finished_at"`
}

// ObservePublicProbeReceipt checks typed native readback of the first claimed
// Job, its owned Pod and the bound ServiceAccount. Registry policy, ambient
// worker credentials and packet isolation require independent evidence.
func ObservePublicProbeReceipt(p PublicProbePlan, retainedJobUID ktypes.UID, job *batchv1.Job, pod *corev1.Pod, account *corev1.ServiceAccount) (PublicProbeReceipt, error) {
	want, err := p.Job()
	if err != nil || account == nil || account.Name != PublicProbeServiceAccount || account.Namespace != want.Namespace ||
		account.UID != p.Binding.ServiceAccountUID || account.ResourceVersion != p.Binding.ServiceAccountVersion ||
		account.DeletionTimestamp != nil || len(account.ImagePullSecrets) != 0 {
		return PublicProbeReceipt{}, ErrRefused
	}
	if retainedJobUID == "" || !ClosedJob(want, job, false) || job.UID != retainedJobUID || job.ResourceVersion == "" ||
		!condition(job, batchv1.JobComplete) || condition(job, batchv1.JobFailed) || job.Status.Succeeded != 1 || job.Status.Active != 0 || job.Status.Failed != 0 ||
		!closedOwnedJobPod(want, job, pod) || pod.UID == job.UID || pod.Status.Phase != corev1.PodSucceeded || len(pod.Status.ContainerStatuses) != 1 {
		return PublicProbeReceipt{}, ErrRefused
	}
	container := pod.Status.ContainerStatuses[0]
	term := container.State.Terminated
	if container.Name != publicProbeContainer || container.RestartCount != 0 || !imageIDMatchesReference(p.Source.PublicImage, container.ImageID) ||
		term == nil || term.ExitCode != 0 || term.ContainerID == "" || term.StartedAt.IsZero() || term.FinishedAt.IsZero() || term.FinishedAt.Before(&term.StartedAt) {
		return PublicProbeReceipt{}, ErrRefused
	}
	return PublicProbeReceipt{PlanSHA256: p.SHA256, Scope: p.Scope, NamespaceUID: p.Binding.NamespaceUID, JobUID: job.UID, PodUID: pod.UID, ImageID: container.ImageID, FinishedAt: term.FinishedAt.Time.UTC()}, nil
}
