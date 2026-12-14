/*
Copyright The Tinkerbell Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package machine_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"github.com/prometheus/client_golang/prometheus/testutil"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

// reconcileWithAttempts reconciles the test machine with the given --max-provisioning-attempts.
func reconcileWithAttempts(cl client.Client, maxAttempts int) error {
	scheme := runtime.NewScheme()
	_ = controller.AddToSchemeTinkerbell(scheme)
	_ = infrastructurev1.AddToScheme(scheme)
	_ = clusterv1.AddToScheme(scheme)
	_ = ipamv1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	r := &machine.TinkerbellMachineReconciler{
		Client:                  cl,
		TinkerbellClient:        cl,
		Scheme:                  scheme,
		MaxProvisioningAttempts: maxAttempts,
	}

	if _, err := r.Reconcile(context.TODO(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace},
	}); err != nil {
		return fmt.Errorf("reconciling: %w", err)
	}

	return nil
}

// failedProvisioning returns a client holding a machine on its attempt-th provisioning attempt,
// whose Workflow ended in state, and an inline Task CAPT created for it.
// The Workflow outcomes failedProvisioning sets up.
const (
	attemptFailed = iota
	attemptTimedOut
	attemptSucceeded
)

func failedProvisioning(t *testing.T, attempts int32, state int, provisioned bool) client.Client {
	t.Helper()

	hardwareUUID := uuid.New().String()

	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tm.Status.ProvisioningAttempts = attempts

	wf := validWorkflow(tinkerbellMachineName, clusterNamespace)
	wf.Labels = map[string]string{
		machine.LabelMachineName:      tinkerbellMachineName,
		machine.LabelMachineNamespace: clusterNamespace,
	}
	switch state {
	case attemptFailed:
		wf.Status = workflowAt(metav1.ConditionFalse, tinkv2.ReasonActionFailed, tinkv2.ActionStateFailed, "image not found")
	case attemptTimedOut:
		wf.Status = workflowAt(metav1.ConditionFalse, tinkv2.ReasonTimedOut, tinkv2.ActionStateFailed, "image not found")
	default:
		wf.Status = workflowAt(metav1.ConditionTrue, tinkv2.ReasonSucceeded, tinkv2.ActionStateSucceeded, "")
	}

	task := &tinkv2.Task{ObjectMeta: metav1.ObjectMeta{
		Name:      tinkerbellMachineName + "-install",
		Namespace: clusterNamespace,
		Labels:    wf.Labels,
	}}

	hw := validHardware(hardwareName, hardwareUUID, hardwareIP)
	if provisioned {
		hw.Annotations = map[string]string{machine.HardwareProvisionedAnnotation: "true"}
	}

	return kubernetesClientWithObjects(t, []runtime.Object{
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		hw,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		wf,
		task,
	})
}

func workflowExists(g Gomega, cl client.Client) bool {
	err := cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, &tinkv2.Workflow{})
	if apierrors.IsNotFound(err) {
		return false
	}

	g.Expect(err).NotTo(HaveOccurred())

	return true
}

func TestFailedWorkflowIsRecreated(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		state  int
		reason string
		result string
	}{
		"failed":    {state: attemptFailed, reason: infrastructurev1.WorkflowFailedReason, result: metrics.ResultFailed},
		"timed_out": {state: attemptTimedOut, reason: infrastructurev1.WorkflowTimedOutReason, result: metrics.ResultTimedOut},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			cl := failedProvisioning(t, 1, tc.state, false)

			retriesBefore := testutil.ToFloat64(metrics.ProvisioningRetries)
			workflowsBefore := testutil.ToFloat64(metrics.Workflows.WithLabelValues(tc.result))

			g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed(), "a retried Workflow is not a reconcile error")

			// Other tests run in parallel and count too, so only growth is certain.
			g.Expect(testutil.ToFloat64(metrics.ProvisioningRetries)).To(BeNumerically(">=", retriesBefore+1))
			g.Expect(testutil.ToFloat64(metrics.Workflows.WithLabelValues(tc.result))).To(BeNumerically(">=", workflowsBefore+1))
			g.Expect(workflowExists(g, cl)).To(BeFalse(), "the failed Workflow is removed")

			err := cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName + "-install", Namespace: clusterNamespace}, &tinkv2.Task{})
			g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the machine's Tasks are removed with it")

			tm := getTinkerbellMachine(g, cl)
			provisioned := conditions.Get(tm, infrastructurev1.ProvisionedCondition)
			g.Expect(provisioned).NotTo(BeNil())
			g.Expect(provisioned.Reason).To(Equal(tc.reason))
			g.Expect(provisioned.Message).To(And(ContainSubstring("image not found"), ContainSubstring("attempt 1 of 3")))

			g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())
			g.Expect(workflowExists(g, cl)).To(BeTrue(), "the next reconcile creates a new Workflow")
			g.Expect(getTinkerbellMachine(g, cl).Status.ProvisioningAttempts).To(BeEquivalentTo(2))
		})
	}
}

func TestRetryLimitStopsRecreating(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cl := failedProvisioning(t, 3, attemptFailed, false)

	g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed(), "giving up is not a reconcile error")
	g.Expect(workflowExists(g, cl)).To(BeTrue(), "the last failed Workflow is kept for inspection")

	provisioned := conditions.Get(getTinkerbellMachine(g, cl), infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Reason).To(Equal(infrastructurev1.ProvisioningRetryLimitReachedReason))
	g.Expect(provisioned.Message).To(ContainSubstring("image not found"))
}

func TestUnsetAttemptsCountAsOne(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// A machine provisioned by an earlier CAPT has no count: its Workflow is its first attempt.
	cl := failedProvisioning(t, 0, attemptFailed, false)

	g.Expect(reconcileWithAttempts(cl, 1)).To(Succeed())
	g.Expect(workflowExists(g, cl)).To(BeTrue())

	provisioned := conditions.Get(getTinkerbellMachine(g, cl), infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Reason).To(Equal(infrastructurev1.ProvisioningRetryLimitReachedReason))
}

func TestProvisionedMachineIsNeverRetried(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cl := failedProvisioning(t, 1, attemptFailed, true)

	g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())
	g.Expect(workflowExists(g, cl)).To(BeTrue(), "nothing is removed from a provisioned machine")
	g.Expect(getTinkerbellMachine(g, cl).Status.ProvisioningAttempts).To(BeEquivalentTo(1))
}

func TestWorkflowThatFailedAfterItsActionsIsNotRetried(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Tinkerbell fails a Workflow whose post step failed although every action succeeded: the OS
	// is installed and the machine may have joined. Re-imaging it would be wrong.
	cl := failedProvisioning(t, 1, attemptFailed, false)

	wf := &tinkv2.Workflow{}
	key := types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}
	g.Expect(cl.Get(context.Background(), key, wf)).To(Succeed())
	// The task failed in its boot operations after its Actions, ejecting the ISO.
	wf.Status.Conditions[0].Reason = tinkv2.ReasonBootFailed
	wf.Status.Tasks[0].Actions = []tinkv2.ActionStatus{
		{Action: tinkv2.Action{Name: "image2disk"}, State: tinkv2.ActionStateSucceeded},
		{Action: tinkv2.Action{Name: "kexec"}, State: tinkv2.ActionStateSucceeded},
	}
	g.Expect(cl.Update(context.Background(), wf)).To(Succeed())

	g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())
	g.Expect(workflowExists(g, cl)).To(BeTrue(), "the Workflow is kept and not recreated")
	g.Expect(getTinkerbellMachine(g, cl).Status.ProvisioningAttempts).To(BeEquivalentTo(1))

	provisioned := conditions.Get(getTinkerbellMachine(g, cl), infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Reason).To(Equal(infrastructurev1.WorkflowFailedReason))
	g.Expect(provisioned.Message).To(ContainSubstring("after its actions succeeded"))
}

// A Workflow whose outcome was counted is marked, so that a reconcile reading the machine from a
// stale cache, before its condition says it was reported, does not count it again.
func TestWorkflowOutcomeIsMarkedCounted(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		attempts    int32
		state       int
		provisioned bool
	}{
		"kept after the last attempt": {attempts: 3, state: attemptFailed},
		"succeeded":                   {attempts: 1, state: attemptSucceeded},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			cl := failedProvisioning(t, tc.attempts, tc.state, tc.provisioned)
			g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())

			wf := &tinkv2.Workflow{}
			g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, wf)).To(Succeed())
			g.Expect(wf.Annotations).To(HaveKey(machine.WorkflowCountedAnnotation))
		})
	}
}

// A cluster that does not grant patch on Workflows cannot mark them counted; the failed Workflow is
// recreated all the same.
func TestFailedWorkflowIsRecreatedWithoutWorkflowPatch(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	fake, ok := failedProvisioning(t, 1, attemptFailed, false).(client.WithWatch)
	g.Expect(ok).To(BeTrue())

	cl := interceptor.NewClient(fake, interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, isWorkflow := obj.(*tinkv2.Workflow); isWorkflow {
				return apierrors.NewForbidden(tinkv2.GroupVersion.WithResource("workflows").GroupResource(), obj.GetName(), nil)
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})

	g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())
	g.Expect(workflowExists(g, cl)).To(BeFalse(), "the failed Workflow is removed")
	g.Expect(getTinkerbellMachine(g, cl).Status.ProvisioningAttempts).To(BeEquivalentTo(1))
}

// Success is counted before the Hardware is marked provisioned: a count that conflicts is retried
// before the provisioned shortcut would skip it, so its samples are not lost.
func TestSuccessIsCountedBeforeHardwareIsProvisioned(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	fake, ok := failedProvisioning(t, 1, attemptSucceeded, false).(client.WithWatch)
	g.Expect(ok).To(BeTrue())

	conflicts := 1
	cl := interceptor.NewClient(fake, interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, isWorkflow := obj.(*tinkv2.Workflow); isWorkflow && conflicts > 0 {
				conflicts--

				return apierrors.NewConflict(tinkv2.GroupVersion.WithResource("workflows").GroupResource(), obj.GetName(), errCounting)
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})

	hardwareProvisioned := func() bool {
		hw := &tinkv2.Hardware{}
		g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, hw)).To(Succeed())

		return hw.Annotations[machine.HardwareProvisionedAnnotation] == "true"
	}

	g.Expect(reconcileWithAttempts(cl, 3)).NotTo(Succeed(), "the conflict is retried")
	g.Expect(hardwareProvisioned()).To(BeFalse(), "the Hardware is not marked while the outcome is uncounted")

	g.Expect(reconcileWithAttempts(cl, 3)).To(Succeed())
	g.Expect(hardwareProvisioned()).To(BeTrue())

	wf := &tinkv2.Workflow{}
	g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, wf)).To(Succeed())
	g.Expect(wf.Annotations).To(HaveKey(machine.WorkflowCountedAnnotation))
}

var errCounting = errors.New("the Workflow changed")
