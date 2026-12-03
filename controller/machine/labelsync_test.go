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

package machine //nolint:testpackage

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const syncNode = "node-1"

func nodeClient(g Gomega, node *corev1.Node, writes *atomic.Int32) client.Client {
	s := runtime.NewScheme()
	g.Expect(corev1.AddToScheme(s)).To(Succeed())

	return fake.NewClientBuilder().WithScheme(s).WithObjects(node).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			writes.Add(1)

			return c.Patch(ctx, obj, patch, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			writes.Add(1)

			return c.Update(ctx, obj, opts...)
		},
	}).Build()
}

func getNode(g Gomega, c client.Client) *corev1.Node {
	node := &corev1.Node{}
	g.Expect(c.Get(context.Background(), client.ObjectKey{Name: syncNode}, node)).To(Succeed())

	return node
}

func TestSyncNodeLabelsAddsMatchingLabels(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var writes atomic.Int32
	c := nodeClient(g, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: syncNode}}, &writes)

	hwLabels := map[string]string{
		"example.com/rack":             "r1",
		"topology.kubernetes.io/zone":  "z1",
		"other.io/x":                   "y",
		HardwareOwnerNameLabel:         "m",
		"kubernetes.io/arch":           "amd64",
		"node-role.kubernetes.io/edge": "",
	}

	// "k" would match kubernetes.io keys; reserved keys are never synced, whatever the prefix.
	g.Expect(syncNodeLabels(context.Background(), c, syncNode, hwLabels,
		[]string{"example.com/", "topology.kubernetes.io/", "k", "v1alpha1.tinkerbell.org/", "node-role."})).To(Succeed())

	node := getNode(g, c)
	g.Expect(node.Labels).To(Equal(map[string]string{
		"example.com/rack":            "r1",
		"topology.kubernetes.io/zone": "z1",
	}))
	g.Expect(node.Annotations).To(HaveKeyWithValue(SyncedLabelsAnnotation, "example.com/rack,topology.kubernetes.io/zone"))
}

func TestSyncNodeLabelsRemovesOnlyLabelsItWrote(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var writes atomic.Int32
	c := nodeClient(g, &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:        syncNode,
		Labels:      map[string]string{"example.com/rack": "r1", "example.com/owner": "ops"},
		Annotations: map[string]string{SyncedLabelsAnnotation: "example.com/rack"},
	}}, &writes)

	g.Expect(syncNodeLabels(context.Background(), c, syncNode, map[string]string{}, []string{"example.com/"})).To(Succeed())

	node := getNode(g, c)
	g.Expect(node.Labels).To(Equal(map[string]string{"example.com/owner": "ops"}), "a label someone else set survives")
	g.Expect(node.Annotations).NotTo(HaveKey(SyncedLabelsAnnotation))
}

func TestSyncNodeLabelsNoopPatch(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var writes atomic.Int32
	c := nodeClient(g, &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:        syncNode,
		Labels:      map[string]string{"example.com/rack": "r1"},
		Annotations: map[string]string{SyncedLabelsAnnotation: "example.com/rack"},
	}}, &writes)

	g.Expect(syncNodeLabels(context.Background(), c, syncNode, map[string]string{"example.com/rack": "r1"}, []string{"example.com/"})).To(Succeed())
	g.Expect(writes.Load()).To(BeZero(), "nothing differs, so nothing is written")
}

func TestReconcileNodeLabelsThroughTheClusterCache(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var writes atomic.Int32
	workload := nodeClient(g, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: syncNode}}, &writes)
	clusterKey := client.ObjectKey{Namespace: "ns", Name: "c"}

	scope := &machineReconcileScope{
		ctx:               context.Background(),
		tinkerbellMachine: &infrastructurev1.TinkerbellMachine{ObjectMeta: metav1.ObjectMeta{Name: "tm", Namespace: "ns"}},
		machine: &clusterv1.Machine{
			ObjectMeta: metav1.ObjectMeta{Name: "m", Namespace: "ns"},
			Spec:       clusterv1.MachineSpec{ClusterName: "c"},
			Status:     clusterv1.MachineStatus{NodeRef: clusterv1.MachineNodeReference{Name: syncNode}},
		},
		tinkerbellCluster: &infrastructurev1.TinkerbellCluster{Spec: infrastructurev1.TinkerbellClusterSpec{
			NodeLabelSync: &infrastructurev1.NodeLabelSync{Prefixes: []string{"example.com/"}},
		}},
		clusterCache: clustercache.NewFakeClusterCache(workload, clusterKey),
	}

	hw := &tinkv2.Hardware{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"example.com/rack": "r1"}}}

	scope.reconcileNodeLabels(hw)
	g.Expect(getNode(g, workload).Labels).To(HaveKeyWithValue("example.com/rack", "r1"))

	t.Run("does_nothing_without_a_node", func(t *testing.T) {
		t.Parallel()

		noNode := *scope
		noNode.machine = scope.machine.DeepCopy()
		noNode.machine.Status.NodeRef = clusterv1.MachineNodeReference{}
		noNode.reconcileNodeLabels(hw) // must not panic or fail
	})
}

func TestSyncNodeLabelsLeavesLabelsItDidNotSetAlone(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// The zone was set on the Node by someone else, such as the node's own configuration.
	var writes atomic.Int32
	c := nodeClient(g, &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   syncNode,
		Labels: map[string]string{"topology.kubernetes.io/zone": "z1"},
	}}, &writes)

	prefixes := []string{"topology.kubernetes.io/"}

	g.Expect(syncNodeLabels(context.Background(), c, syncNode, map[string]string{"topology.kubernetes.io/zone": "z2"}, prefixes)).To(Succeed())
	g.Expect(getNode(g, c).Labels).To(HaveKeyWithValue("topology.kubernetes.io/zone", "z1"), "a label CAPT did not set is not overwritten")
	g.Expect(getNode(g, c).Annotations).NotTo(HaveKey(SyncedLabelsAnnotation))

	g.Expect(syncNodeLabels(context.Background(), c, syncNode, map[string]string{}, prefixes)).To(Succeed())
	g.Expect(getNode(g, c).Labels).To(HaveKeyWithValue("topology.kubernetes.io/zone", "z1"), "nor removed")
}

func TestReconcileNodeLabelsRequeuesWhenTheClusterIsUnreachable(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := &machineReconcileScope{
		ctx:               context.Background(),
		tinkerbellMachine: &infrastructurev1.TinkerbellMachine{ObjectMeta: metav1.ObjectMeta{Name: "tm", Namespace: "ns"}},
		machine: &clusterv1.Machine{
			ObjectMeta: metav1.ObjectMeta{Name: "m", Namespace: "ns"},
			Spec:       clusterv1.MachineSpec{ClusterName: "c"},
			Status:     clusterv1.MachineStatus{NodeRef: clusterv1.MachineNodeReference{Name: syncNode}},
		},
		tinkerbellCluster: &infrastructurev1.TinkerbellCluster{Spec: infrastructurev1.TinkerbellClusterSpec{
			NodeLabelSync: &infrastructurev1.NodeLabelSync{Prefixes: []string{"example.com/"}},
		}},
		clusterCache: clustercache.NewFakeEmptyClusterCache(),
	}

	scope.reconcileNodeLabels(&tinkv2.Hardware{})
	g.Expect(scope.requeueAfter).To(Equal(time.Minute))
}
