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

package cluster_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

func TestClusterReportsFailureDomains(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	domains := []clusterv1.FailureDomain{
		{Name: "rack-a", ControlPlane: ptr.To(true), Attributes: map[string]string{"pdu": "1"}},
		{Name: "rack-b", ControlPlane: ptr.To(false)},
	}

	tinkCluster := unreadyTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.ControlPlaneEndpoint = &clusterv1.APIEndpoint{Host: "192.168.1.10", Port: 6443}
	tinkCluster.Spec.FailureDomains = domains

	cl := kubernetesClientWithObjects(t, []runtime.Object{
		validHardware(hardwareName, uuid.New().String(), hardwareIP),
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
	})

	_, err := reconcileClusterWithClient(cl, clusterName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	updated := &infrastructurev1.TinkerbellCluster{}
	g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: clusterName, Namespace: clusterNamespace}, updated)).To(Succeed())
	g.Expect(updated.Status.FailureDomains).To(Equal(domains))
}
