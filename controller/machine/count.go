package machine

import (
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

// WorkflowCountedAnnotation marks a Workflow whose outcome CAPT has counted in its metrics, so that
// a reconcile reading the machine or the Workflow from a stale cache does not count it again.
const WorkflowCountedAnnotation = "capt.tinkerbell.org/counted"

// countOnce records on wf that its outcome was counted, and reports whether this call did. It
// reports false when wf was counted before or is gone, removed after it was handled. A stale wf
// fails with a conflict, and the reconcile is retried with fresh data. Any other failure, such as a
// missing patch permission, is logged and skips the metric.
func (scope *machineReconcileScope) countOnce(wf *tinkv2.Workflow) (bool, error) {
	if _, counted := wf.GetAnnotations()[WorkflowCountedAnnotation]; counted {
		return false, nil
	}

	base := wf.DeepCopy()

	annotations := wf.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}

	annotations[WorkflowCountedAnnotation] = annotationTrue
	wf.SetAnnotations(annotations)

	err := scope.tinkerbellClient.Patch(scope.ctx, wf, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))

	switch {
	case err == nil:
		return true, nil
	case apierrors.IsNotFound(err):
		return false, nil
	case apierrors.IsConflict(err):
		return false, fmt.Errorf("marking Workflow %s/%s counted: %w", wf.Namespace, wf.Name, err)
	default:
		// Counting is a metric and not a gate: an external cluster may not grant patch on
		// Workflows, and the lifecycle must go on without the sample.
		scope.log.Error(err, "could not mark the Workflow counted, its outcome is not counted in the metrics",
			"workflow", client.ObjectKeyFromObject(wf))

		return false, nil
	}
}

// countWorkflow counts wf's outcome as result in capt_workflows_total, once.
func (scope *machineReconcileScope) countWorkflow(wf *tinkv2.Workflow, result string) error {
	counted, err := scope.countOnce(wf)
	if err != nil {
		return err
	}

	if counted {
		metrics.Workflows.WithLabelValues(result).Inc()
	}

	return nil
}

// countDeprovision counts a deprovision outcome as result in capt_deprovisions_total: once for
// the machine's deprovision Workflow wf, and every time when there is none.
func (scope *machineReconcileScope) countDeprovision(wf *tinkv2.Workflow, result string) error {
	if wf != nil {
		counted, err := scope.countOnce(wf)
		if err != nil || !counted {
			return err
		}
	}

	metrics.Deprovisions.WithLabelValues(result).Inc()

	return nil
}
