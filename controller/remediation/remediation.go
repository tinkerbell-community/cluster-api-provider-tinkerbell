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

// Package remediation contains the controller for TinkerbellRemediation: it power cycles an
// unhealthy machine through its BMC, and only hands the Machine back to its owner for
// replacement when that does not help.
package remediation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/annotations"
	"sigs.k8s.io/cluster-api/util/conditions"
	v1beta1conditions "sigs.k8s.io/cluster-api/util/conditions/deprecated/v1beta1"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/cluster-api/util/predicates"
	"sigs.k8s.io/cluster-api/util/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/bmcjob"
)

const (
	// pollInterval is how often a power cycle in progress is checked. Rufio Jobs are polled
	// rather than watched, so remediation works the same against a remote Tinkerbell cluster.
	pollInterval = 15 * time.Second

	defaultRetryLimit     = 1
	defaultTimeoutSeconds = 600

	outOfServiceTaintKey = "node.kubernetes.io/out-of-service"
)

// OutOfServiceTaint is the taint put on the Node of a powered-off machine, so that Kubernetes
// deletes its pods and detaches their volumes instead of waiting for a kubelet that is gone.
func OutOfServiceTaint() corev1.Taint {
	return corev1.Taint{Key: outOfServiceTaintKey, Value: "nodeshutdown", Effect: corev1.TaintEffectNoExecute}
}

// Reconciler reconciles TinkerbellRemediations.
type Reconciler struct {
	// Client is the management cluster client.
	Client client.Client
	// TinkerbellClient reads Hardware and creates bmc Jobs; it differs from Client when
	// Tinkerbell runs in another cluster.
	TinkerbellClient client.Client
	// ClusterCache reaches workload clusters, to taint Nodes. Nil skips tainting.
	ClusterCache     clustercache.ClusterCache
	WatchFilterValue string
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellremediations;tinkerbellremediations/status;tinkerbellremediations/finalizers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellremediationtemplates,verbs=get;list;watch
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=machines/status,verbs=get;update;patch

// Reconcile power cycles the machine a TinkerbellRemediation names.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (result ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)

	rem := &infrastructurev1.TinkerbellRemediation{}
	if err := r.Client.Get(ctx, req.NamespacedName, rem); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	helper, err := patch.NewHelper(rem, r.Client)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("initializing patch helper: %w", err)
	}

	defer func() {
		if err := helper.Patch(ctx, rem); err != nil && !apierrors.IsNotFound(err) {
			reterr = errors.Join(reterr, fmt.Errorf("patching TinkerbellRemediation: %w", err))
		}
	}()

	m, err := util.GetOwnerMachine(ctx, r.Client, rem.ObjectMeta)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("getting the Machine: %w", err)
	}

	if !rem.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.reconcileDelete(ctx, rem, m)
	}

	if m == nil {
		// The Machine is gone; its garbage collection removes this object too.
		return ctrl.Result{}, nil
	}

	cluster, err := util.GetClusterFromMetadata(ctx, r.Client, m.ObjectMeta)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("getting the Cluster: %w", err)
	}

	if annotations.IsPaused(cluster, m) || annotations.HasPaused(rem) {
		log.Info("the Machine or the remediation is paused, not remediating")

		return ctrl.Result{}, nil
	}

	controllerutil.AddFinalizer(rem, infrastructurev1.RemediationFinalizer)

	switch rem.Status.Phase {
	case infrastructurev1.RemediationPhaseEscalated:
		return ctrl.Result{}, nil
	case infrastructurev1.RemediationPhaseWaiting:
		return r.wait(ctx, rem, m)
	default:
		return r.powerCycle(ctx, rem, m)
	}
}

