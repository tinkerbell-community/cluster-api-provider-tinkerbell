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

package machinetemplate_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	captctrl "github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machinetemplate"
)

const (
	namespace    = "default"
	templateName = "workers"
	gib          = int64(1) << 30
)

func testScheme(g Gomega) *runtime.Scheme {
	scheme := runtime.NewScheme()
	g.Expect(clusterv1.AddToScheme(scheme)).To(Succeed())
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed())
	g.Expect(captctrl.AddToSchemeTinkerbell(scheme)).To(Succeed())

	return scheme
}

// hardware is a Hardware with the given labels and no inventory.
func hardware(name string, labels map[string]string) *tinkv2.Hardware {
	return &tinkv2.Hardware{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "tinkerbell", Labels: labels}}
}

// inBand gives hw an inventory taken from within the running machine.
func inBand(hw *tinkv2.Hardware, threads int32, usableBytes int64) *tinkv2.Hardware {
	if hw.Status.Attributes == nil {
		hw.Status.Attributes = &tinkv2.HardwareAttributes{}
	}

	hw.Status.Attributes.InBand = &tinkv2.Attributes{
		CPU:    &tinkv2.CPU{TotalCores: threads / 2, TotalThreads: threads},
		Memory: &tinkv2.Memory{TotalBytes: usableBytes + gib, UsableBytes: usableBytes},
	}

	return hw
}

// outOfBand gives hw an inventory taken through its BMC, which knows cores and installed memory.
func outOfBand(hw *tinkv2.Hardware, cores int32, totalBytes int64) *tinkv2.Hardware {
	if hw.Status.Attributes == nil {
		hw.Status.Attributes = &tinkv2.HardwareAttributes{}
	}

	hw.Status.Attributes.OutOfBand = &tinkv2.Attributes{
		CPU:    &tinkv2.CPU{TotalCores: cores},
		Memory: &tinkv2.Memory{TotalBytes: totalBytes},
	}

	return hw
}

func arch(hw *tinkv2.Hardware, value string) *tinkv2.Hardware {
	hw.Spec.Platform = &tinkv2.Platform{Arch: value}

	return hw
}

func template(config infrastructurev1.TinkerbellMachineConfig) *infrastructurev1.TinkerbellMachineTemplate {
	return &infrastructurev1.TinkerbellMachineTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: templateName, Namespace: namespace},
		Spec: infrastructurev1.TinkerbellMachineTemplateSpec{
			Template: infrastructurev1.TinkerbellMachineTemplateResource{Spec: config},
		},
	}
}

func affinity(terms ...map[string]string) infrastructurev1.TinkerbellMachineConfig {
	required := make([]infrastructurev1.HardwareAffinityTerm, 0, len(terms))
	for _, labels := range terms {
		required = append(required, infrastructurev1.HardwareAffinityTerm{LabelSelector: metav1.LabelSelector{MatchLabels: labels}})
	}

	return infrastructurev1.TinkerbellMachineConfig{HardwareAffinity: &infrastructurev1.HardwareAffinity{Required: required}}
}

func capacity(cpus, memoryBytes int64) corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourceCPU:    *resource.NewQuantity(cpus, resource.DecimalSI),
		corev1.ResourceMemory: *resource.NewQuantity(memoryBytes, resource.BinarySI),
	}
}

// managementClient is a management cluster that holds the objects.
func managementClient(g Gomega, objects ...client.Object) client.Client {
	return fake.NewClientBuilder().
		WithScheme(testScheme(g)).
		WithObjects(objects...).
		WithStatusSubresource(&infrastructurev1.TinkerbellMachineTemplate{}).
		Build()
}

// reconcile runs the controller once over the template, with the Hardware in a client of its own,
// as it is when Tinkerbell runs in another cluster.
func reconcile(ctx context.Context, g Gomega, management client.Client, hardware ...client.Object) *infrastructurev1.TinkerbellMachineTemplate {
	tinkerbell := fake.NewClientBuilder().WithScheme(testScheme(g)).WithObjects(hardware...).Build()

	reconciler := &machinetemplate.Reconciler{Client: management, TinkerbellClient: tinkerbell}
	key := client.ObjectKey{Namespace: namespace, Name: templateName}

	_, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: key})
	g.Expect(err).NotTo(HaveOccurred())

	got := &infrastructurev1.TinkerbellMachineTemplate{}
	g.Expect(management.Get(ctx, key, got)).To(Succeed())

	return got
}

