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

// Package machinetemplate reports on each TinkerbellMachineTemplate what a machine created from it
// offers, so that the cluster autoscaler can scale a node group up from zero.
package machinetemplate

import (
	"context"
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/annotations"
	"sigs.k8s.io/cluster-api/util/predicates"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
)

// operatingSystem is the operating system of every Node CAPT provisions.
const operatingSystem = "linux"

// Reconciler keeps the status of TinkerbellMachineTemplates.
//
// Nothing wakes it when Hardware changes: a template is looked at when it changes and on every
// resync of the manager's cache (--sync-period).
type Reconciler struct {
	client.Client

	// TinkerbellClient reads the Hardware. It is the management cluster's client unless Tinkerbell
	// runs in another cluster.
	TinkerbellClient client.Client

	WatchFilterValue string
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinetemplates,verbs=get;list;watch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinetemplates/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=tinkerbell.org,resources=hardware,verbs=get;list;watch
// +kubebuilder:rbac:groups=cluster.x-k8s.io,resources=clusters,verbs=get;list;watch

// Reconcile writes what the Hardware a TinkerbellMachineTemplate can select offers to its status.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	template := &infrastructurev1.TinkerbellMachineTemplate{}
	if err := r.Get(ctx, req.NamespacedName, template); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}

		return ctrl.Result{}, fmt.Errorf("getting TinkerbellMachineTemplate: %w", err)
	}

	if !template.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	paused, err := r.paused(ctx, template)
	if err != nil {
		return ctrl.Result{}, err
	}

	if paused {
		ctrl.LoggerFrom(ctx).V(4).Info("TinkerbellMachineTemplate is paused, skipping reconciliation")

		return ctrl.Result{}, nil
	}

	hardware, err := r.selectableHardware(ctx, &template.Spec.Template.Spec)
	if err != nil {
		return ctrl.Result{}, err
	}

	status := statusOf(hardware)
	if apiequality.Semantic.DeepEqual(template.Status, status) {
		return ctrl.Result{}, nil
	}

	before := template.DeepCopy()
	template.Status = status

	if err := r.Status().Patch(ctx, template, client.MergeFrom(before)); err != nil {
		return ctrl.Result{}, fmt.Errorf("patching the status of the TinkerbellMachineTemplate: %w", err)
	}

	return ctrl.Result{}, nil
}

// paused reports whether the template or the Cluster it belongs to is paused. A template that
// names no Cluster, or one that is gone, is only paused by its own annotation.
func (r *Reconciler) paused(ctx context.Context, template *infrastructurev1.TinkerbellMachineTemplate) (bool, error) {
	if annotations.HasPaused(template) {
		return true, nil
	}

	// Cluster API makes the Cluster the owner of a template a MachineDeployment or a control
	// plane uses, and labels the templates it creates for a managed topology.
	cluster, err := util.GetOwnerCluster(ctx, r.Client, template.ObjectMeta)
	if err == nil && cluster == nil && template.Labels[clusterv1.ClusterNameLabel] != "" {
		cluster, err = util.GetClusterByName(ctx, r.Client, template.Namespace, template.Labels[clusterv1.ClusterNameLabel])
	}

	if apierrors.IsNotFound(err) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("getting the Cluster of the TinkerbellMachineTemplate: %w", err)
	}

	return cluster != nil && annotations.IsPaused(cluster, template), nil
}

// selectableHardware returns every Hardware a machine with this configuration can select, whether
// a machine holds it at the moment or not: what the machines of a node group offer does not
// depend on which of them exist.
func (r *Reconciler) selectableHardware(ctx context.Context, config *infrastructurev1.TinkerbellMachineConfig) ([]tinkv2.Hardware, error) {
	selectors, err := machine.HardwareSelectors(config)
	if err != nil {
		return nil, fmt.Errorf("building the Hardware selectors: %w", err)
	}

	var hardware []tinkv2.Hardware

	seen := map[types.NamespacedName]bool{}

	for _, selector := range selectors {
		matched := &tinkv2.HardwareList{}
		if err := r.TinkerbellClient.List(ctx, matched, &client.ListOptions{LabelSelector: selector}); err != nil {
			return nil, fmt.Errorf("listing Hardware: %w", err)
		}

		// A Hardware can match several terms of the hardwareAffinity.
		for i := range matched.Items {
			key := client.ObjectKeyFromObject(&matched.Items[i])
			if !seen[key] {
				seen[key] = true

				hardware = append(hardware, matched.Items[i])
			}
		}
	}

	return hardware, nil
}

