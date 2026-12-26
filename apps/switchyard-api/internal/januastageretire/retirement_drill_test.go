// All types in this file are rehearsal fixtures. None are built into the API,
// CLI or a deployment. The production Reader still has only Get and List.
package januastageretire

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

var errDrillHold = errors.New("retirement rehearsal held")

type drillTarget struct {
	Coordinate
	UID     types.UID
	Version string
}

type drillEntry struct {
	Event  string
	Target drillTarget
}

// begin reserves the immutable operation once and holds the materialization
// lock. append must commit each receipt independently of that outer lock.
type drillJournal interface {
	begin(context.Context, drillReview) (func(), error)
	append(context.Context, drillEntry) error
}

type drillReview struct {
	Preview       Result
	Actor         uuid.UUID
	Project       uuid.UUID
	Reason        string
	OrphanEffects bool
}

// Approval of orphan metadata changes never permits deleting a dependent.
// A retained idle child requires a second decision on its fresh version.
type drill struct {
	reader      Reader
	evidence    func() Input
	record      drillJournal
	remove      func(context.Context, drillTarget, metav1.DeleteOptions) error
	waitAbsent  func(context.Context, drillTarget) error
	reviewChild func(drillTarget) bool
}

func (r drillReview) valid(in Input) bool {
	from, e1 := time.Parse(time.RFC3339, r.Preview.ObservedAt)
	until, e2 := time.Parse(time.RFC3339, r.Preview.ExpiresAt)
	return r.Actor != uuid.Nil && r.Project != uuid.Nil && r.Project == in.Operation.Plan.ProjectID &&
		len(r.Reason) <= 512 && r.Reason != "" && strings.TrimSpace(r.Reason) == r.Reason &&
		strings.IndexFunc(r.Reason, unicode.IsControl) < 0 && r.OrphanEffects &&
		in.Admission.BindingGeneration > 0 && in.Admission.PolicyGeneration > 0 &&
		r.Preview.OperationID == in.Operation.Plan.ID && r.Preview.Schema == Schema &&
		r.Preview.JournalState == "prepared" && in.Operation.JournalState == "prepared" &&
		r.Preview.Ready && !r.Preview.RetirementAuthorized && !r.Preview.DeleteCapability &&
		e1 == nil && e2 == nil && until.Equal(from.Add(Validity)) && !in.Now.Before(from) && in.Now.Before(until)
}

func drillObject(c Coordinate, object *unstructured.Unstructured) drillTarget {
	return drillTarget{c, object.GetUID(), object.GetResourceVersion()}
}

// The exercise models precisely two empty service slices and two idle
// ReplicaSets. New, missing, ambiguous and otherwise unaccounted-for children
// stop the exercise, even when they are not selected by a live parent.
func drillChildren(reads nativeReads) (map[int]*unstructured.Unstructured, error) {
	out := make(map[int]*unstructured.Unstructured)
	for resource, kind := range map[schema.GroupVersionResource]string{EndpointSlicesResource: "Service", ReplicaSetsResource: "Deployment"} {
		wantKind := "EndpointSlice"
		if resource == ReplicaSetsResource {
			wantKind = "ReplicaSet"
		}
		children := reads.lists[resource]
		if !children.known || len(children.items) != 2 {
			return nil, errDrillHold
		}
		for i := range children.items {
			child := &children.items[i]
			owner := metav1.GetControllerOf(child)
			if child.GetKind() != wantKind || child.GetAPIVersion() != resource.GroupVersion().String() ||
				owner == nil || len(child.GetOwnerReferences()) != 1 || owner.Kind != kind ||
				child.GetName() == "" || child.GetResourceVersion() == "" || child.GetDeletionTimestamp() != nil || len(child.GetFinalizers()) > 0 {
				return nil, errDrillHold
			}
			for j, c := range Order() {
				parent := reads.objects[j].object
				if c.Kind != kind || c.Name != owner.Name || parent == nil || owner.UID != parent.GetUID() ||
					owner.APIVersion != parent.GetAPIVersion() {
					continue
				}
				if kind == "Service" && child.GetLabels()["kubernetes.io/service-name"] != c.Name {
					return nil, errDrillHold
				}
				if out[j] != nil {
					return nil, errDrillHold
				}
				out[j] = child.DeepCopy()
			}
		}
	}
	if len(out) != 4 {
		return nil, errDrillHold
	}
	return out, nil
}