func Test_Template_status_describes_the_smallest_machine_it_can_select(t *testing.T) {
	t.Parallel()

	worker := map[string]string{"role": "worker"}
	gpu := map[string]string{"role": "gpu"}
	borrowed := map[string]string{machine.InterruptibleLabel: "true"}
	held := map[string]string{machine.HardwareOwnerNameLabel: "some-machine", machine.HardwareOwnerNamespaceLabel: namespace}

	linux := func(architecture infrastructurev1.Architecture) infrastructurev1.NodeInfo {
		return infrastructurev1.NodeInfo{Architecture: architecture, OperatingSystem: "linux"}
	}

	for name, tc := range map[string]struct {
		config   infrastructurev1.TinkerbellMachineConfig
		hardware []client.Object
		capacity corev1.ResourceList
		nodeInfo infrastructurev1.NodeInfo
	}{
		"each resource is the smallest among the Hardware": {
			hardware: []client.Object{
				inBand(hardware("a", nil), 16, 64*gib),
				inBand(hardware("b", nil), 8, 128*gib),
			},
			capacity: capacity(8, 64*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"what the running machine saw wins over what its BMC says": {
			hardware: []client.Object{outOfBand(inBand(hardware("a", nil), 16, 62*gib), 8, 64*gib)},
			capacity: capacity(16, 62*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"the BMC's inventory serves until the machine has booted once": {
			hardware: []client.Object{outOfBand(hardware("a", nil), 8, 64*gib)},
			capacity: capacity(8, 64*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"Hardware without an inventory says nothing about capacity": {
			hardware: []client.Object{inBand(hardware("a", nil), 16, 64*gib), hardware("b", nil)},
			capacity: capacity(16, 64*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"without any inventory there is no capacity, only node info": {
			hardware: []client.Object{hardware("a", nil)},
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"only Hardware the hardwareAffinity selects counts": {
			config: affinity(worker),
			hardware: []client.Object{
				inBand(hardware("a", worker), 8, 32*gib),
				inBand(hardware("b", gpu), 4, 16*gib),
			},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"the terms of a hardwareAffinity are alternatives": {
			config: affinity(worker, gpu),
			hardware: []client.Object{
				inBand(hardware("a", worker), 8, 32*gib),
				inBand(hardware("b", gpu), 4, 16*gib),
				inBand(hardware("c", map[string]string{"role": "storage"}), 2, 8*gib),
			},
			capacity: capacity(4, 16*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"an interruptible template only counts interruptible Hardware": {
			config: infrastructurev1.TinkerbellMachineConfig{Interruptible: true},
			hardware: []client.Object{
				inBand(hardware("a", nil), 4, 16*gib),
				inBand(hardware("b", borrowed), 8, 32*gib),
			},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"other templates never count interruptible Hardware": {
			hardware: []client.Object{
				inBand(hardware("a", nil), 8, 32*gib),
				inBand(hardware("b", borrowed), 4, 16*gib),
			},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"Hardware a machine holds still describes the machines of the template": {
			hardware: []client.Object{inBand(hardware("a", held), 8, 32*gib)},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"arm64 Hardware makes arm64 Nodes": {
			hardware: []client.Object{arch(inBand(hardware("a", nil), 8, 32*gib), "aarch64"), arch(hardware("b", nil), "arm64")},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(infrastructurev1.ArchitectureArm64),
		},
		"x86_64 is amd64, named or not": {
			hardware: []client.Object{arch(hardware("a", nil), "x86_64"), hardware("b", nil)},
			nodeInfo: linux(infrastructurev1.ArchitectureAmd64),
		},
		"Hardware of several architectures leaves the architecture open": {
			hardware: []client.Object{arch(inBand(hardware("a", nil), 8, 32*gib), "aarch64"), inBand(hardware("b", nil), 16, 64*gib)},
			capacity: capacity(8, 32*gib),
			nodeInfo: linux(""),
		},
		"nothing is reported when the template can select no Hardware": {
			config:   affinity(worker),
			hardware: []client.Object{inBand(hardware("a", gpu), 8, 32*gib)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := NewWithT(t)

			got := reconcile(t.Context(), g, managementClient(g, template(tc.config)), tc.hardware...)

			g.Expect(got.Status.Capacity).To(BeComparableTo(tc.capacity))
			g.Expect(got.Status.NodeInfo).To(Equal(tc.nodeInfo))
		})
	}
}

// A template whose Hardware went away must not keep promising what that Hardware had.
func Test_Template_status_is_cleared_when_its_Hardware_is_gone(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)

	stale := template(infrastructurev1.TinkerbellMachineConfig{})
	stale.Status.Capacity = capacity(8, 32*gib)
	stale.Status.NodeInfo = infrastructurev1.NodeInfo{Architecture: infrastructurev1.ArchitectureAmd64, OperatingSystem: "linux"}

	got := reconcile(t.Context(), g, managementClient(g, stale))

	g.Expect(got.Status.Capacity).To(BeEmpty())
	g.Expect(got.Status.NodeInfo).To(BeZero())
}

func Test_Paused_templates_are_left_alone(t *testing.T) {
	t.Parallel()

	cluster := func(paused bool) *clusterv1.Cluster {
		return &clusterv1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: namespace},
			Spec:       clusterv1.ClusterSpec{Paused: ptr.To(paused)},
		}
	}

	owned := func() *infrastructurev1.TinkerbellMachineTemplate {
		tmpl := template(infrastructurev1.TinkerbellMachineConfig{})
		tmpl.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: clusterv1.GroupVersion.String(), Kind: "Cluster", Name: "cluster", UID: "cluster-uid",
		}}

		return tmpl
	}

	labelled := func() *infrastructurev1.TinkerbellMachineTemplate {
		tmpl := template(infrastructurev1.TinkerbellMachineConfig{})
		tmpl.Labels = map[string]string{clusterv1.ClusterNameLabel: "cluster"}

		return tmpl
	}

	annotated := func() *infrastructurev1.TinkerbellMachineTemplate {
		tmpl := template(infrastructurev1.TinkerbellMachineConfig{})
		tmpl.Annotations = map[string]string{clusterv1.PausedAnnotation: ""}

		return tmpl
	}

	for name, tc := range map[string]struct {
		objects  []client.Object
		reported bool
	}{
		"a template with the paused annotation":             {objects: []client.Object{annotated()}},
		"a template owned by a paused Cluster":              {objects: []client.Object{owned(), cluster(true)}},
		"a template labelled with a paused Cluster":         {objects: []client.Object{labelled(), cluster(true)}},
		"a template owned by a running Cluster is reported": {objects: []client.Object{owned(), cluster(false)}, reported: true},
		"a template whose Cluster is gone is reported":      {objects: []client.Object{owned()}, reported: true},
		"a template of no Cluster is reported":              {objects: []client.Object{template(infrastructurev1.TinkerbellMachineConfig{})}, reported: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := NewWithT(t)

			got := reconcile(t.Context(), g, managementClient(g, tc.objects...), inBand(hardware("a", nil), 8, 32*gib))

			if tc.reported {
				g.Expect(got.Status.Capacity).To(BeComparableTo(capacity(8, 32*gib)))
			} else {
				g.Expect(got.Status.Capacity).To(BeEmpty())
			}
		})
	}
}

// Test_Template_status_is_accepted_by_the_API_server writes the status through the status
// subresource of the real CRD, whose schema the fake client does not apply. It needs envtest's
// binaries (KUBEBUILDER_ASSETS), and is skipped without them.
func Test_Template_status_is_accepted_by_the_API_server(t *testing.T) {
	t.Parallel()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to write the template status to an API server")
	}

	g := NewWithT(t)
	ctx := t.Context()

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}

	cfg, err := env.Start()
	g.Expect(err).NotTo(HaveOccurred())

	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stopping envtest: %v", err)
		}
	})

	management, err := client.New(cfg, client.Options{Scheme: testScheme(g)})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(management.Create(ctx, template(infrastructurev1.TinkerbellMachineConfig{}))).To(Succeed())

	got := reconcile(ctx, g, management, arch(inBand(hardware("a", nil), 8, 32*gib), "aarch64"))
	g.Expect(got.Status.Capacity).To(BeComparableTo(capacity(8, 32*gib)))
	g.Expect(got.Status.NodeInfo).To(Equal(infrastructurev1.NodeInfo{Architecture: infrastructurev1.ArchitectureArm64, OperatingSystem: "linux"}))

	// Hardware of two architectures leaves a node info with one property, and none an empty status.
	got = reconcile(ctx, g, management, arch(hardware("a", nil), "aarch64"), hardware("b", nil))
	g.Expect(got.Status.Capacity).To(BeEmpty())
	g.Expect(got.Status.NodeInfo).To(Equal(infrastructurev1.NodeInfo{OperatingSystem: "linux"}))

	got = reconcile(ctx, g, management)
	g.Expect(got.Status).To(BeZero())
}
