package januastageretire

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type fixtureJournal struct {
	actor    uuid.UUID
	reserved atomic.Bool
	events   []drillEntry
	fail     string
}

func (j *fixtureJournal) begin(_ context.Context, r drillReview) (func(), error) {
	if j.actor != r.Actor || !j.reserved.CompareAndSwap(false, true) {
		return nil, errDrillHold
	}
	return func() {}, nil
}
func (j *fixtureJournal) append(_ context.Context, entry drillEntry) error {
	if j.fail == entry.Event {
		return errDrillHold
	}
	j.events = append(j.events, entry)
	return nil
}

type drillFixture struct {
	*fixture
	flow     drill
	approval drillReview
	journal  *fixtureJournal
	in       Input
	requests []drillTarget
}

type drillReader struct{ *fakeReader }

func (r drillReader) List(ctx context.Context, resource schema.GroupVersionResource, namespace string) (*unstructured.UnstructuredList, error) {
	out, err := r.fakeReader.List(ctx, resource, namespace)
	if err == nil && (resource == ServicesResource || resource == DeploymentsResource) {
		for _, c := range Order() {
			if c.Resource == resource {
				if current := r.objects[objectKey(resource, namespace, c.Name)]; current != nil {
					out.Items = append(out.Items, *current.DeepCopy())
				}
			}
		}
	}
	return out, err
}

func newDrill(t *testing.T) *drillFixture {
	t.Helper()
	f := newFixture(t)
	d := &drillFixture{fixture: f, journal: &fixtureJournal{actor: f.actor}}
	d.in = Input{Operation: f.load(t), Namespace: f.namespace, Admission: f.admission, Now: time.Now().UTC()}
	preview := Preflight(t.Context(), d.in, f.reader)
	require.True(t, preview.Ready)
	d.approval = drillReview{Preview: preview, Actor: f.actor, Project: f.plan.ProjectID, Reason: "disposable proof", OrphanEffects: true}
	d.flow = drill{reader: drillReader{f.reader}, evidence: func() Input { return d.in }, record: d.journal, remove: d.remove,
		waitAbsent: func(ctx context.Context, target drillTarget) error {
			if target.Resource == EndpointSlicesResource || target.Resource == ReplicaSetsResource {
				for _, child := range f.reader.lists[target.Resource] {
					if child.GetName() == target.Name {
						return errDrillHold
					}
				}
				return nil
			}
			_, err := f.reader.Get(ctx, target.Resource, target.Namespace, target.Name)
			if !apierrors.IsNotFound(err) {
				return errDrillHold
			}
			return nil
		},
		reviewChild: func(target drillTarget) bool { return target.Version == "orphaned" && target.UID != "" }}
	return d
}

func (d *drillFixture) remove(_ context.Context, t drillTarget, opts metav1.DeleteOptions) error {
	pre := opts.Preconditions
	if pre == nil || pre.UID == nil || pre.ResourceVersion == nil || *pre.UID != t.UID || *pre.ResourceVersion != t.Version ||
		opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationOrphan {
		return errDrillHold
	}
	if len(d.journal.events) == 0 || d.journal.events[len(d.journal.events)-1] != (drillEntry{"intent", t}) {
		return errDrillHold
	}
	d.requests = append(d.requests, t)
	if t.Resource == EndpointSlicesResource || t.Resource == ReplicaSetsResource {
		for i, child := range d.reader.lists[t.Resource] {
			if child.GetName() != t.Name || child.GetUID() != t.UID || child.GetResourceVersion() != t.Version || len(child.GetOwnerReferences()) != 0 {
				continue
			}
			items := d.reader.lists[t.Resource]
			d.reader.lists[t.Resource] = append(items[:i], items[i+1:]...)
			return nil
		}
		return errDrillHold
	}
	key := objectKey(t.Resource, t.Namespace, t.Name)
	parent := d.reader.objects[key]
	if parent == nil || parent.GetUID() != t.UID || parent.GetResourceVersion() != t.Version {
		return apierrors.NewConflict(t.Resource.GroupResource(), t.Name, errDrillHold)
	}
	delete(d.reader.objects, key)
	if t.Resource == ApplicationsResource {
		d.reader.lists[ApplicationsResource] = nil
	}
	for _, child := range d.reader.lists[childResource(t.Coordinate)] {
		if owner := metav1.GetControllerOf(child); owner != nil && owner.UID == t.UID {
			child.SetOwnerReferences(nil)
			child.SetResourceVersion("orphaned")
		}
	}
	return nil
}