// statusOf describes the smallest machine among hardware. The autoscaler must not be promised
// more than the Hardware a new machine may land on has, so each resource is the minimum over the
// Hardware whose inventory has it; Hardware without an inventory says nothing either way. GPUs
// and other extended resources are left out: their names depend on the device plugin that
// advertises them.
func statusOf(hardware []tinkv2.Hardware) infrastructurev1.TinkerbellMachineTemplateStatus {
	if len(hardware) == 0 {
		return infrastructurev1.TinkerbellMachineTemplateStatus{}
	}

	status := infrastructurev1.TinkerbellMachineTemplateStatus{
		NodeInfo: infrastructurev1.NodeInfo{Architecture: commonArchitecture(hardware), OperatingSystem: operatingSystem},
	}

	capacity := corev1.ResourceList{}

	if cpus := smallest(hardware, cpusOf); cpus > 0 {
		capacity[corev1.ResourceCPU] = *resource.NewQuantity(cpus, resource.DecimalSI)
	}

	if memory := smallest(hardware, memoryOf); memory > 0 {
		capacity[corev1.ResourceMemory] = *resource.NewQuantity(memory, resource.BinarySI)
	}

	if len(capacity) > 0 {
		status.Capacity = capacity
	}

	return status
}

// smallest is the smallest value among the Hardware that has one, or 0 when none has.
func smallest(hardware []tinkv2.Hardware, value func(*tinkv2.Hardware) int64) int64 {
	var least int64

	for i := range hardware {
		if n := value(&hardware[i]); n > 0 && (least == 0 || n < least) {
			least = n
		}
	}

	return least
}

// commonArchitecture is the architecture all of hardware has, or "": with Hardware of several
// architectures there is no telling which a new machine gets.
func commonArchitecture(hardware []tinkv2.Hardware) infrastructurev1.Architecture {
	common := architectureOf(&hardware[0])

	for i := range hardware {
		if architectureOf(&hardware[i]) != common {
			return ""
		}
	}

	return common
}

// inventories returns the inventories Tinkerbell has of hw, the one taken from within the running
// machine first: it has what the operating system sees, which is what a kubelet reports.
func inventories(hw *tinkv2.Hardware) []*tinkv2.Attributes {
	if hw.Status.Attributes == nil {
		return nil
	}

	return []*tinkv2.Attributes{hw.Status.Attributes.InBand, hw.Status.Attributes.OutOfBand}
}

// cpusOf is the number of logical CPUs of hw, or 0 when it is not known.
func cpusOf(hw *tinkv2.Hardware) int64 {
	for _, inventory := range inventories(hw) {
		if inventory == nil || inventory.CPU == nil {
			continue
		}

		if inventory.CPU.TotalThreads > 0 {
			return int64(inventory.CPU.TotalThreads)
		}

		if inventory.CPU.TotalCores > 0 {
			return int64(inventory.CPU.TotalCores)
		}
	}

	return 0
}

// memoryOf is the memory of hw the operating system can use, in bytes, or 0 when it is not known.
func memoryOf(hw *tinkv2.Hardware) int64 {
	for _, inventory := range inventories(hw) {
		if inventory == nil || inventory.Memory == nil {
			continue
		}

		if inventory.Memory.UsableBytes > 0 {
			return inventory.Memory.UsableBytes
		}

		if inventory.Memory.TotalBytes > 0 {
			return inventory.Memory.TotalBytes
		}
	}

	return 0
}

// architectureOf is the architecture of hw as Kubernetes names it. Tinkerbell takes a Hardware
// that names none for x86_64.
func architectureOf(hw *tinkv2.Hardware) infrastructurev1.Architecture {
	if hw.Spec.Platform != nil {
		switch hw.Spec.Platform.Arch {
		case "aarch64", "arm64":
			return infrastructurev1.ArchitectureArm64
		}
	}

	return infrastructurev1.ArchitectureAmd64
}

// SetupWithManager registers the controller with mgr.
func (r *Reconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager, options controller.Options, scheme *runtime.Scheme) error {
	log := ctrl.LoggerFrom(ctx)

	if err := ctrl.NewControllerManagedBy(mgr).
		WithOptions(options).
		For(&infrastructurev1.TinkerbellMachineTemplate{},
			builder.WithPredicates(predicates.ResourceHasFilterLabel(scheme, log, r.WatchFilterValue))).
		Complete(r); err != nil {
		return fmt.Errorf("building the TinkerbellMachineTemplate controller: %w", err)
	}

	return nil
}