// powerCycle powers the machine off, fences its Node, and powers it on again, one reconcile per
// step, each step a Rufio Job named after the attempt.
func (r *Reconciler) powerCycle(ctx context.Context, rem *infrastructurev1.TinkerbellRemediation, m *clusterv1.Machine) (ctrl.Result, error) {
	target, why, err := r.target(ctx, m)
	if err != nil {
		return ctrl.Result{}, err
	}

	if why != "" {
		return ctrl.Result{}, r.escalate(ctx, rem, m, why)
	}

	rem.Status.Phase = infrastructurev1.RemediationPhaseRunning
	offName := fmt.Sprintf("%s-remediation-%d", m.Name, rem.Status.RetryCount)

	off, err := r.ensureJob(ctx, offName, target, rufiov2.PowerActionHardOff)
	if err != nil {
		return ctrl.Result{}, err
	}

	switch done, failed := bmcjob.Completed(off); {
	case failed:
		return ctrl.Result{}, r.escalate(ctx, rem, m, fmt.Sprintf("powering the machine off failed (bmc Job %s/%s)", off.Namespace, off.Name))
	case !done:
		rem.Status.Message = "powering the machine off"

		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	onName := offName + "-on"

	// Fence the Node once, between power off and power on.
	if exists, err := r.jobExists(ctx, onName, target.namespace); err != nil {
		return ctrl.Result{}, err
	} else if !exists && !rem.Status.OutOfServiceTaintAdded {
		rem.Status.OutOfServiceTaintAdded = r.setTaint(ctx, m, true)
	}

	on, err := r.ensureJob(ctx, onName, target, rufiov2.PowerActionOn)
	if err != nil {
		return ctrl.Result{}, err
	}

	switch done, failed := bmcjob.Completed(on); {
	case failed:
		return ctrl.Result{}, r.escalate(ctx, rem, m, fmt.Sprintf("powering the machine on failed (bmc Job %s/%s)", on.Namespace, on.Name))
	case !done:
		rem.Status.Message = "powering the machine on"

		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	rem.Status.Phase = infrastructurev1.RemediationPhaseWaiting
	rem.Status.LastRemediated = &metav1.Time{Time: r.now()}
	rem.Status.Message = "the machine was power cycled; waiting for the MachineHealthCheck to find it healthy"
	record.Eventf(rem, "PowerCycled", "Machine %s was power cycled (attempt %d)", m.Name, rem.Status.RetryCount+1)

	return ctrl.Result{RequeueAfter: timeout(rem)}, nil
}

// wait gives the machine until the timeout to recover; the MachineHealthCheck deletes the
// remediation when it does. Otherwise the machine is power cycled again or, after the last
// retry, escalated.
func (r *Reconciler) wait(ctx context.Context, rem *infrastructurev1.TinkerbellRemediation, m *clusterv1.Machine) (ctrl.Result, error) {
	if rem.Status.LastRemediated != nil {
		if remaining := rem.Status.LastRemediated.Add(timeout(rem)).Sub(r.now()); remaining > 0 {
			return ctrl.Result{RequeueAfter: remaining}, nil
		}
	}

	rem.Status.RetryCount++

	if rem.Status.RetryCount >= retryLimit(rem) {
		return ctrl.Result{}, r.escalate(ctx, rem, m,
			fmt.Sprintf("the machine is still unhealthy after %d power cycle(s)", rem.Status.RetryCount))
	}

	return r.powerCycle(ctx, rem, m)
}

// escalate hands the Machine back to its owner, a MachineSet or the control plane provider,
// which replaces it with its own safety checks.
func (r *Reconciler) escalate(ctx context.Context, rem *infrastructurev1.TinkerbellRemediation, m *clusterv1.Machine, message string) error {
	helper, err := patch.NewHelper(m, r.Client)
	if err != nil {
		return fmt.Errorf("initializing the Machine patch helper: %w", err)
	}

	conditions.Set(m, metav1.Condition{
		Type:    clusterv1.MachineOwnerRemediatedCondition,
		Status:  metav1.ConditionFalse,
		Reason:  clusterv1.MachineOwnerRemediatedWaitingForRemediationReason,
		Message: message,
	})
	v1beta1conditions.MarkFalse(m, clusterv1.MachineOwnerRemediatedV1Beta1Condition, clusterv1.WaitingForRemediationV1Beta1Reason,
		clusterv1.ConditionSeverityWarning, "%s", message)

	if err := helper.Patch(ctx, m,
		patch.WithOwnedConditions{Conditions: []string{clusterv1.MachineOwnerRemediatedCondition}},
		patch.WithOwnedV1Beta1Conditions{Conditions: []clusterv1.ConditionType{clusterv1.MachineOwnerRemediatedV1Beta1Condition}},
	); err != nil {
		return fmt.Errorf("asking the owner of Machine %s to remediate it: %w", m.Name, err)
	}

	rem.Status.Phase = infrastructurev1.RemediationPhaseEscalated
	rem.Status.Message = message

	metrics.Remediations.WithLabelValues(metrics.ResultEscalated).Inc()
	record.Warnf(rem, "Escalated", "Machine %s is handed to its owner for replacement: %s", m.Name, message)

	return nil
}

// reconcileDelete removes the out-of-service taint the remediation added, while the Machine still
// runs on the Node, and lets the object go.
func (r *Reconciler) reconcileDelete(ctx context.Context, rem *infrastructurev1.TinkerbellRemediation, m *clusterv1.Machine) error {
	if !controllerutil.ContainsFinalizer(rem, infrastructurev1.RemediationFinalizer) {
		return nil
	}

	if rem.Status.OutOfServiceTaintAdded && m != nil && m.DeletionTimestamp.IsZero() {
		if !r.setTaint(ctx, m, false) {
			return fmt.Errorf("removing the out-of-service taint from Node %s: the workload cluster is not reachable yet", m.Status.NodeRef.Name)
		}
	}

	if rem.Status.Phase == infrastructurev1.RemediationPhaseWaiting {
		// The MachineHealthCheck deleted the remediation because the Machine is healthy again.
		metrics.Remediations.WithLabelValues(metrics.ResultRecovered).Inc()
	}

	controllerutil.RemoveFinalizer(rem, infrastructurev1.RemediationFinalizer)

	return nil
}

// powerTarget is the Hardware a remediation power cycles, and where its Jobs go.
type powerTarget struct {
	hardware  types.NamespacedName
	namespace string
	labels    map[string]string
}

// target finds the Hardware of m. It returns why m cannot be power cycled instead, for a reason
// that will not change by waiting: the machine was never provisioned, or has no BMC.
func (r *Reconciler) target(ctx context.Context, m *clusterv1.Machine) (powerTarget, string, error) {
	tm := &infrastructurev1.TinkerbellMachine{}

	err := r.Client.Get(ctx, types.NamespacedName{Namespace: m.Namespace, Name: m.Spec.InfrastructureRef.Name}, tm)

	switch {
	case apierrors.IsNotFound(err):
		return powerTarget{}, fmt.Sprintf("TinkerbellMachine %s does not exist", m.Spec.InfrastructureRef.Name), nil
	case err != nil:
		return powerTarget{}, "", fmt.Errorf("getting the TinkerbellMachine: %w", err)
	}

	provisioned := tm.Status.Ready || (tm.Status.Initialization != nil && tm.Status.Initialization.Provisioned != nil && *tm.Status.Initialization.Provisioned)
	if !provisioned || tm.Spec.HardwareName == "" {
		return powerTarget{}, "the machine was never provisioned", nil
	}

	hwKey := types.NamespacedName{Namespace: cmp.Or(tm.Status.TargetNamespace, tm.Namespace), Name: tm.Spec.HardwareName}
	hw := &tinkv2.Hardware{}

	err = r.TinkerbellClient.Get(ctx, hwKey, hw)

	switch {
	case apierrors.IsNotFound(err):
		return powerTarget{}, fmt.Sprintf("Hardware %s does not exist", hwKey), nil
	case err != nil:
		return powerTarget{}, "", fmt.Errorf("getting the Hardware: %w", err)
	case !bmcjob.HasBMC(hw):
		return powerTarget{}, fmt.Sprintf("Hardware %s has no BMC to power cycle it with", hwKey), nil
	}

	return powerTarget{
		hardware:  hwKey,
		namespace: hwKey.Namespace,
		labels: map[string]string{
			machine.LabelMachineName:      tm.Name,
			machine.LabelMachineNamespace: tm.Namespace,
		},
	}, "", nil
}

// ensureJob returns the Job named name, creating it to run action when it does not exist.
func (r *Reconciler) ensureJob(ctx context.Context, name string, target powerTarget, action rufiov2.PowerAction) (*rufiov2.Job, error) {
	job := &rufiov2.Job{}

	err := r.TinkerbellClient.Get(ctx, types.NamespacedName{Namespace: target.namespace, Name: name}, job)
	if err == nil {
		return job, nil
	}

	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("getting bmc Job %s: %w", name, err)
	}

	job = bmcjob.New(name, target.namespace, target.hardware, bmcjob.Power(action))
	job.Labels = target.labels

	if err := r.TinkerbellClient.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return nil, fmt.Errorf("creating bmc Job %s: %w", name, err)
	}

	return job, nil
}

