/*
Copyright 2026 The Tinkerbell Authors.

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

// Package machinepool contains the Cluster API controller for the TinkerbellMachinePool CR.
//
// A TinkerbellMachinePool backs a Cluster API MachinePool with one TinkerbellMachine per replica
// and opts into MachinePool Machines, so Cluster API creates a Machine for each. Everything a
// replica does on Tinkerbell, from claiming Hardware to provisioning and releasing it, is the
// TinkerbellMachine controller's; this controller only decides how many replicas there are and
// which ones go. It removes a replica by deleting its Machine, so the node is drained first.
package machinepool

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/collections"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/cluster-api/util/labels/format"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/cluster-api/util/paused"
	"sigs.k8s.io/cluster-api/util/predicates"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const (
	machinePoolKind = "TinkerbellMachinePool"
	machineKind     = "TinkerbellMachine"
)

// TinkerbellMachinePoolReconciler reconciles TinkerbellMachinePools.
type TinkerbellMachinePoolReconciler struct {
	client.Client
	WatchFilterValue string
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinepools,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinepools/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachines,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=machinepools;machinepools/status,verbs=get;list;watch
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=machines,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=clusters;clusters/status,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

// Reconcile brings a TinkerbellMachinePool's TinkerbellMachines to the number its MachinePool asks
// for, replacing those created from an outdated configuration one at a time.
func (r *TinkerbellMachinePoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)

	pool := &infrastructurev1.TinkerbellMachinePool{}
	if err := r.Get(ctx, req.NamespacedName, pool); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}

		return ctrl.Result{}, fmt.Errorf("getting TinkerbellMachinePool: %w", err)
	}

	machinePool, cluster, err := r.owners(ctx, pool)
	if err != nil {
		return ctrl.Result{}, err
	}

	isPaused, _, err := paused.EnsurePausedCondition(ctx, r.Client, cluster, pool)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("ensuring paused condition: %w", err)
	}

	if isPaused {
		log.Info("TinkerbellMachinePool is paused, skipping reconciliation")

		return ctrl.Result{}, nil
	}

	patchHelper, err := patch.NewHelper(pool, r.Client)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("initializing patch helper: %w", err)
	}

	defer func() {
		if err := patchHelper.Patch(ctx, pool, patch.WithOwnedConditions{Conditions: []string{
			infrastructurev1.ReplicasReadyCondition,
		}}); err != nil {
			reterr = errors.Join(reterr, fmt.Errorf("patching TinkerbellMachinePool: %w", err))
		}
	}()

	if !pool.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.reconcileDelete(ctx, log, pool)
	}

	return ctrl.Result{}, r.reconcileNormal(ctx, log, cluster, machinePool, pool)
}

// owners returns the MachinePool that owns pool and its Cluster. Either is nil when it does not
// exist (yet): deleting the pool needs neither, and the MachinePool may already be gone.
func (r *TinkerbellMachinePoolReconciler) owners(
	ctx context.Context,
	pool *infrastructurev1.TinkerbellMachinePool,
) (*clusterv1.MachinePool, *clusterv1.Cluster, error) {
	machinePool, err := util.GetOwnerMachinePool(ctx, r.Client, pool.ObjectMeta)
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, nil, fmt.Errorf("getting owner MachinePool: %w", err)
	}

	if machinePool == nil {
		return nil, nil, nil
	}

	cluster, err := util.GetClusterByName(ctx, r.Client, machinePool.Namespace, machinePool.Spec.ClusterName)
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, nil, fmt.Errorf("getting Cluster: %w", err)
	}

	if apierrors.IsNotFound(err) {
		cluster = nil
	}

	return machinePool, cluster, nil
}

// member is one of the pool's TinkerbellMachines and what the pool needs to know about it.
type member struct {
	tm *infrastructurev1.TinkerbellMachine

	// machine owns tm. Cluster API creates it shortly after tm; it is nil until then.
	machine *clusterv1.Machine

	// deleting is set when tm or its Machine is being deleted.
	deleting bool

	provisioned bool

	// upToDate is set when tm was created from the pool's current configuration and installer
	// image.
	upToDate bool

	// deleteRequested is set when the Machine carries clusterv1.DeleteMachineAnnotation, as the
	// cluster autoscaler does on the node it scales down.
	deleteRequested bool

	// unhealthy is set when a MachineHealthCheck found the Machine unhealthy and left its
	// remediation to the Machine's owner, which for a MachinePool Machine is this controller.
	unhealthy bool
}

func (r *TinkerbellMachinePoolReconciler) reconcileNormal(
	ctx context.Context,
	log logr.Logger,
	cluster *clusterv1.Cluster,
	machinePool *clusterv1.MachinePool,
	pool *infrastructurev1.TinkerbellMachinePool,
) error {
	if machinePool == nil {
		log.Info("Waiting for the MachinePool controller to set the owner reference")

		return nil
	}

	if cluster == nil {
		log.Info("Waiting for the Cluster to exist", "cluster", machinePool.Spec.ClusterName)

		return nil
	}

	// The finalizer is persisted before anything it has to clean up is created; adding it
	// changes the object, so the reconcile that follows creates the replicas.
	if controllerutil.AddFinalizer(pool, infrastructurev1.MachinePoolFinalizer) {
		return nil
	}

	pool.Status.InfrastructureMachineKind = machineKind

	image, reason, err := r.installerImage(ctx, machinePool)
	if err != nil {
		return err
	}

	members, err := r.members(ctx, pool, image)
	if err != nil {
		return err
	}

	if err := r.syncInPlace(ctx, log, pool, members); err != nil {
		return err
	}

	desired := int(ptr.Deref(machinePool.Spec.Replicas, 1))

	if reason != "" {
		// Without bootstrap data a replica can neither boot nor say which image it installed.
		setStatus(pool, members, desired)
		conditions.Set(pool, metav1.Condition{
			Type:    infrastructurev1.ReplicasReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  infrastructurev1.WaitingForBootstrapDataReason,
			Message: reason,
		})

		return nil
	}

	if err := r.remediate(ctx, log, members); err != nil {
		return err
	}

	if err := r.scale(ctx, log, cluster, machinePool, pool, members, desired, image); err != nil {
		return err
	}

	setStatus(pool, members, desired)

	// A pool has no infrastructure of its own; waiting for its replicas would hold up a pool
	// that is short of Hardware.
	pool.Status.Initialization = &infrastructurev1.TinkerbellMachinePoolInitializationStatus{
		Provisioned: ptr.To(true),
	}
	pool.Status.Ready = true

	return nil
}

// installerImage returns the installer image the pool's bootstrap data names, or a reason to wait
// when there is no bootstrap data yet. The image is empty when the bootstrap provider does not
// record one.
func (r *TinkerbellMachinePoolReconciler) installerImage(ctx context.Context, machinePool *clusterv1.MachinePool) (string, string, error) {
	name := ptr.Deref(machinePool.Spec.Template.Spec.Bootstrap.DataSecretName, "")
	if name == "" {
		return "", "Waiting for the bootstrap provider to provide bootstrap data", nil
	}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: machinePool.Namespace, Name: name}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "", fmt.Sprintf("Waiting for bootstrap data Secret %s", name), nil
		}

		return "", "", fmt.Errorf("getting bootstrap data Secret %s: %w", name, err)
	}

	return secret.Annotations[infrastructurev1.InstallerImageAnnotation], "", nil
}

// members returns the TinkerbellMachines the pool created, recognized by their owner reference to
// it, with what scaling needs to know about each.
func (r *TinkerbellMachinePoolReconciler) members(
	ctx context.Context,
	pool *infrastructurev1.TinkerbellMachinePool,
	image string,
) ([]member, error) {
	var list infrastructurev1.TinkerbellMachineList
	if err := r.List(ctx, &list, client.InNamespace(pool.Namespace)); err != nil {
		return nil, fmt.Errorf("listing TinkerbellMachines: %w", err)
	}

	var members []member

	for i := range list.Items {
		tm := &list.Items[i]
		if !ownedBy(tm, pool) {
			continue
		}

		m, err := r.newMember(ctx, tm, pool, image)
		if err != nil {
			return nil, err
		}

		members = append(members, m)
	}

	return members, nil
}

// newMember returns what scaling needs to know about tm, one of pool's TinkerbellMachines.
func (r *TinkerbellMachinePoolReconciler) newMember(
	ctx context.Context,
	tm *infrastructurev1.TinkerbellMachine,
	pool *infrastructurev1.TinkerbellMachinePool,
	image string,
) (member, error) {
	machine, err := util.GetOwnerMachine(ctx, r.Client, tm.ObjectMeta)
	if err != nil && !apierrors.IsNotFound(err) {
		return member{}, fmt.Errorf("getting Machine of TinkerbellMachine %s: %w", tm.Name, err)
	}

	m := member{
		tm:       tm,
		machine:  machine,
		deleting: !tm.DeletionTimestamp.IsZero(),
		provisioned: tm.Status.Ready ||
			(tm.Status.Initialization != nil && ptr.Deref(tm.Status.Initialization.Provisioned, false)),
		upToDate: configMatches(tm, pool) &&
			(image == "" || tm.Annotations[infrastructurev1.PoolInstallerImageAnnotation] == image),
	}

	if machine != nil {
		m.deleting = m.deleting || !machine.DeletionTimestamp.IsZero()
		_, m.deleteRequested = machine.Annotations[clusterv1.DeleteMachineAnnotation]
		m.unhealthy = collections.IsUnhealthyAndOwnerRemediated(machine)
	}

	return m, nil
}

// configMatches reports whether tm has the pool's configuration, leaving out what the pool
// updates on a replica in place (see syncInPlace).
func configMatches(tm *infrastructurev1.TinkerbellMachine, pool *infrastructurev1.TinkerbellMachinePool) bool {
	have, want := tm.Spec.TinkerbellMachineConfig.DeepCopy(), pool.Spec.TinkerbellMachineConfig.DeepCopy()
	have.Deprovision, want.Deprovision = nil, nil
	have.ReuseInstalledImage, want.ReuseInstalledImage = false, false

	return apiequality.Semantic.DeepEqual(have, want)
}

// syncInPlace copies to the pool's replicas what a provisioned machine no longer reads, or reads
// only when it is deleted: the deprovision Tasks and reuseInstalledImage. A change to them needs
// no replacement, and a replica replaced for new deprovision Tasks would still be deprovisioned
// the old way. A replica already being deleted keeps what it has.
func (r *TinkerbellMachinePoolReconciler) syncInPlace(
	ctx context.Context,
	log logr.Logger,
	pool *infrastructurev1.TinkerbellMachinePool,
	members []member,
) error {
	for _, m := range members {
		if m.deleting {
			continue
		}

		if apiequality.Semantic.DeepEqual(m.tm.Spec.Deprovision, pool.Spec.Deprovision) &&
			m.tm.Spec.ReuseInstalledImage == pool.Spec.ReuseInstalledImage {
			continue
		}

		before := m.tm.DeepCopy()
		m.tm.Spec.Deprovision = pool.Spec.Deprovision.DeepCopy()
		m.tm.Spec.ReuseInstalledImage = pool.Spec.ReuseInstalledImage

		if err := r.Patch(ctx, m.tm, client.MergeFrom(before)); err != nil {
			return fmt.Errorf("updating TinkerbellMachine %s in place: %w", m.tm.Name, err)
		}

		log.Info("Updated a replica in place", "tinkerbellMachine", m.tm.Name)
	}

	return nil
}

func ownedBy(tm *infrastructurev1.TinkerbellMachine, pool *infrastructurev1.TinkerbellMachinePool) bool {
	return slices.ContainsFunc(tm.OwnerReferences, func(ref metav1.OwnerReference) bool {
		return ref.UID == pool.UID
	})
}

// scale creates or removes replicas so that desired ones remain, and otherwise replaces one
// outdated replica at a time.
//
// A replica is removed before its replacement is provisioned: there is rarely spare Hardware to
// add one first, and the replacement claims Hardware like any other machine, including the one
// the removed replica releases. A replacement that finds no Hardware holds the update until one
// is free.
func (r *TinkerbellMachinePoolReconciler) scale(
	ctx context.Context,
	log logr.Logger,
	cluster *clusterv1.Cluster,
	machinePool *clusterv1.MachinePool,
	pool *infrastructurev1.TinkerbellMachinePool,
	members []member,
	desired int,
	image string,
) error {
	active := slices.DeleteFunc(slices.Clone(members), func(m member) bool { return m.deleting })

	switch {
	case len(active) < desired:
		for range desired - len(active) {
			if err := r.createMember(ctx, log, cluster, machinePool, pool, image); err != nil {
				return err
			}
		}

		return nil
	case len(active) > desired:
		slices.SortFunc(active, removalOrder)

		for _, m := range active[:len(active)-desired] {
			if err := r.removeMember(ctx, log, m, "the pool has more replicas than its MachinePool asks for"); err != nil {
				return err
			}
		}

		return nil
	}

	// The pool has as many replicas as it should. One that is outdated is replaced once no other
	// replica is going away or still provisioning.
	if slices.ContainsFunc(members, func(m member) bool { return m.deleting || !m.provisioned }) {
		return nil
	}

	outdated := slices.DeleteFunc(active, func(m member) bool { return m.upToDate })
	if len(outdated) == 0 {
		return nil
	}

	slices.SortFunc(outdated, removalOrder)

	return r.removeMember(ctx, log, outdated[0], "it was created from an outdated configuration")
}

// remediate removes the replicas a MachineHealthCheck asks to be remediated, as a MachineSet
// does: Cluster API leaves that to the owner of a MachinePool Machine. Their replacements are
// created like any missing replica. It marks the members it removes as deleting.
func (r *TinkerbellMachinePoolReconciler) remediate(ctx context.Context, log logr.Logger, members []member) error {
	for i := range members {
		m := &members[i]
		if !m.unhealthy || m.deleting {
			continue
		}

		if err := r.removeMember(ctx, log, *m, "a MachineHealthCheck found it unhealthy"); err != nil {
			return err
		}

		m.deleting = true
	}

	return nil
}

// removalOrder sorts the replicas to remove first to the front: those whose Machine asks to be
// deleted, then unhealthy ones, then those not provisioned yet, then outdated ones, then the
// newest.
func removalOrder(a, b member) int {
	if c := compareFirst(a.deleteRequested, b.deleteRequested); c != 0 {
		return c
	}

	if c := compareFirst(a.unhealthy, b.unhealthy); c != 0 {
		return c
	}

	if c := compareFirst(!a.provisioned, !b.provisioned); c != 0 {
		return c
	}

	if c := compareFirst(!a.upToDate, !b.upToDate); c != 0 {
		return c
	}

	if c := b.tm.CreationTimestamp.Compare(a.tm.CreationTimestamp.Time); c != 0 {
		return c
	}

	return cmp.Compare(a.tm.Name, b.tm.Name)
}

// compareFirst orders the member for which x is true first.
func compareFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

// createMember creates a TinkerbellMachine for a new replica, with the pool's configuration and
// the labels by which Cluster API finds it and creates its Machine.
func (r *TinkerbellMachinePoolReconciler) createMember(
	ctx context.Context,
	log logr.Logger,
	cluster *clusterv1.Cluster,
	machinePool *clusterv1.MachinePool,
	pool *infrastructurev1.TinkerbellMachinePool,
	image string,
) error {
	tm := &infrastructurev1.TinkerbellMachine{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: pool.Name + "-",
			Namespace:    pool.Namespace,
			Labels: map[string]string{
				clusterv1.ClusterNameLabel:     cluster.Name,
				clusterv1.MachinePoolNameLabel: format.MustFormatValue(machinePool.Name),
			},
			// Not a controller reference: the Machine Cluster API creates for the replica becomes
			// its controller. This one lets garbage collection remove a replica whose Machine was
			// never created.
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: infrastructurev1.GroupVersion.String(),
				Kind:       machinePoolKind,
				Name:       pool.Name,
				UID:        pool.UID,
			}},
		},
		Spec: infrastructurev1.TinkerbellMachineSpec{
			TinkerbellMachineConfig: *pool.Spec.TinkerbellMachineConfig.DeepCopy(),
		},
	}

	// A controller started with a watch filter only reconciles what carries its label.
	if value, ok := pool.Labels[clusterv1.WatchLabel]; ok {
		tm.Labels[clusterv1.WatchLabel] = value
	}

	if image != "" {
		tm.Annotations = map[string]string{infrastructurev1.PoolInstallerImageAnnotation: image}
	}

	if err := r.Create(ctx, tm); err != nil {
		return fmt.Errorf("creating TinkerbellMachine for TinkerbellMachinePool %s: %w", pool.Name, err)
	}

	log.Info("Created TinkerbellMachine for a replica", "tinkerbellMachine", tm.Name)

	return nil
}

// removeMember removes a replica by deleting its Machine, so Cluster API drains the node before
// the TinkerbellMachine goes. A replica whose Machine does not exist yet is left for a later
// reconcile: Cluster API is about to create the Machine, and deleting the TinkerbellMachine now
// would race it.
func (r *TinkerbellMachinePoolReconciler) removeMember(ctx context.Context, log logr.Logger, m member, why string) error {
	if m.machine == nil {
		log.Info("Waiting for the Machine of a replica to remove", "tinkerbellMachine", m.tm.Name)

		return nil
	}

	if err := r.Delete(ctx, m.machine); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting Machine %s: %w", m.machine.Name, err)
	}

	log.Info("Deleted the Machine of a replica because "+why, "machine", m.machine.Name, "tinkerbellMachine", m.tm.Name)

	return nil
}

// reconcileDelete removes every replica, through its Machine when it has one, and lets the pool go
// once none is left.
func (r *TinkerbellMachinePoolReconciler) reconcileDelete(ctx context.Context, log logr.Logger, pool *infrastructurev1.TinkerbellMachinePool) error {
	members, err := r.members(ctx, pool, "")
	if err != nil {
		return err
	}

	for _, m := range members {
		if m.deleting {
			continue
		}

		if m.machine != nil {
			if err := r.removeMember(ctx, log, m, "the pool is being deleted"); err != nil {
				return err
			}

			continue
		}

		// The MachinePool is going away, so no Machine will be created for this replica.
		if err := r.Delete(ctx, m.tm); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting TinkerbellMachine %s: %w", m.tm.Name, err)
		}
	}

	if len(members) > 0 {
		log.Info("Waiting for the pool's TinkerbellMachines to be deleted", "count", len(members))

		return nil
	}

	controllerutil.RemoveFinalizer(pool, infrastructurev1.MachinePoolFinalizer)

	return nil
}

// replicaCounts counts the pool's replicas the way its status reports them.
type replicaCounts struct {
	providerIDs []string
	ready       int
	upToDate    int
	deleting    int
}

func countReplicas(members []member) replicaCounts {
	var c replicaCounts

	for _, m := range members {
		if m.tm.Spec.ProviderID != "" {
			c.providerIDs = append(c.providerIDs, m.tm.Spec.ProviderID)
		}

		switch {
		case m.deleting:
			c.deleting++
		default:
			if m.provisioned {
				c.ready++
			}

			if m.upToDate {
				c.upToDate++
			}
		}
	}

	slices.Sort(c.providerIDs)

	return c
}

// setStatus reports the pool's replicas, as Cluster API reads them, and the ReplicasReady
// condition.
func setStatus(pool *infrastructurev1.TinkerbellMachinePool, members []member, desired int) {
	c := countReplicas(members)

	pool.Spec.ProviderIDList = c.providerIDs
	// The counts are bounded by the MachinePool's replicas, an int32.
	pool.Status.Replicas = int32(len(members))       //nolint:gosec // see above
	pool.Status.ReadyReplicas = int32(c.ready)       //nolint:gosec // see above
	pool.Status.UpToDateReplicas = int32(c.upToDate) //nolint:gosec // see above

	message := fmt.Sprintf("%d of %d replicas provisioned, %d up to date", c.ready, desired, c.upToDate)
	if c.deleting > 0 {
		message += fmt.Sprintf(", %d being deleted", c.deleting)
	}

	condition := metav1.Condition{
		Type:    infrastructurev1.ReplicasReadyCondition,
		Status:  metav1.ConditionFalse,
		Reason:  infrastructurev1.ReplicasNotReadyReason,
		Message: message,
	}

	if len(members) == desired && c.ready == desired && c.upToDate == desired && c.deleting == 0 {
		condition.Status = metav1.ConditionTrue
		condition.Reason = infrastructurev1.ReplicasReadyReason
	}

	conditions.Set(pool, condition)
}

// SetupWithManager configures the reconciler with a given manager.
func (r *TinkerbellMachinePoolReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager, options controller.Options, scheme *runtime.Scheme) error {
	log := ctrl.LoggerFrom(ctx)

	clusterToPools, err := util.ClusterToTypedObjectsMapper(r.Client, &infrastructurev1.TinkerbellMachinePoolList{}, scheme)
	if err != nil {
		return fmt.Errorf("creating mapper for Cluster to TinkerbellMachinePools: %w", err)
	}

	if err := ctrl.NewControllerManagedBy(mgr).
		WithOptions(options).
		// The watch filter applies to the pools; the objects that wake them need not carry it.
		For(&infrastructurev1.TinkerbellMachinePool{},
			builder.WithPredicates(predicates.ResourceHasFilterLabel(scheme, log, r.WatchFilterValue))).
		Watches(
			&clusterv1.MachinePool{},
			handler.EnqueueRequestsFromMapFunc(
				util.MachinePoolToInfrastructureMapFunc(ctx, infrastructurev1.GroupVersion.WithKind(machinePoolKind)),
			),
		).
		// A replica's provisioning and deletion move the pool on.
		Watches(
			&infrastructurev1.TinkerbellMachine{},
			handler.EnqueueRequestForOwner(scheme, mgr.GetRESTMapper(), &infrastructurev1.TinkerbellMachinePool{}),
		).
		// So do the Machines of replicas: their creation, deletion, delete annotation and health.
		Watches(
			&clusterv1.Machine{},
			handler.EnqueueRequestsFromMapFunc(r.machineToPool),
		).
		// A re-rendered bootstrap data Secret may name a new installer image.
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.secretToPools),
			// Bootstrap providers label the bootstrap data they write with its cluster.
			builder.WithPredicates(predicate.NewPredicateFuncs(func(o client.Object) bool {
				_, ok := o.GetLabels()[clusterv1.ClusterNameLabel]

				return ok
			})),
		).
		Watches(
			&clusterv1.Cluster{},
			handler.EnqueueRequestsFromMapFunc(clusterToPools),
			builder.WithPredicates(predicates.ClusterPausedTransitions(scheme, log)),
		).
		Complete(r); err != nil {
		return fmt.Errorf("creating TinkerbellMachinePool controller: %w", err)
	}

	return nil
}

// machineToPool maps a MachinePool Machine to the TinkerbellMachinePool behind its pool.
func (r *TinkerbellMachinePoolReconciler) machineToPool(ctx context.Context, o client.Object) []reconcile.Request {
	if _, ok := o.GetLabels()[clusterv1.MachinePoolNameLabel]; !ok {
		return nil
	}

	machinePool, err := util.GetMachinePoolByLabels(ctx, r.Client, o.GetNamespace(), o.GetLabels())
	if err != nil || machinePool == nil {
		return nil
	}

	return poolRequest(machinePool)
}

// secretToPools maps a bootstrap data Secret to the TinkerbellMachinePools whose MachinePool reads
// it.
func (r *TinkerbellMachinePoolReconciler) secretToPools(ctx context.Context, o client.Object) []reconcile.Request {
	var machinePools clusterv1.MachinePoolList
	if err := r.List(ctx, &machinePools, client.InNamespace(o.GetNamespace())); err != nil {
		return nil
	}

	var requests []reconcile.Request

	for i := range machinePools.Items {
		machinePool := &machinePools.Items[i]
		if ptr.Deref(machinePool.Spec.Template.Spec.Bootstrap.DataSecretName, "") == o.GetName() {
			requests = append(requests, poolRequest(machinePool)...)
		}
	}

	return requests
}

// poolRequest returns the request for machinePool's TinkerbellMachinePool, if it has one.
func poolRequest(machinePool *clusterv1.MachinePool) []reconcile.Request {
	ref := machinePool.Spec.Template.Spec.InfrastructureRef
	if ref.Kind != machinePoolKind || ref.APIGroup != infrastructurev1.GroupVersion.Group {
		return nil
	}

	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: machinePool.Namespace, Name: ref.Name}}}
}
