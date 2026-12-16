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

// Package machine contains Cluster API controller for the TinkerbellMachine CR.
package machine

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/collections"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/cluster-api/util/paused"
	"sigs.k8s.io/cluster-api/util/predicates"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	"k8s.io/client-go/tools/record"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	tinkcluster "github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/cluster"
)

const (
	// LabelMachineName is the label key used on Tinkerbell resources to identify
	// the owning TinkerbellMachine by name.
	LabelMachineName = "capt.tinkerbell.org/machine-name"
	// LabelMachineNamespace is the label key used on Tinkerbell resources to identify
	// the owning TinkerbellMachine by namespace.
	LabelMachineNamespace = "capt.tinkerbell.org/machine-namespace"

	// IPAddressRequeueAfter bounds the wait for an IPAM provider to bind a claim. The owner
	// watch on IPAddressClaim is the fast path; this is the backstop.
	IPAddressRequeueAfter = 30 * time.Second
)

// TinkerbellMachineReconciler implements Reconciler interface by managing Tinkerbell machines.
type TinkerbellMachineReconciler struct {
	client.Client
	// TinkerbellClient is the client used for Tinkerbell CRD operations (Hardware, Task, Template,
	// Workflow, BMC Job). When targeting an external Tinkerbell cluster this differs from Client.
	TinkerbellClient client.Client
	// ExternalTinkerbell indicates whether TinkerbellClient targets an external Tinkerbell cluster.
	ExternalTinkerbell bool
	// APIReader reads Tinkerbell objects without the cache, for the objects clusterctl move must
	// not miss. Nil falls back to TinkerbellClient. Only used in local mode.
	APIReader client.Reader
	// WatchManager handles JIT per-namespace watches for Workflow, Task and Job objects
	// on the external Tinkerbell cluster. Nil in local mode.
	WatchManager     *tinkcluster.NamespaceWatchManager
	Scheme           *runtime.Scheme
	WatchFilterValue string

	// MaxProvisioningAttempts is how many Workflows CAPT creates to provision a machine before it
	// gives up. Zero means DefaultMaxProvisioningAttempts.
	MaxProvisioningAttempts int

	// ClusterCache gives access to workload clusters, for copying Hardware labels to Nodes. Nil
	// disables that.
	ClusterCache clustercache.ClusterCache

	// Recorder records the events of a TinkerbellMachine. Nil records nothing.
	Recorder record.EventRecorder
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachines,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachines/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachines/finalizers,verbs=update
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=machines;machines/status,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets;,verbs=get;list;watch
// +kubebuilder:rbac:groups=tinkerbell.org,resources=hardware;hardware/status,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=tinkerbell.org,resources=templates;templates/status,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=tinkerbell.org,resources=tasks,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=tinkerbell.org,resources=workflows;workflows/status,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=bmc.tinkerbell.org,resources=jobs,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=ipam.cluster.x-k8s.io,resources=ipaddressclaims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ipam.cluster.x-k8s.io,resources=ipaddresses,verbs=get;list;watch

// Reconcile ensures that all Tinkerbell machines are aligned with a given spec.
//
//nolint:funlen,cyclop
func (r *TinkerbellMachineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// If the TinkerbellMachineReconciler instant is invalid we can't continue. There's also no way
	// for us to recover the TinkerbellMachineReconciler instance (i.e. there's a programmer error).
	// To avoid continuously requeueing resources for the controller that will never resolve its
	// problem, we panic.
	if err := r.validate(); err != nil {
		panic(err)
	}

	log := ctrl.LoggerFrom(ctx)
	log.Info("starting reconcile")

	scope := &machineReconcileScope{
		log:                log,
		ctx:                ctx,
		tinkerbellMachine:  &infrastructurev1.TinkerbellMachine{},
		client:             r.Client,
		scheme:             r.Scheme,
		tinkerbellClient:   r.TinkerbellClient,
		apiReader:          r.APIReader,
		externalTinkerbell: r.ExternalTinkerbell,
		watchManager:       r.WatchManager,

		maxProvisioningAttempts: r.MaxProvisioningAttempts,
		clusterCache:            r.ClusterCache,
		recorder:                r.Recorder,
	}

	if err := r.Get(ctx, req.NamespacedName, scope.tinkerbellMachine); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("TinkerbellMachine not found")

			return ctrl.Result{}, nil
		}

		return ctrl.Result{}, fmt.Errorf("get TinkerbellMachine: %w", err)
	}

	patchHelper, err := patch.NewHelper(scope.tinkerbellMachine, r.Client)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("initialize patch helper: %w", err)
	}

	scope.patchHelper = patchHelper

	// Resolve the owner Machine and Cluster before checking pause state.
	// These may be nil if not yet assigned — EnsurePausedCondition handles a nil cluster
	// by only checking the TinkerbellMachine's own paused annotation.
	machine, err := util.GetOwnerMachine(ctx, scope.client, scope.tinkerbellMachine.ObjectMeta)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("getting owner Machine: %w", err)
	}

	var cluster *clusterv1.Cluster

	if machine != nil {
		cluster, err = util.GetClusterFromMetadata(ctx, scope.client, machine.ObjectMeta)
		if err != nil && !apierrors.IsNotFound(err) {
			return ctrl.Result{}, fmt.Errorf("getting cluster from metadata: %w", err)
		}
	}

	isPaused, _, err := paused.EnsurePausedCondition(ctx, r.Client, cluster, scope.tinkerbellMachine)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("ensuring paused condition: %w", err)
	}

	if isPaused {
		log.Info("TinkerbellMachine is paused, skipping reconciliation")

		// clusterctl move pauses the Cluster first and waits for the block to lift.
		if err := scope.releaseForMove(); err != nil {
			return ctrl.Result{}, err
		}

		return ctrl.Result{}, nil
	}

	if err := scope.guardMove(); err != nil {
		return ctrl.Result{}, err
	}

	machine, result, err := scope.deleteOrAwaitMachine(machine)
	if result != nil || err != nil {
		return ptr.Deref(result, ctrl.Result{}), err
	}

	// We need a bootstrap cloud config secret to bootstrap the node so we can't proceed without it.
	// Typically, this is something akin to cloud-init user-data.
	bootstrapCloudConfig, err := scope.getReadyBootstrapCloudConfig(machine)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("receiving bootstrap cloud config: %w", err)
	}

	if bootstrapCloudConfig == "" {
		const requeueAfter = 30 * time.Second

		return ctrl.Result{RequeueAfter: requeueAfter}, nil
	}

	tinkerbellCluster, err := scope.getReadyTinkerbellCluster(machine)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("getting TinkerbellCluster: %w", err)
	}

	if tinkerbellCluster == nil {
		log.Info("TinkerbellCluster is not ready yet")

		return ctrl.Result{}, nil
	}

	scope.machine = machine
	scope.bootstrapCloudConfig = bootstrapCloudConfig
	scope.tinkerbellCluster = tinkerbellCluster
	if err := scope.Reconcile(); err != nil {
		if errors.Is(err, errHardwareClaimRequeue) {
			log.V(4).Info("Hardware claim contention, requeuing", "error", err)

			return ctrl.Result{RequeueAfter: time.Second}, nil
		}

		if errors.Is(err, errWaitingForIPAddress) {
			log.Info("waiting for IP address allocation", "reason", err.Error())

			return ctrl.Result{RequeueAfter: IPAddressRequeueAfter}, nil
		}

		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: scope.requeueAfter}, nil
}