type drillSnapshot struct {
	initial  Input
	objects  []objectRead
	children map[int]*unstructured.Unstructured
}

// Derive the exact fingerprint from the same reads that supply preconditions.
// A second unrelated GET after the preview must never select the delete target.
func (d drill) snapshot(ctx context.Context, review drillReview) (drillSnapshot, error) {
	in := d.evidence()
	reads := readAll(ctx, d.reader)
	guards, bound := evaluateGuards(in, reads)
	if !review.valid(in) || !guards.Ready || reads.objects[0].object == nil {
		return drillSnapshot{}, errDrillHold
	}
	var rows []any
	for i, c := range Order() {
		row, binding := evaluateRow(i, c, in.Operation, reads, string(reads.objects[0].object.GetUID()))
		if !row.Ready || row.Observation != "unretained_match" || reads.objects[i].object.GetUID() == "" || reads.objects[i].object.GetResourceVersion() == "" {
			return drillSnapshot{}, errDrillHold
		}
		rows = append(rows, binding)
	}
	if fingerprint(in, rows, bound) != review.Preview.Fingerprint {
		return drillSnapshot{}, errDrillHold
	}
	children, err := drillChildren(reads)
	return drillSnapshot{in, reads.objects, children}, err
}

func childResource(parent Coordinate) schema.GroupVersionResource {
	if parent.Kind == "Service" {
		return EndpointSlicesResource
	}
	return ReplicaSetsResource
}

// An unrelated zero-scale deployment or selector-free Service might have
// no children. Check these lists as well as the six named coordinates.
func (d drill) parentsMatch(ctx context.Context, reads nativeReads, next int) bool {
	for _, resource := range []schema.GroupVersionResource{DeploymentsResource, ServicesResource} {
		expected := map[string]*unstructured.Unstructured{}
		for i, c := range Order() {
			if i >= next && c.Resource == resource {
				expected[c.Name] = reads.objects[i].object
			}
		}
		list := completeList(ctx, d.reader, resource, januastage.Namespace)
		if !list.known || len(list.items) != len(expected) {
			return false
		}
		for j := range list.items {
			got := &list.items[j]
			if !reflect.DeepEqual(got, expected[got.GetName()]) {
				return false
			}
			delete(expected, got.GetName())
		}
	}
	return true
}

// next is the number of verified absent parents. A just-orphaned child may
// disappear with its controller. Otherwise the only accepted transition is
// removal of its owner reference and a fresh version on the very same UID.
func (d drill) checkpoint(ctx context.Context, review drillReview, plan drillSnapshot, next int, orphan int) (*unstructured.Unstructured, error) {
	in := d.evidence()
	reads := readAll(ctx, d.reader)
	guards, _ := evaluateGuards(in, reads)
	if !review.valid(in) || !guards.Ready || in.Namespace != plan.initial.Namespace || in.Admission != plan.initial.Admission ||
		!reflect.DeepEqual(in.Operation, plan.initial.Operation) || !reads.applications.known || !d.parentsMatch(ctx, reads, next) {
		return nil, errDrillHold
	}
	for _, resource := range []schema.GroupVersionResource{ClaimsResource, AutoscalersResource} {
		if list := reads.lists[resource]; !list.known || len(list.items) != 0 {
			return nil, errDrillHold
		}
	}
	appUID := string(plan.objects[0].object.GetUID())
	if next > 0 {
		appUID = ""
	}
	for i, c := range Order() {
		got := reads.objects[i]
		if i < next {
			if got.object != nil || !apierrors.IsNotFound(got.err) {
				return nil, errDrillHold
			}
			continue
		}
		row, _ := evaluateRow(i, c, in.Operation, reads, appUID)
		if !row.Ready || row.Observation != "unretained_match" || !reflect.DeepEqual(got.object, plan.objects[i].object) {
			return nil, errDrillHold
		}
	}
	for _, app := range reads.applications.items {
		project, _, err := unstructured.NestedString(app.Object, "spec", "project")
		if err != nil || (project == januastage.Application && (appUID == "" || string(app.GetUID()) != appUID)) {
			return nil, errDrillHold
		}
	}

	unseen := make(map[int]bool)
	for i := range plan.children {
		if i >= next {
			unseen[i] = true
		}
	}
	var remaining *unstructured.Unstructured
	for _, resource := range []schema.GroupVersionResource{EndpointSlicesResource, ReplicaSetsResource} {
		list := reads.lists[resource]
		if !list.known {
			return nil, errDrillHold
		}
		for j := range list.items {
			got := &list.items[j]
			found := false
			for i, original := range plan.children {
				if childResource(Order()[i]) != resource || original.GetUID() != got.GetUID() {
					continue
				}
				if i == orphan {
					if remaining != nil || len(got.GetOwnerReferences()) != 0 || got.GetResourceVersion() == "" || got.GetResourceVersion() == original.GetResourceVersion() {
						return nil, errDrillHold
					}
					want := original.DeepCopy()
					want.SetOwnerReferences(nil)
					want.SetResourceVersion(got.GetResourceVersion())
					want.SetManagedFields(got.GetManagedFields())
					if !reflect.DeepEqual(want, got) {
						return nil, errDrillHold
					}
					remaining = got
				} else if !unseen[i] || !reflect.DeepEqual(original, got) {
					return nil, errDrillHold
				}
				delete(unseen, i)
				found = true
			}
			if !found {
				return nil, errDrillHold
			}
		}
	}
	if len(unseen) != 0 {
		return nil, errDrillHold
	}
	return remaining, nil
}

