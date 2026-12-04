package machine

import (
	"fmt"

	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	clusterctlv1 "sigs.k8s.io/cluster-api/cmd/clusterctl/api/v1alpha3"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// OwnershipReleasedAnnotation marks a TinkerbellMachine whose Tinkerbell objects CAPT stopped
// owning while its Cluster was paused, so that clusterctl move could delete the machine without
// the garbage collector deleting them.
const OwnershipReleasedAnnotation = "capt.tinkerbell.org/ownership-released"

// The move protocol.
//
// In local mode the Workflows, Tasks, Template and bmc Jobs CAPT creates in the machine's own
// namespace carry a controller owner reference to the TinkerbellMachine (setResourceOwnership), so
// the garbage collector removes them if the machine is ever force-removed. clusterctl move deletes
// the source TinkerbellMachine after stripping its finalizers, and the garbage collector would
// then delete those objects too, a Workflow still running included.
//
// So, following the clusterctl provider contract, the machine carries the block-move annotation
// while it may own such objects. Once its Cluster is paused (clusterctl move pauses it first),
// CAPT drops its owner references from them, marks the machine with OwnershipReleasedAnnotation and
// lifts the block. The labels still link the objects to the machine, which is how CAPT finds
// them, here or from a management cluster the machine was moved to. When the Cluster is unpaused
// without a move, CAPT owns them again. With an external Tinkerbell cluster nothing is owned, so
// nothing blocks a move.

// guardMove keeps a running machine's Tinkerbell objects safe from a clusterctl move: it sets the
// block-move annotation and takes back the objects whose ownership was released.
func (scope *machineReconcileScope) guardMove() error {
	annotations := scope.tinkerbellMachine.GetAnnotations()
	_, blocked := annotations[clusterctlv1.BlockMoveAnnotation]
	_, released := annotations[OwnershipReleasedAnnotation]

	if scope.isExternal() {
		if !blocked && !released {
			return nil
		}

		return scope.patchMoveAnnotations(false, false)
	}

	if blocked && !released {
		return nil
	}

	// Block first: a move that starts while ownership is taken back must wait for it.
	if !blocked {
		if err := scope.patchMoveAnnotations(true, released); err != nil {
			return err
		}
	}

	if !released {
		return nil
	}

	if err := scope.forEachMoveObject(scope.adopt); err != nil {
		return fmt.Errorf("taking back the machine's Tinkerbell objects: %w", err)
	}

	return scope.patchMoveAnnotations(true, false)
}

// releaseForMove readies the machine of a paused Cluster for clusterctl move: it drops the
// machine's owner references from its Tinkerbell objects, after recording that they are released, then lifts the block-move annotation.
func (scope *machineReconcileScope) releaseForMove() error {
	if _, blocked := scope.tinkerbellMachine.GetAnnotations()[clusterctlv1.BlockMoveAnnotation]; !blocked {
		return nil
	}

	if scope.isExternal() {
		return scope.patchMoveAnnotations(false, false)
	}

	// Record the release first: if dropping the references or the last patch fails and the Cluster
	// is unpaused before the retry, guardMove sees the release and takes them back.
	if err := scope.patchMoveAnnotations(true, true); err != nil {
		return err
	}

	if err := scope.forEachMoveObject(scope.disown); err != nil {
		return fmt.Errorf("releasing the machine's Tinkerbell objects for clusterctl move: %w", err)
	}

	scope.log.Info("Released the machine's Tinkerbell objects; clusterctl move is no longer blocked")

	return scope.patchMoveAnnotations(false, true)
}

// patchMoveAnnotations sets or removes the block-move annotation and OwnershipReleasedAnnotation
// on the TinkerbellMachine.
func (scope *machineReconcileScope) patchMoveAnnotations(blocked, released bool) error {
	base := scope.tinkerbellMachine.DeepCopy()

	annotations := scope.tinkerbellMachine.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}

	setOrDelete(annotations, clusterctlv1.BlockMoveAnnotation, blocked)
	setOrDelete(annotations, OwnershipReleasedAnnotation, released)
	scope.tinkerbellMachine.SetAnnotations(annotations)

	if err := scope.client.Patch(scope.ctx, scope.tinkerbellMachine, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching the TinkerbellMachine's clusterctl move annotations: %w", err)
	}

	// The patch helper would otherwise send the resourceVersion it started from, and conflict.
	if scope.patchHelper != nil {
		helper, err := patch.NewHelper(scope.tinkerbellMachine, scope.client)
		if err != nil {
			return fmt.Errorf("initializing patch helper: %w", err)
		}

		scope.patchHelper = helper
	}

	return nil
}

func setOrDelete(annotations map[string]string, key string, set bool) {
	if set {
		annotations[key] = annotationTrue

		return
	}

	delete(annotations, key)
}