// deleteOrAwaitMachine handles what comes before provisioning. It deletes a TinkerbellMachine
// that is going away, and otherwise returns its Machine once that is ready to provision from: as
// a MachinePool member reads it, when it is one. A non-nil result ends the reconcile.
func (scope *machineReconcileScope) deleteOrAwaitMachine(machine *clusterv1.Machine) (*clusterv1.Machine, *ctrl.Result, error) {
	// A MachinePool member's Machine names its bootstrap data and version on the pool.
	resolved, reason, err := scope.poolMemberMachine(machine)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving MachinePool: %w", err)
	}

	// Deleting needs neither bootstrap data nor a version, which a MachinePool member whose Node
	// never registered does not have, so it does not wait for them.
	if machine != nil && scope.MachineScheduledForDeletion() {
		// The deprovision Workflow renders the machine variables, which need the Machine: as a
		// pool member reads it, unless its MachinePool is already gone.
		scope.machine = machine
		if resolved != nil {
			scope.machine = resolved
		}

		err := scope.DeleteMachineWithDependencies()

		return nil, &ctrl.Result{RequeueAfter: scope.requeueAfter}, err
	}

	if reason == "" {
		// Validate the Machine is ready for full reconciliation.
		reason, err = isMachineReady(resolved)
		if err != nil {
			return nil, nil, fmt.Errorf("validating Machine object: %w", err)
		}
	}

	if reason != "" {
		scope.log.Info("machine is not ready yet", "reason", reason)

		return nil, &ctrl.Result{}, nil
	}

	return resolved, nil, nil
}

