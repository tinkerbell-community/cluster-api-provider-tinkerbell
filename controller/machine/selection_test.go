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
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const selectionNamespace = "selection"

func selectionHardware(name string, labels, annotations map[string]string) *tinkv2.Hardware {
	return &tinkv2.Hardware{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   selectionNamespace,
			Labels:      labels,
			Annotations: annotations,
		},
	}
}

func selectionScope(cl client.Client, machineName string) *machineReconcileScope {
	return &machineReconcileScope{
		ctx:              context.Background(),
		tinkerbellClient: cl,
		tinkerbellMachine: &infrastructurev1.TinkerbellMachine{
			ObjectMeta: metav1.ObjectMeta{Name: machineName, Namespace: selectionNamespace},
		},
	}
}

func TestHardwareForMachineSkipsQuarantinedHardware(t *testing.T) {
	t.Parallel()

	t.Run("picks_the_one_without_a_quarantine_annotation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		// Sorted by name, the quarantined ones would be chosen first.
		cl := newHardwareTestClient(g,
			selectionHardware("a-disabled", nil, map[string]string{HardwareDisabledAnnotation: "in maintenance"}),
			selectionHardware("b-deprovision-failed", nil, map[string]string{HardwareDeprovisionFailedAnnotation: "wipe failed"}),
			selectionHardware("c-usable", nil, nil),
		)

		hw, err := selectionScope(cl, "m").hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("c-usable"))
	})

	t.Run("finds_nothing_when_all_are_quarantined", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		cl := newHardwareTestClient(g,
			selectionHardware("a-disabled", nil, map[string]string{HardwareDisabledAnnotation: ""}),
			selectionHardware("b-deprovision-failed", nil, map[string]string{HardwareDeprovisionFailedAnnotation: "wipe failed"}),
		)

		_, err := selectionScope(cl, "m").hardwareForMachine()
		g.Expect(err).To(MatchError(ErrNoHardwareAvailable))
	})

	t.Run("keeps_hardware_the_machine_already_claimed", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		cl := newHardwareTestClient(g,
			selectionHardware("claimed", map[string]string{
				HardwareOwnerNameLabel:      "m",
				HardwareOwnerNamespaceLabel: selectionNamespace,
			}, map[string]string{HardwareDisabledAnnotation: "maintenance started after the claim"}),
		)

		hw, err := selectionScope(cl, "m").hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("claimed"))
	})
}