func TestRetirementDrillOrder(t *testing.T) {
	d := newDrill(t)
	require.NoError(t, d.flow.run(t.Context(), d.approval))
	var parents []Coordinate
	var approvals int
	for _, target := range d.requests {
		if target.Resource != ReplicaSetsResource && target.Resource != EndpointSlicesResource {
			parents = append(parents, target.Coordinate)
		}
	}
	require.Equal(t, Order(), parents)
	require.Len(t, d.requests, 10)
	require.Len(t, d.journal.events, 39)
	for i, e := range d.journal.events {
		if e.Event == "child_approved" {
			approvals++
			require.Equal(t, drillEntry{"orphan_observed", e.Target}, d.journal.events[i-1])
		}
		if e.Event == "intent" {
			require.Equal(t, drillEntry{"acknowledged", e.Target}, d.journal.events[i+1])
			require.Equal(t, drillEntry{"absent", e.Target}, d.journal.events[i+2])
		}
	}
	require.Equal(t, 4, approvals)
	require.Equal(t, "retired_held", d.journal.events[38].Event)
	require.Error(t, d.flow.run(t.Context(), d.approval))
	require.Len(t, d.requests, 10)
	require.Equal(t, "prepared", d.in.Operation.JournalState)
	require.False(t, d.in.Operation.ReceiptRecorded(plannedObject(d.plan, Order()[0])))
}

func TestRetirementDrillRefusesBeforeFirstWrite(t *testing.T) {
	for name, alter := range map[string]func(*drillFixture){
		"expired":              func(d *drillFixture) { d.in.Now = d.in.Now.Add(Validity) },
		"extended expiry":      func(d *drillFixture) { d.approval.Preview.ExpiresAt = d.in.Now.Add(2 * Validity).Format(time.RFC3339) },
		"future":               func(d *drillFixture) { d.in.Now = d.in.Now.Add(-time.Minute) },
		"foreign actor":        func(d *drillFixture) { d.approval.Actor = uuid.New() },
		"foreign project":      func(d *drillFixture) { d.approval.Project = uuid.New() },
		"reason with control":  func(d *drillFixture) { d.approval.Reason = "reason\ninvalid" },
		"ambiguous child type": func(d *drillFixture) { d.reader.lists[ReplicaSetsResource][0].SetKind("Deployment") },
		"extra service": func(d *drillFixture) {
			extra := d.object("Service", januastage.Deployment).DeepCopy()
			extra.SetName("foreign")
			d.reader.lists[ServicesResource] = append(d.reader.lists[ServicesResource], extra)
		},
		"extra deployment": func(d *drillFixture) {
			extra := d.object("Deployment", januastage.Deployment).DeepCopy()
			extra.SetName("foreign")
			d.reader.lists[DeploymentsResource] = append(d.reader.lists[DeploymentsResource], extra)
		},
		"missing reason":       func(d *drillFixture) { d.approval.Reason = " " },
		"unreviewed orphaning": func(d *drillFixture) { d.approval.OrphanEffects = false },
		"wrong fingerprint":    func(d *drillFixture) { d.approval.Preview.Fingerprint = "other" },
		"new uid":              func(d *drillFixture) { d.object("Service", januastage.Deployment).SetUID("new") },
		"status update":        func(d *drillFixture) { d.object("Deployment", januastage.Deployment).SetResourceVersion("later") },
		"missing": func(d *drillFixture) {
			c := Order()[3]
			delete(d.reader.objects, objectKey(c.Resource, c.Namespace, c.Name))
		},
		"finalizer": func(d *drillFixture) {
			d.object("Application", januastage.Application).SetFinalizers([]string{"example.test/hold"})
		},
		"nonzero replicas": func(d *drillFixture) {
			_ = unstructured.SetNestedField(d.object("Deployment", januastage.Deployment).Object, int64(1), "spec", "replicas")
		},
		"new dependent": func(d *drillFixture) {
			d.reader.lists[ReplicaSetsResource] = append(d.reader.lists[ReplicaSetsResource], d.reader.lists[ReplicaSetsResource][0].DeepCopy())
		},
		"missing dependent":  func(d *drillFixture) { d.reader.lists[EndpointSlicesResource] = nil },
		"incomplete list":    func(d *drillFixture) { d.reader.continued[PodsResource] = true },
		"guard changed":      func(d *drillFixture) { d.in.Admission.BindingGeneration++ },
		"intent not durable": func(d *drillFixture) { d.journal.fail = "intent" },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrill(t)
			alter(d)
			require.Error(t, d.flow.run(t.Context(), d.approval))
			require.Empty(t, d.requests)
			require.Empty(t, d.journal.events)
		})
	}
}

func TestRetirementDrillPartialOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after int
		last  string
	}{
		{"changed before delete", 1, "refused"}, {"admission denial", 1, "refused"}, {"unexpected 404", 1, "refused"},
		{"timeout after delete", 1, "unknown"}, {"lost acknowledgement", 1, "intent"}, {"unreadable absence", 1, "unverified"},
		{"child review refused", 2, "orphan_observed"}, {"child version changed", 2, "orphan_observed"},
		{"lost guard", 1, "absent"}, {"replacement at end", 10, "absent"}, {"writer race", 1, "absent"},
		{"terminal receipt lost", 10, "absent"},
		{"late child", 2, "absent"}, {"post-child expiry", 3, "absent"}, {"child ack lost", 3, "intent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDrill(t)
			switch tc.name {
			case "lost acknowledgement":
				d.journal.fail = "acknowledged"
			case "unreadable absence":
				d.flow.waitAbsent = func(context.Context, drillTarget) error { return errDrillHold }
			case "terminal receipt lost":
				d.journal.fail = "retired_held"
			case "child review refused":
				d.flow.reviewChild = nil
			case "child version changed":
				d.flow.reviewChild = func(drillTarget) bool {
					d.reader.lists[EndpointSlicesResource][0].SetResourceVersion("changed")
					return true
				}
			}
			replacement := d.object("Application", januastage.Application).DeepCopy()
			replacement.SetUID("replacement")
			d.flow.remove = func(ctx context.Context, target drillTarget, options metav1.DeleteOptions) error {
				switch tc.name {
				case "admission denial":
					d.requests = append(d.requests, target)
					return apierrors.NewForbidden(target.Resource.GroupResource(), target.Name, errors.New("fixture policy"))
				case "unexpected 404":
					d.requests = append(d.requests, target)
					return apierrors.NewNotFound(target.Resource.GroupResource(), target.Name)
				case "changed before delete":
					d.object(target.Kind, target.Name).SetResourceVersion("changed")
				}
				if err := d.remove(ctx, target, options); err != nil {
					return err
				}
				switch tc.name {
				case "late child":
					if len(d.requests) == 2 {
						child := d.reader.lists[EndpointSlicesResource][0].DeepCopy()
						child.SetUID("later")
						d.reader.lists[EndpointSlicesResource] = append(d.reader.lists[EndpointSlicesResource], child)
					}
				case "post-child expiry":
					if len(d.requests) == 3 {
						d.in.Now = d.in.Now.Add(Validity)
					}
				case "child ack lost":
					if len(d.requests) == 3 {
						d.journal.fail = "acknowledged"
					}
				case "timeout after delete":
					return context.DeadlineExceeded
				case "lost guard":
					d.in.Namespace.BaselineExact = false
				case "writer race":
					d.object("Service", januastage.Deployment).SetResourceVersion("changed")
				case "replacement at end":
					if len(d.requests) == 10 {
						d.reader.objects[objectKey(ApplicationsResource, "argocd", januastage.Application)] = replacement
					}
				}
				return nil
			}
			require.Error(t, d.flow.run(t.Context(), d.approval))
			require.Error(t, d.flow.run(t.Context(), d.approval))
			require.Len(t, d.requests, tc.after)
			require.Equal(t, tc.last, d.journal.events[len(d.journal.events)-1].Event)
		})
	}
}

func TestRetirementDrillConcurrentAttempt(t *testing.T) {
	d := newDrill(t)
	ctx := t.Context()
	errs := make(chan error, 1)
	entered := make(chan struct{})
	release := make(chan struct{})
	d.flow.remove = func(ctx context.Context, target drillTarget, options metav1.DeleteOptions) error {
		if len(d.requests) == 0 {
			close(entered)
			<-release
		}
		return d.remove(ctx, target, options)
	}
	go func() { errs <- d.flow.run(ctx, d.approval) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("initial attempt did not start")
	}
	other := d.flow.run(ctx, d.approval)
	close(release)
	require.Error(t, other)
	require.NoError(t, <-errs)
	require.Len(t, d.requests, 10)
}

// A controller removing a child never produces a delete receipt for it.
func TestRetirementDrillControllerRemoval(t *testing.T) {
	d := newDrill(t)
	d.flow.remove = func(ctx context.Context, target drillTarget, opts metav1.DeleteOptions) error {
		if err := d.remove(ctx, target, opts); err != nil {
			return err
		}
		resource := childResource(target.Coordinate)
		for i, item := range d.reader.lists[resource] {
			if len(item.GetOwnerReferences()) == 0 {
				items := d.reader.lists[resource]
				d.reader.lists[resource] = append(items[:i], items[i+1:]...)
				break
			}
		}
		return nil
	}
	d.flow.reviewChild = nil
	require.NoError(t, d.flow.run(t.Context(), d.approval))
	require.Len(t, d.requests, 6)
	seen := 0
	for _, event := range d.journal.events {
		if event.Target.Resource == ReplicaSetsResource || event.Target.Resource == EndpointSlicesResource {
			require.Equal(t, "observed_absent", event.Event)
			seen++
		}
	}
	require.Equal(t, 4, seen)
}