// forEachMoveObject calls fn for each Tinkerbell object of the machine that can carry its owner
// reference: those labelled for it in its own namespace (setResourceOwnership).
func (scope *machineReconcileScope) forEachMoveObject(fn func(client.Object) error) error {
	objects, err := scope.labelledObjects()
	if err != nil {
		return err
	}

	template, err := scope.ownTemplate()
	if err != nil {
		return err
	}

	if template != nil {
		objects = append(objects, template)
	}

	for _, obj := range objects {
		if err := fn(obj); err != nil {
			return err
		}
	}

	return nil
}

// uncachedReader reads Tinkerbell objects for a move: a Workflow, Task or Job created just before
// the pause may not be in the cache yet, and would keep its owner reference.
func (scope *machineReconcileScope) uncachedReader() client.Reader {
	if scope.apiReader != nil {
		return scope.apiReader
	}

	return scope.tinkerbellClient
}

// labelledObjects lists the Workflows, Tasks and bmc Jobs labelled for the machine in its own
// namespace.
func (scope *machineReconcileScope) labelledObjects() ([]client.Object, error) {
	workflows := &tinkv2.WorkflowList{}
	tasks := &tinkv2.TaskList{}
	jobs := &rufiov2.JobList{}

	for _, list := range []client.ObjectList{workflows, tasks, jobs} {
		if err := scope.uncachedReader().List(scope.ctx, list,
			client.InNamespace(scope.tinkerbellMachine.Namespace),
			client.MatchingLabels{
				LabelMachineName:      scope.tinkerbellMachine.Name,
				LabelMachineNamespace: scope.tinkerbellMachine.Namespace,
			},
		); err != nil {
			return nil, fmt.Errorf("listing %T: %w", list, err)
		}
	}

	objects := make([]client.Object, 0, len(workflows.Items)+len(tasks.Items)+len(jobs.Items)+1)
	for i := range workflows.Items {
		objects = append(objects, &workflows.Items[i])
	}

	for i := range tasks.Items {
		objects = append(objects, &tasks.Items[i])
	}

	for i := range jobs.Items {
		objects = append(objects, &jobs.Items[i])
	}

	return objects, nil
}

// ownTemplate returns the machine's v1alpha1 Template in its own namespace, or nil. The Template
// is named after the machine, and no longer served on every Tinkerbell.
func (scope *machineReconcileScope) ownTemplate() (*tinkv1.Template, error) {
	template := &tinkv1.Template{}

	err := scope.uncachedReader().Get(scope.ctx,
		types.NamespacedName{Namespace: scope.tinkerbellMachine.Namespace, Name: scope.tinkerbellMachine.Name}, template)

	switch {
	case err == nil && scope.ownsResource(template):
		return template, nil
	case err == nil, apierrors.IsNotFound(err), meta.IsNoMatchError(err):
		return nil, nil
	default:
		return nil, fmt.Errorf("getting the Template: %w", err)
	}
}

// disown removes the machine's owner reference from obj.
func (scope *machineReconcileScope) disown(obj client.Object) error {
	refs := obj.GetOwnerReferences()

	kept := make([]metav1.OwnerReference, 0, len(refs))
	for _, ref := range refs {
		if ref.UID != scope.tinkerbellMachine.UID {
			kept = append(kept, ref)
		}
	}

	if len(kept) == len(refs) {
		return nil
	}

	return scope.patchOwnerReferences(obj, func() error {
		obj.SetOwnerReferences(kept)

		return nil
	})
}

// adopt makes the machine the controller owner of obj again, replacing a reference to an earlier
// machine of the same name, such as the one a clusterctl move deleted.
func (scope *machineReconcileScope) adopt(obj client.Object) error {
	for _, ref := range obj.GetOwnerReferences() {
		if ref.UID == scope.tinkerbellMachine.UID {
			return nil
		}
	}

	return scope.patchOwnerReferences(obj, func() error {
		refs := obj.GetOwnerReferences()

		kept := make([]metav1.OwnerReference, 0, len(refs))
		for _, ref := range refs {
			if ref.Kind != "TinkerbellMachine" || ref.Name != scope.tinkerbellMachine.Name {
				kept = append(kept, ref)
			}
		}

		obj.SetOwnerReferences(kept)

		if err := controllerutil.SetControllerReference(scope.tinkerbellMachine, obj, scope.scheme); err != nil {
			return fmt.Errorf("setting controller reference: %w", err)
		}

		return nil
	})
}

// patchOwnerReferences patches obj after mutate changes its owner references, failing on a
// concurrent change instead of overwriting it.
func (scope *machineReconcileScope) patchOwnerReferences(obj client.Object, mutate func() error) error {
	base, ok := obj.DeepCopyObject().(client.Object)
	if !ok {
		return fmt.Errorf("copying %T", obj)
	}

	if err := mutate(); err != nil {
		return err
	}

	if err := scope.tinkerbellClient.Patch(scope.ctx, obj, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("patching the owner references of %T %s/%s: %w", obj, obj.GetNamespace(), obj.GetName(), err)
	}

	return nil
}
