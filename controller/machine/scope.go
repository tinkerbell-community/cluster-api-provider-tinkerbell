/*
Copyright 2022 The Tinkerbell Authors.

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

package machine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientrecord "k8s.io/client-go/tools/record"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/cluster-api/util/labels"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/cluster-api/util/record"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/go-logr/logr"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	tinkcluster "github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/cluster"
)

const (
	providerIDPlaceholder = "PROVIDER_ID"
)

var (
	// ErrMachineVersionEmpty is the error returned when Version is not set on the parent Machine.
	ErrMachineVersionEmpty = fmt.Errorf("machine version is empty")

	// ErrConfigurationNil is the error returned when TinkerbellMachineReconciler or TinkerbellClusterReconciler is nil.
	ErrConfigurationNil = fmt.Errorf("configuration is nil")

	// ErrMissingClient is the error returned when TinkerbellMachineReconciler or TinkerbellClusterReconciler do
	// not have a Client configured.
	ErrMissingClient = fmt.Errorf("client is nil")

	// ErrMissingTinkerbellClient is the error returned when TinkerbellMachineReconciler does not have
	// the required Tinkerbell client configured.
	ErrMissingTinkerbellClient = fmt.Errorf("tinkerbell client is nil")

	// ErrMissingScheme is the error returned when TinkerbellMachineReconciler does not have
	// a Scheme configured.
	ErrMissingScheme = fmt.Errorf("scheme is nil")

	// ErrMissingBootstrapDataSecretValueKey is the error returned when the Secret referenced for bootstrap data
	// is missing the value key.
	ErrMissingBootstrapDataSecretValueKey = fmt.Errorf("retrieving bootstrap data: secret value key is missing")

	// ErrBootstrapUserDataEmpty is the error returned when the referenced bootstrap data is empty.
	ErrBootstrapUserDataEmpty = fmt.Errorf("received bootstrap user data is empty")
)

type machineReconcileScope struct {
	log                  logr.Logger
	ctx                  context.Context
	tinkerbellMachine    *infrastructurev1.TinkerbellMachine
	patchHelper          *patch.Helper
	client               client.Client // management cluster client for CAPI objects
	scheme               *runtime.Scheme
	machine              *clusterv1.Machine
	tinkerbellCluster    *infrastructurev1.TinkerbellCluster
	bootstrapCloudConfig string

	// Tinkerbell cluster fields — in local mode tinkerbellClient == client;
	// in external mode it targets a separate Tinkerbell cluster.
	tinkerbellClient   client.Client
	externalTinkerbell bool // true when tinkerbellClient targets an external cluster

	// apiReader reads uncached; nil means tinkerbellClient.
	apiReader client.Reader

	// reservedAddress is the IPAM address applied to the Hardware during this reconcile, found
	// by MAC rather than position. Nil when no pool is configured.
	reservedAddress *hardwareAddress

	watchManager *tinkcluster.NamespaceWatchManager

	// maxProvisioningAttempts bounds how many Workflows are created to provision the machine;
	// zero means DefaultMaxProvisioningAttempts.
	maxProvisioningAttempts int

	// clusterCache gives access to the workload cluster; nil disables what needs it.
	clusterCache clustercache.ClusterCache

	// requeueAfter, when set, is when the machine is reconciled again without an event: while
	// deletion waits on a deprovision Workflow, or a workload cluster cannot be reached.
	requeueAfter time.Duration

	// recorder, when set, receives the events recorded on the TinkerbellMachine; otherwise they
	// go to Cluster API's global recorder, which the manager initializes.
	recorder clientrecord.EventRecorder
}

// requeue asks for the machine to be reconciled again within d.
func (scope *machineReconcileScope) requeue(d time.Duration) {
	if d > 0 && (scope.requeueAfter == 0 || d < scope.requeueAfter) {
		scope.requeueAfter = d
	}
}

func (scope *machineReconcileScope) addFinalizer() error {
	// Migrate from the legacy finalizer name (without a path separator) to the
	// new domain-qualified name. Remove the old one first to avoid carrying both.
	controllerutil.RemoveFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineLegacyFinalizer)
	controllerutil.AddFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineFinalizer)

	if err := scope.patch(); err != nil {
		return fmt.Errorf("patching TinkerbellMachine object with finalizer: %w", err)
	}

	return nil
}

// isExternal returns true when the Tinkerbell client targets an external
// Tinkerbell cluster, i.e. a different cluster than the CAPT management client.
func (scope *machineReconcileScope) isExternal() bool {
	return scope.externalTinkerbell
}

// tinkerbellNamespace returns the namespace on the Tinkerbell cluster where
// resources (Template, Workflow, Job) should be created or looked up.
// The value is persisted in Status.TargetNamespace during ensureHardware and
// must be set before this method is called.
func (scope *machineReconcileScope) tinkerbellNamespace() string {
	return scope.tinkerbellMachine.Status.TargetNamespace
}

// setResourceOwnership configures ownership on obj.
//
// Labels (LabelMachineName + LabelMachineNamespace) are always set so that
// label-based watches and cleanup work regardless of namespace placement.
//
// A standard controller owner reference is additionally set when the resource
// lives in the same namespace as the TinkerbellMachine AND we are not in
// external mode (owner references cannot cross namespace or cluster boundaries).
func (scope *machineReconcileScope) setResourceOwnership(obj client.Object) error {
	labels := obj.GetLabels()
	if labels == nil {
		labels = make(map[string]string, 2)
	}

	labels[LabelMachineName] = scope.tinkerbellMachine.Name
	labels[LabelMachineNamespace] = scope.tinkerbellMachine.Namespace
	obj.SetLabels(labels)

	// Owner references only work within the same namespace on the same cluster.
	if !scope.isExternal() && obj.GetNamespace() == scope.tinkerbellMachine.Namespace {
		if err := controllerutil.SetControllerReference(scope.tinkerbellMachine, obj, scope.scheme); err != nil {
			return fmt.Errorf("setting controller reference: %w", err)
		}
	}

	return nil
}

// warnf records a Warning event on the TinkerbellMachine.
func (scope *machineReconcileScope) warnf(reason, format string, args ...any) {
	if scope.recorder != nil {
		scope.recorder.Eventf(scope.tinkerbellMachine, corev1.EventTypeWarning, reason, format, args...)

		return
	}

	record.Warnf(scope.tinkerbellMachine, reason, format, args...)
}

// eventf records a Normal event on the TinkerbellMachine.
func (scope *machineReconcileScope) eventf(reason, format string, args ...any) {
	if scope.recorder != nil {
		scope.recorder.Eventf(scope.tinkerbellMachine, corev1.EventTypeNormal, reason, format, args...)

		return
	}

	record.Eventf(scope.tinkerbellMachine, reason, format, args...)
}

type errRequeueRequested struct{}

func (e *errRequeueRequested) Error() string {
	return "requeue requested"
}

// ensureWorkflow returns the machine's Workflow, creating it, and the Tasks or Template it runs,
// when it does not exist yet (see createWorkflow).
func (scope *machineReconcileScope) ensureWorkflow(hw *tinkv2.Hardware) (*tinkv2.Workflow, error) {
	wf, err := scope.getWorkflow()

	switch {
	case apierrors.IsNotFound(err):
		if err := scope.createWorkflow(hw); err != nil {
			return nil, fmt.Errorf("failed to create workflow: %w", err)
		}

		scope.tinkerbellMachine.Status.ProvisioningAttempts++

		return nil, &errRequeueRequested{}
	case err != nil:
		return nil, fmt.Errorf("failed to get workflow: %w", err)
	default:
	}

	return wf, nil
}

func (scope *machineReconcileScope) Reconcile() error {
	defer func() {
		scope.setReadySummary()

		// make sure we do not create orphaned objects.
		if err := scope.addFinalizer(); err != nil {
			scope.log.Error(err, "error adding finalizer")
		}
	}()

	hw, err := scope.ensureHardware()
	scope.reportHardwareSelection(err)

	if err != nil {
		return fmt.Errorf("failed to ensure hardware: %w", err)
	}

	// The address must be known before status reports it and before the Workflow that
	// installs with it is created.
	if err := scope.reconcileIPAM(hw); err != nil {
		return fmt.Errorf("reconciling IPAM: %w", err)
	}

	if err := scope.setStatus(hw); err != nil {
		return fmt.Errorf("setting machine status: %w", err)
	}

	return scope.reconcile(hw)
}

func (scope *machineReconcileScope) reconcile(hw *tinkv2.Hardware) error { //nolint:cyclop // this is broken up as best as possible, at the moment.
	// If the workflow has completed the TinkerbellMachine is ready.
	if v, found := hw.GetAnnotations()[HardwareProvisionedAnnotation]; found && v == annotationTrue {
		scope.log.Info("Marking TinkerbellMachine as Ready")
		scope.setProvisioned()
		scope.tinkerbellMachine.Status.Ready = true
		scope.tinkerbellMachine.Status.Initialization = &infrastructurev1.TinkerbellMachineInitializationStatus{
			Provisioned: new(true),
		}

		// A provisioned machine is never re-imaged on a spec change, which is what makes
		// Cluster API in-place updates viable here. The one thing that can still go wrong is
		// the node failing to return from the reboot an in-place OS upgrade performs, so
		// offer it a BMC power cycle if it has been stalled too long.
		scope.reconcileNodeLabels(hw)

		if err := scope.reconcileInPlaceRecovery(hw, DefaultInPlaceRecoveryTimeout); err != nil {
			return fmt.Errorf("reconciling in-place update recovery: %w", err)
		}

		return nil
	}

	// Hardware a previous machine left installed with this machine's image is powered on
	// instead of provisioned.
	if reused, err := scope.reconcileReuse(hw); err != nil || reused {
		return err
	}

	wf, err := scope.ensureWorkflow(hw)
	if err != nil {
		if errors.Is(err, &errRequeueRequested{}) {
			scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
				infrastructurev1.WaitingForWorkflowReason, "the Workflow was created")

			return nil
		}

		return fmt.Errorf("ensure workflow returned: %w", err)
	}

	// Tinkerbell leaves a Workflow it cannot render unstarted; say why rather than wait silently.
	if msg := notRenderedMessage(wf); msg != "" {
		scope.warnf(workflowNotRenderedReason, "Workflow %s/%s does not render: %s", wf.Namespace, wf.Name, msg)
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.WorkflowNotRenderedReason, msg)

		return fmt.Errorf("%w: %s", errWorkflowNotRendered, msg)
	}

	// What was reported before this reconcile: reportWorkflow overwrites it.
	previousReason := conditions.GetReason(scope.tinkerbellMachine, infrastructurev1.ProvisionedCondition)

	scope.reportWorkflow(wf)

	switch outcomeOf(wf) {
	case workflowFailed, workflowTimedOut:
		return scope.retryProvisioning(wf, previousReason)
	case workflowSucceeded:
		scope.log.Info("Marking TinkerbellMachine as Ready")
		scope.tinkerbellMachine.Status.Ready = true
		scope.tinkerbellMachine.Status.Initialization = &infrastructurev1.TinkerbellMachineInitializationStatus{
			Provisioned: new(true),
		}

		// Count first: once the Hardware is marked, the provisioned shortcut above never counts
		// this Workflow, and a count that conflicted would lose its samples. A later failure to
		// mark the Hardware retries without counting twice, thanks to the counted annotation.
		if err := scope.observeProvisioned(wf); err != nil {
			return err
		}

		if err := scope.patchHardwareAnnotations(hw, map[string]string{HardwareProvisionedAnnotation: annotationTrue}); err != nil {
			return fmt.Errorf("failed to patch hardware: %w", err)
		}

		return nil
	default:
		return nil
	}
}

func (scope *machineReconcileScope) setStatus(hw *tinkv2.Hardware) error {
	if hw == nil {
		hw = &tinkv2.Hardware{}

		namespacedName := types.NamespacedName{
			Name:      scope.tinkerbellMachine.Spec.HardwareName,
			Namespace: scope.tinkerbellNamespace(),
		}

		if err := scope.tinkerbellClient.Get(scope.ctx, namespacedName, hw); err != nil {
			return fmt.Errorf("getting Hardware: %w", err)
		}
	}

	ip, err := scope.machineAddress(hw)
	if err != nil {
		return fmt.Errorf("extracting Hardware IP address: %w", err)
	}

	scope.tinkerbellMachine.Status.Addresses = []corev1.NodeAddress{
		{
			Type:    corev1.NodeInternalIP,
			Address: ip,
		},
	}

	return scope.patch()
}

// machineAddress is the address reported for the machine: the IPAM reservation applied this
// reconcile when there is one (it lives on whichever interface carries the claimed MAC, not
// necessarily the primary one), otherwise the primary interface's address as before.
func (scope *machineReconcileScope) machineAddress(hw *tinkv2.Hardware) (string, error) {
	if scope.reservedAddress != nil {
		return scope.reservedAddress.address, nil
	}

	return hardwareIP(hw)
}

// MachineScheduledForDeletion implements machineReconcileContext interface method
// using TinkerbellMachine deletion timestamp.
func (scope *machineReconcileScope) MachineScheduledForDeletion() bool {
	return !scope.tinkerbellMachine.DeletionTimestamp.IsZero()
}

// DeleteMachineWithDependencies removes the template, task and workflow objects associated with given machine.
func (scope *machineReconcileScope) DeleteMachineWithDependencies() error { //nolint:cyclop
	scope.log.Info("Removing machine", "hardwareName", scope.tinkerbellMachine.Spec.HardwareName)

	if err := scope.ensureDeletionWatch(); err != nil {
		return err
	}

	defer scope.recordDeletionProgress()

	// If TargetNamespace was never persisted (e.g. the machine was deleted
	// before hardware selection completed), fall back to the machine's own
	// namespace so that cleanup lookups have a valid namespace.
	if scope.tinkerbellMachine.Status.TargetNamespace == "" {
		scope.tinkerbellMachine.Status.TargetNamespace = scope.tinkerbellMachine.Namespace
	}

	// Fetch hw for the machine.
	hw := &tinkv2.Hardware{}

	err := scope.getHardwareForMachine(hw)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	// If the Hardware is not found, we can't do any BMC operations. In this case we just remove all
	// the other dependencies and remove the finalizer from the TinkerbellMachine object so that it can be deleted.
	if apierrors.IsNotFound(err) {
		scope.log.Info("Hardware not found, only template, tasks, workflow and finalizer will be removed",
			"hardwareName", scope.tinkerbellMachine.Spec.HardwareName,
		)

		if err := scope.removeDependencies(); err != nil {
			return err
		}

		if err := scope.removeDeprovisionWorkflow(); err != nil {
			return err
		}

		return scope.releaseClaimAndFinalizer()
	}

	// The deprovision Workflow's Tasks are the machine's too; keep them while it may run.
	if err := scope.removeDependenciesExcept(scope.deprovisionTaskNames()); err != nil {
		return err
	}

	done, err := scope.reconcileDeprovision(hw)
	if err != nil {
		return fmt.Errorf("deprovisioning Hardware: %w", err)
	}

	if !done {
		return nil
	}

	// The hardware has no BMC.
	// Remove finalizers and let machine object delete.
	if !hasBMC(hw) {
		scope.log.Info("Hardware has no BMC connection or reference; skipping hardware power off",
			"Hardware", hw.Name)

		if err := scope.releaseHardware(hw); err != nil {
			return fmt.Errorf("error releasing Hardware: %w", err)
		}

		return scope.releaseClaimAndFinalizer()
	}

	scope.setDeleting(infrastructurev1.PoweringOffHardwareReason, "")

	if err := scope.ensureBMCJobCompletionForDelete(hw); err != nil {
		return fmt.Errorf("error ensuring BMC job completion for delete: %w", err)
	}

	scope.setDeleting(infrastructurev1.ReleasingHardwareReason, "")

	if err := scope.releaseHardware(hw); err != nil {
		return fmt.Errorf("error releasing Hardware: %w", err)
	}

	if err := scope.releaseClaimAndFinalizer(); err != nil {
		return fmt.Errorf("error removing finalizer: %w", err)
	}

	return nil
}

// recordDeletionProgress writes the conditions and annotations of each deletion step while the
// machine still exists; once its finalizer is gone it may not.
func (scope *machineReconcileScope) recordDeletionProgress() {
	if !controllerutil.ContainsFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineFinalizer) {
		return
	}

	if err := scope.patch(); err != nil {
		scope.log.Error(err, "recording deletion progress")
	}
}

// ensureDeletionWatch makes sure, in external mode, that events of the Workflows and Jobs in the
// Hardware's namespace reach this controller while deletion waits on them, after a restart too.
func (scope *machineReconcileScope) ensureDeletionWatch() error {
	if scope.watchManager == nil {
		return nil
	}

	if err := scope.watchManager.EnsureWatch(scope.ctx, scope.tinkerbellMachine.Status.TargetNamespace); err != nil {
		return fmt.Errorf("ensuring namespace watch for %q: %w", scope.tinkerbellMachine.Status.TargetNamespace, err)
	}

	return nil
}

// removeDependencies removes the Template, Tasks and Workflow linked to the Machine/Hardware.
func (scope *machineReconcileScope) removeDependencies() error {
	return scope.removeDependenciesExcept(nil)
}

// removeDependenciesExcept removes the Template, the Tasks other than those named in keep, and
// the provisioning Workflow of the machine.
func (scope *machineReconcileScope) removeDependenciesExcept(keep map[string]bool) error {
	if err := scope.removeTemplate(); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("removing Template: %w", err)
	}

	if err := scope.removeTasks(keep); err != nil {
		return fmt.Errorf("removing Tasks: %w", err)
	}

	if err := scope.removeWorkflow(); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("removing Workflow: %w", err)
	}

	return nil
}

// releaseClaimAndFinalizer gives back what the machine holds on the management cluster and
// lets the TinkerbellMachine go: the IPAM claim first, then the finalizer.
func (scope *machineReconcileScope) releaseClaimAndFinalizer() error {
	if err := scope.releaseIPAddressClaim(); err != nil {
		return fmt.Errorf("releasing IPAddressClaim: %w", err)
	}

	return scope.removeFinalizer()
}

func (scope *machineReconcileScope) removeFinalizer() error {
	controllerutil.RemoveFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineFinalizer)
	controllerutil.RemoveFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineLegacyFinalizer)

	scope.log.Info("Patching Machine object to remove finalizer")

	return scope.patch()
}

// patch commits all done changes to TinkerbellMachine object. If patching fails, error
// is returned.
func (scope *machineReconcileScope) patch() error {
	// TODO: Improve control on when to patch the object.
	if err := scope.patchHelper.Patch(scope.ctx, scope.tinkerbellMachine); err != nil {
		return fmt.Errorf("patching machine object: %w", err)
	}

	return nil
}

// poolMemberMachine returns machine as the rest of the reconciler reads it.
//
// Cluster API creates a MachinePool member's Machine with an empty bootstrap data secret name,
// no bootstrap config reference and no version until its Node registers: the pool's machine
// template carries them. For a member, a copy is returned with those filled in from the
// MachinePool, so the bootstrap data, the version check and the Workflow variables read the pool's.
// The copy is for reading only and must never be written back. Any other Machine is returned as
// is. A non-empty reason says why the reconcile has to wait.
func (scope *machineReconcileScope) poolMemberMachine(machine *clusterv1.Machine) (*clusterv1.Machine, string, error) {
	if machine == nil || !labels.IsMachinePoolOwned(machine) {
		return machine, "", nil
	}

	pool, err := util.GetMachinePoolByLabels(scope.ctx, scope.client, machine.Namespace, machine.Labels)
	if err != nil {
		return nil, "", fmt.Errorf("getting MachinePool of Machine %s: %w", machine.Name, err)
	}

	if pool == nil {
		return nil, fmt.Sprintf("the MachinePool of Machine %s does not exist", machine.Name), nil
	}

	template := pool.Spec.Template.Spec

	member := machine.DeepCopy()
	member.Spec.Bootstrap.DataSecretName = template.Bootstrap.DataSecretName
	member.Spec.Bootstrap.ConfigRef = template.Bootstrap.ConfigRef

	if member.Spec.Version == "" {
		member.Spec.Version = template.Version
	}

	return member, "", nil
}

// isMachineReady validates that given Machine object is ready for further processing.
//
// If machine is not ready, string reason is returned.
//
// If machine is ready, empty string is returned.
func isMachineReady(machine *clusterv1.Machine) (string, error) {
	if machine == nil {
		return "Machine Controller has not yet set OwnerRef", nil
	}

	if machine.Spec.Bootstrap.DataSecretName == nil {
		return "retrieving bootstrap data: linked Machine's bootstrap.dataSecretName is not available yet", nil
	}

	// Spec says this field is optional, but @detiber says it's effectively required,
	// so treat it as so.
	if machine.Spec.Version == "" {
		return "", ErrMachineVersionEmpty
	}

	return "", nil
}

// getReadyBootstrapCloudConfig returns initialized bootstrap cloud config for a given machine.
//
// If bootstrap cloud config is not yet initialized, empty string is returned.
func (scope *machineReconcileScope) getReadyBootstrapCloudConfig(machine *clusterv1.Machine) (string, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: machine.Namespace, Name: *machine.Spec.Bootstrap.DataSecretName}

	if err := scope.client.Get(scope.ctx, key, secret); err != nil {
		return "", fmt.Errorf("retrieving bootstrap data secret: %w", err)
	}

	bootstrapUserData, ok := secret.Data["value"]
	if !ok {
		return "", ErrMissingBootstrapDataSecretValueKey
	}

	if len(bootstrapUserData) == 0 {
		return "", ErrBootstrapUserDataEmpty
	}

	return string(bootstrapUserData), nil
}

// getTinkerbellCluster returns associated TinkerbellCluster object for a given machine.
func (scope *machineReconcileScope) getReadyTinkerbellCluster(machine *clusterv1.Machine) (*infrastructurev1.TinkerbellCluster, error) {
	cluster, err := util.GetClusterFromMetadata(scope.ctx, scope.client, machine.ObjectMeta)
	if err != nil {
		return nil, fmt.Errorf("getting cluster from metadata: %w", err)
	}

	tinkerbellCluster := &infrastructurev1.TinkerbellCluster{}
	tinkerbellClusterNamespacedName := client.ObjectKey{
		Namespace: scope.tinkerbellMachine.Namespace,
		Name:      cluster.Spec.InfrastructureRef.Name,
	}

	if err := scope.client.Get(scope.ctx, tinkerbellClusterNamespacedName, tinkerbellCluster); err != nil {
		return nil, fmt.Errorf("getting TinkerbellCluster object: %w", err)
	}

	// Use OR (not AND): the v1beta2 transitional contract requires "one of"
	// status.ready or status.initialization.provisioned. Pre-v0.7 clusters
	// upgraded in-place only have status.ready set.
	if !tinkerbellCluster.Status.Ready &&
		(tinkerbellCluster.Status.Initialization == nil || tinkerbellCluster.Status.Initialization.Provisioned == nil || !*tinkerbellCluster.Status.Initialization.Provisioned) {
		scope.log.Info("cluster not ready yet")

		return nil, nil
	}

	return tinkerbellCluster, nil
}
