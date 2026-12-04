package machine //nolint:testpackage

import (
	"context"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"github.com/prometheus/client_golang/prometheus/testutil"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

// A Workflow's outcome is counted once: a reconcile that reads it again, from a stale cache or
// after it was counted, does not count it again.
func Test_countOnce(t *testing.T) {
	t.Parallel()

	newWorkflow := func(g Gomega, scope *machineReconcileScope) *tinkv2.Workflow {
		wf := &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{Name: "machine-1", Namespace: bmcTestNamespace}}
		g.Expect(scope.tinkerbellClient.Create(scope.ctx, wf)).To(Succeed())

		return wf
	}

	t.Run("counts a Workflow the first time", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := bmcTestScope(g)
		wf := newWorkflow(g, scope)

		counted, err := scope.countOnce(wf)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(counted).To(BeTrue())

		got := &tinkv2.Workflow{}
		g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(wf), got)).To(Succeed())
		g.Expect(got.Annotations).To(HaveKey(WorkflowCountedAnnotation))
	})

	t.Run("does not count it again", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := bmcTestScope(g)
		wf := newWorkflow(g, scope)

		_, err := scope.countOnce(wf.DeepCopy())
		g.Expect(err).NotTo(HaveOccurred())

		fresh := &tinkv2.Workflow{}
		g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(wf), fresh)).To(Succeed())

		counted, err := scope.countOnce(fresh)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(counted).To(BeFalse())
	})

	t.Run("a stale copy conflicts instead of counting", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := bmcTestScope(g)
		wf := newWorkflow(g, scope)
		stale := wf.DeepCopy()

		_, err := scope.countOnce(wf)
		g.Expect(err).NotTo(HaveOccurred())

		counted, err := scope.countOnce(stale)
		g.Expect(apierrors.IsConflict(err)).To(BeTrue(), "got %v", err)
		g.Expect(counted).To(BeFalse())
	})

	t.Run("a Patch that is forbidden skips the metric without an error", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := bmcTestScope(g)
		wf := newWorkflow(g, scope)
		forbidWorkflowPatch(scope)

		counted, err := scope.countOnce(wf)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(counted).To(BeFalse())
	})

	t.Run("a Workflow already removed is not counted", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := bmcTestScope(g)
		wf := newWorkflow(g, scope)
		g.Expect(scope.tinkerbellClient.Delete(scope.ctx, wf.DeepCopy())).To(Succeed())

		counted, err := scope.countOnce(wf)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(counted).To(BeFalse())
	})
}

// A deprovision outcome is counted once, also when a later reconcile reads the removed Workflow
// from a stale cache. Not parallel: it asserts exact counter values, and parallel tests only run
// once the sequential ones are done.
func TestDeprovisionOutcomeIsCountedOnce(t *testing.T) { //nolint:paralleltest // exact counter values
	for name, tc := range map[string]struct { //nolint:paralleltest // exact counter values
		state  tinkv2.State
		result string
	}{
		"succeeded": {state: tinkv2.StateSuccess, result: metrics.ResultSucceeded},
		"failed":    {state: tinkv2.StateFailed, result: metrics.ResultFailed},
	} {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)

			scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: tc.state})

			hw := &tinkv2.Hardware{}
			g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())

			wf := &tinkv2.Workflow{}
			g.Expect(dpGet(g, scope, dpMachine+"-deprovision", wf)).To(BeTrue())
			stale := wf.DeepCopy()

			before := testutil.ToFloat64(metrics.Deprovisions.WithLabelValues(tc.result))

			_, err := scope.followDeprovision(hw, wf)
			g.Expect(err).NotTo(HaveOccurred())

			_, err = scope.followDeprovision(hw, stale)
			g.Expect(err).NotTo(HaveOccurred())

			g.Expect(testutil.ToFloat64(metrics.Deprovisions.WithLabelValues(tc.result))).To(Equal(before + 1))
		})
	}
}

// forbidWorkflowPatch makes every Workflow Patch on scope's Tinkerbell client fail as an external
// cluster without the patch verb does.
func forbidWorkflowPatch(scope *machineReconcileScope) {
	scope.tinkerbellClient = interceptor.NewClient(scope.tinkerbellClient.(client.WithWatch), interceptor.Funcs{ //nolint:forcetypeassert // the fake client is a WithWatch
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, ok := obj.(*tinkv2.Workflow); ok {
				return apierrors.NewForbidden(schema.GroupResource{Group: "tinkerbell.org", Resource: "workflows"}, obj.GetName(), nil)
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})
}

// Counting is a metric and not a gate: an external cluster that does not grant patch on Workflows
// still has its deprovision finish.
func TestDeprovisionOutcomeWithoutWorkflowPatch(t *testing.T) {
	t.Parallel()

	for name, state := range map[string]tinkv2.State{
		"succeeded": tinkv2.StateSuccess,
		"failed":    tinkv2.StateFailed,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: state})
			forbidWorkflowPatch(scope)

			g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))
			g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeFalse(), "the deprovision Workflow is removed")
		})
	}
}