// SetupWithManager configures reconciler with a given manager.
func (r *TinkerbellMachineReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager, options controller.Options, sm *runtime.Scheme) error {
	log := ctrl.LoggerFrom(ctx)

	clusterToObjectFunc, err := util.ClusterToTypedObjectsMapper(
		r.Client,
		&infrastructurev1.TinkerbellMachineList{},
		mgr.GetScheme(),
	)
	if err != nil {
		return fmt.Errorf("failed to create mapper for Cluster to TinkerbellMachines: %w", err)
	}

	ctrlBuilder := ctrl.NewControllerManagedBy(mgr).
		WithOptions(options).
		WithEventFilter(predicates.ResourceHasFilterLabel(sm, log, r.WatchFilterValue)).
		For(&infrastructurev1.TinkerbellMachine{}).
		Watches(
			&clusterv1.Machine{},
			handler.EnqueueRequestsFromMapFunc(
				util.MachineToInfrastructureMapFunc(infrastructurev1.GroupVersion.WithKind("TinkerbellMachine")),
			),
		).
		Watches(
			&infrastructurev1.TinkerbellCluster{},
			handler.EnqueueRequestsFromMapFunc(r.TinkerbellClusterToTinkerbellMachines(ctx)),
		).
		Watches(
			&clusterv1.Cluster{},
			handler.EnqueueRequestsFromMapFunc(clusterToObjectFunc),
			builder.WithPredicates(predicates.ClusterPausedTransitionsOrInfrastructureProvisioned(sm, log)),
		).
		// Claims live on the management cluster and are controller-owned by the machine, so
		// the provider binding an address wakes the machine without a resync.
		Watches(
			&ipamv1.IPAddressClaim{},
			handler.EnqueueRequestForOwner(
				mgr.GetScheme(),
				mgr.GetRESTMapper(),
				&infrastructurev1.TinkerbellMachine{},
				handler.OnlyControllerOwner(),
			),
		)

	// In local mode, watch the Workflow, Task and Job objects CAPT creates via owner
	// references on the management cluster (for backward compatibility with same-namespace
	// resources) and via labels (for cross-namespace resources).
	// In external mode, the WatchManager registers JIT per-namespace watches
	// dynamically when Hardware is selected.
	if !r.ExternalTinkerbell {
		for _, newObject := range []func() client.Object{
			func() client.Object { return &tinkv2.Workflow{} },
			func() client.Object { return &tinkv2.Task{} },
			func() client.Object { return &rufiov2.Job{} },
		} {
			ctrlBuilder = ctrlBuilder.
				Watches(
					newObject(),
					handler.EnqueueRequestForOwner(
						mgr.GetScheme(),
						mgr.GetRESTMapper(),
						&infrastructurev1.TinkerbellMachine{},
						handler.OnlyControllerOwner(),
					),
				).
				Watches(
					newObject(),
					handler.EnqueueRequestsFromMapFunc(labelToMachineMapper),
				)
		}
	}

	c, err := ctrlBuilder.Build(r)
	if err != nil {
		return fmt.Errorf("failed to create controller: %w", err)
	}

	// In JIT mode, provide the controller reference so the WatchManager can
	// register per-namespace watch sources dynamically during reconciliation.
	if r.WatchManager != nil {
		r.WatchManager.SetController(c)
	}

	return nil
}

// labelToMachineMapper maps a Tinkerbell resource (Workflow or Job) back to the
// owning TinkerbellMachine using the label-based ownership convention. This
// enables reconciliation for cross-namespace resources where Kubernetes
// OwnerReferences are not available.
func labelToMachineMapper(_ context.Context, o client.Object) []reconcile.Request {
	labels := o.GetLabels()
	name := labels[LabelMachineName]
	namespace := labels[LabelMachineNamespace]

	if name == "" || namespace == "" {
		return nil
	}

	return []reconcile.Request{
		{NamespacedName: types.NamespacedName{Name: name, Namespace: namespace}},
	}
}

// TinkerbellClusterToTinkerbellMachines is a handler.ToRequestsFunc to be used to enqeue requests for reconciliation
// of TinkerbellMachines.
func (r *TinkerbellMachineReconciler) TinkerbellClusterToTinkerbellMachines(ctx context.Context) handler.MapFunc {
	log := ctrl.LoggerFrom(ctx)

	return func(ctx context.Context, o client.Object) []ctrl.Request {
		c, ok := o.(*infrastructurev1.TinkerbellCluster)
		if !ok {
			log.Error(
				fmt.Errorf("expected a TinkerbellCluster but got a %T", o),
				"failed to get TinkerbellMachine for TinkerbellCluster",
			)

			return nil
		}

		log = log.WithValues("TinkerbellCluster", c.Name, "Namespace", c.Namespace)

		// Don't handle deleted TinkerbellClusters
		if !c.DeletionTimestamp.IsZero() {
			log.V(4).Info("TinkerbellCluster has a deletion timestamp, skipping mapping.")

			return nil
		}

		cluster, err := util.GetOwnerCluster(ctx, r.Client, c.ObjectMeta)

		switch {
		case apierrors.IsNotFound(err) || cluster == nil:
			log.Error(err, "owning cluster is not found, skipping mapping.")

			return nil
		case err != nil:
			log.Error(err, "failed to get owning cluster")

			return nil
		}

		machines, err := collections.GetFilteredMachinesForCluster(ctx, r.Client, cluster)
		if err != nil {
			log.Error(err, "failed to get Machines for Cluster")

			return nil
		}

		var result []ctrl.Request

		for _, m := range machines.UnsortedList() {
			if m.Spec.InfrastructureRef.Name == "" {
				continue
			}

			name := client.ObjectKey{Namespace: m.Namespace, Name: m.Spec.InfrastructureRef.Name}

			result = append(result, ctrl.Request{NamespacedName: name})
		}

		return result
	}
}

// validate validates if context configuration has all required fields properly populated.
func (r *TinkerbellMachineReconciler) validate() error {
	if r == nil {
		return ErrConfigurationNil
	}

	if r.Client == nil {
		return ErrMissingClient
	}

	if r.TinkerbellClient == nil {
		return ErrMissingTinkerbellClient
	}

	if r.Scheme == nil {
		return ErrMissingScheme
	}

	return nil
}