// jobExists reports whether the Job named name exists.
func (r *Reconciler) jobExists(ctx context.Context, name, namespace string) (bool, error) {
	err := r.TinkerbellClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &rufiov2.Job{})

	switch {
	case err == nil:
		return true, nil
	case apierrors.IsNotFound(err):
		return false, nil
	default:
		return false, fmt.Errorf("getting bmc Job %s: %w", name, err)
	}
}

// setTaint adds or removes the out-of-service taint on m's Node. It reports whether the Node
// is now as asked: false when the workload cluster cannot be reached, which never blocks the
// power cycle itself. A Node that does not exist counts as untainted.
func (r *Reconciler) setTaint(ctx context.Context, m *clusterv1.Machine, tainted bool) bool {
	log := ctrl.LoggerFrom(ctx)

	if r.ClusterCache == nil || m.Status.NodeRef.Name == "" {
		return !tainted
	}

	workload, err := r.ClusterCache.GetClient(ctx, client.ObjectKey{Namespace: m.Namespace, Name: m.Spec.ClusterName})
	if err != nil {
		log.Info("cannot reach the workload cluster to change the out-of-service taint", "error", err.Error())

		return false
	}

	node := &corev1.Node{}
	if err := workload.Get(ctx, client.ObjectKey{Name: m.Status.NodeRef.Name}, node); err != nil {
		if apierrors.IsNotFound(err) {
			return !tainted
		}

		log.Info("cannot read the Node to change the out-of-service taint", "error", err.Error())

		return false
	}

	isOutOfService := func(t corev1.Taint) bool { return t.Key == outOfServiceTaintKey && t.Effect == corev1.TaintEffectNoExecute }
	if slices.ContainsFunc(node.Spec.Taints, isOutOfService) == tainted {
		return true
	}

	base := node.DeepCopy()
	if tainted {
		node.Spec.Taints = append(node.Spec.Taints, OutOfServiceTaint())
	} else {
		node.Spec.Taints = slices.DeleteFunc(node.Spec.Taints, isOutOfService)
	}

	if err := workload.Patch(ctx, node, client.MergeFrom(base)); err != nil {
		log.Info("cannot change the out-of-service taint", "error", err.Error())

		return false
	}

	return true
}

func (r *Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}

	return time.Now()
}

func timeout(rem *infrastructurev1.TinkerbellRemediation) time.Duration {
	seconds := rem.Spec.Strategy.TimeoutSeconds
	if seconds <= 0 {
		seconds = defaultTimeoutSeconds
	}

	return time.Duration(seconds) * time.Second
}

func retryLimit(rem *infrastructurev1.TinkerbellRemediation) int32 {
	if rem.Spec.Strategy.RetryLimit <= 0 {
		return defaultRetryLimit
	}

	return rem.Spec.Strategy.RetryLimit
}

// SetupWithManager registers the controller.
func (r *Reconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager, options controller.Options, scheme *runtime.Scheme) error {
	log := ctrl.LoggerFrom(ctx)

	if err := ctrl.NewControllerManagedBy(mgr).
		WithOptions(options).
		WithEventFilter(predicates.ResourceHasFilterLabel(scheme, log, r.WatchFilterValue)).
		For(&infrastructurev1.TinkerbellRemediation{}).
		Complete(r); err != nil {
		return fmt.Errorf("setting up the TinkerbellRemediation controller: %w", err)
	}

	return nil
}