func (d drill) attempt(ctx context.Context, r drillReview, t drillTarget) error {
	if t.UID == "" || t.Version == "" {
		return errDrillHold
	}
	entry := func(event string) error { return d.record.append(ctx, drillEntry{event, t}) }
	if err := entry("intent"); err != nil {
		return err
	}
	orphan := metav1.DeletePropagationOrphan
	opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &t.UID, ResourceVersion: &t.Version}, PropagationPolicy: &orphan}
	if !r.valid(d.evidence()) || ctx.Err() != nil {
		return errDrillHold
	}
	if err := d.remove(ctx, t, opts); err != nil {
		outcome := "unknown"
		if apierrors.IsConflict(err) || apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
			outcome = "refused"
		}
		return errors.Join(errDrillHold, entry(outcome))
	}
	if err := entry("acknowledged"); err != nil {
		return err
	}
	if err := d.waitAbsent(ctx, t); err != nil {
		return errors.Join(errDrillHold, entry("unverified"))
	}
	return entry("absent")
}

func (d drill) run(ctx context.Context, r drillReview) error {
	if !r.valid(d.evidence()) {
		return errDrillHold
	}
	closeSession, err := d.record.begin(ctx, r)
	if err != nil {
		return err
	}
	defer closeSession()
	plan, err := d.snapshot(ctx, r)
	if err != nil {
		return err
	}
	for i, c := range Order() {
		if _, err := d.checkpoint(ctx, r, plan, i, -1); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		if err := d.attempt(ctx, r, drillObject(c, plan.objects[i].object)); err != nil {
			return err
		}
		child, ok := plan.children[i]
		if !ok {
			continue
		}
		left, err := d.checkpoint(ctx, r, plan, i+1, i)
		if err != nil {
			return err
		}
		coordinate := Coordinate{child.GetKind(), child.GetNamespace(), child.GetName(), childResource(c)}
		if left == nil {
			if err := d.waitAbsent(ctx, drillObject(coordinate, child)); err != nil {
				return errDrillHold
			}
			if err := d.record.append(ctx, drillEntry{"observed_absent", drillObject(coordinate, child)}); err != nil {
				return err
			}
			continue
		}
		fresh := drillObject(coordinate, left)
		if err := d.record.append(ctx, drillEntry{"orphan_observed", fresh}); err != nil {
			return err
		}
		if d.reviewChild == nil || !d.reviewChild(fresh) {
			return errDrillHold
		}
		again, err := d.checkpoint(ctx, r, plan, i+1, i)
		if err != nil || !reflect.DeepEqual(again, left) {
			return errDrillHold
		}
		if err := d.record.append(ctx, drillEntry{"child_approved", fresh}); err != nil {
			return err
		}
		if err := d.attempt(ctx, r, fresh); err != nil {
			return err
		}
	}
	if _, err := d.checkpoint(ctx, r, plan, len(Order()), -1); err != nil {
		return fmt.Errorf("final read: %w", err)
	}
	return d.record.append(ctx, drillEntry{Event: "retired_held"})
}
