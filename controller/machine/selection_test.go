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
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const (
	selectionNamespace = "selection"
	selectionMachine   = "m"
)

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

func selectionScope(cl client.Client) *machineReconcileScope {
	return &machineReconcileScope{
		ctx:              context.Background(),
		tinkerbellClient: cl,
		tinkerbellMachine: &infrastructurev1.TinkerbellMachine{
			ObjectMeta: metav1.ObjectMeta{Name: selectionMachine, Namespace: selectionNamespace},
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

		hw, err := selectionScope(cl).hardwareForMachine()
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

		_, err := selectionScope(cl).hardwareForMachine()
		g.Expect(err).To(MatchError(ErrNoHardwareAvailable))
	})

	t.Run("keeps_hardware_the_machine_already_claimed", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		cl := newHardwareTestClient(g,
			selectionHardware("claimed", map[string]string{
				HardwareOwnerNameLabel:      selectionMachine,
				HardwareOwnerNamespaceLabel: selectionNamespace,
			}, map[string]string{HardwareDisabledAnnotation: "maintenance started after the claim"}),
		)

		hw, err := selectionScope(cl).hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("claimed"))
	})
}

func failureDomainHardware(name, domain string) *tinkv2.Hardware {
	return selectionHardware(name, map[string]string{FailureDomainLabel: domain, "role": "worker"}, nil)
}

func scopeInFailureDomain(cl client.Client, domain string) *machineReconcileScope {
	scope := selectionScope(cl)
	scope.machine = &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: domain}}
	scope.tinkerbellMachine.Spec.HardwareAffinity = &infrastructurev1.HardwareAffinity{
		Required: []infrastructurev1.HardwareAffinityTerm{{
			LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "worker"}},
		}},
	}

	return scope
}

func TestHardwareForMachineHonoursFailureDomain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// rack-a sorts first, so it would be chosen without the failure domain.
	cl := newHardwareTestClient(g, failureDomainHardware("a-1", "rack-a"), failureDomainHardware("b-1", "rack-b"))

	hw, err := scopeInFailureDomain(cl, "rack-b").hardwareForMachine()
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(hw.Name).To(Equal("b-1"))
}

func TestNoHardwareInFailureDomain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cl := newHardwareTestClient(g, failureDomainHardware("a-1", "rack-a"))
	scope := scopeInFailureDomain(cl, "rack-b")

	_, err := scope.hardwareForMachine()
	g.Expect(err).To(MatchError(ErrNoHardwareAvailable), "strict: no fallback to another failure domain")

	scope.reportHardwareSelection(err)

	selected := conditions.Get(scope.tinkerbellMachine, infrastructurev1.HardwareSelectedCondition)
	g.Expect(selected).NotTo(BeNil())
	g.Expect(selected.Reason).To(Equal(infrastructurev1.NoHardwareAvailableReason))
	g.Expect(selected.Message).To(ContainSubstring("rack-b"))
}

func interruptibleHardware(name, value string) *tinkv2.Hardware {
	return selectionHardware(name, map[string]string{InterruptibleLabel: value}, nil)
}

func TestHardwareForMachineKeepsInterruptibleHardwareApart(t *testing.T) {
	t.Parallel()

	t.Run("a_machine_that_did_not_ask_never_takes_interruptible_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		// Sorted by name, the interruptible one would be chosen first.
		cl := newHardwareTestClient(g, interruptibleHardware("a-borrowed", "true"), selectionHardware("b-owned", nil, nil))

		hw, err := selectionScope(cl).hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("b-owned"))
	})

	t.Run("an_interruptible_machine_only_takes_interruptible_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		// Sorted by name, the one that cannot be taken back would be chosen first.
		cl := newHardwareTestClient(g, selectionHardware("a-owned", nil, nil), interruptibleHardware("b-borrowed", "true"))

		scope := selectionScope(cl)
		scope.tinkerbellMachine.Spec.Interruptible = true

		hw, err := scope.hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("b-borrowed"))
	})

	t.Run("only_the_value_true_marks_hardware_interruptible", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		cl := newHardwareTestClient(g, interruptibleHardware("a-owned", "false"))

		hw, err := selectionScope(cl).hardwareForMachine()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(hw.Name).To(Equal("a-owned"))

		scope := selectionScope(cl)
		scope.tinkerbellMachine.Spec.Interruptible = true

		_, err = scope.hardwareForMachine()
		g.Expect(err).To(MatchError(ErrNoHardwareAvailable))
	})

	t.Run("it_applies_to_every_required_affinity_term", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		borrowed := interruptibleHardware("a-borrowed", "true")
		borrowed.Labels["role"] = "gpu"

		cl := newHardwareTestClient(g, borrowed)

		scope := selectionScope(cl)
		scope.tinkerbellMachine.Spec.HardwareAffinity = &infrastructurev1.HardwareAffinity{
			Required: []infrastructurev1.HardwareAffinityTerm{
				{LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "worker"}}},
				{LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "gpu"}}},
			},
		}

		_, err := scope.hardwareForMachine()
		g.Expect(err).To(MatchError(ErrNoHardwareAvailable))
	})
}

func TestNoHardwareMessageSaysWhichKindWasLookedFor(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		interruptible bool
		want          string
	}{
		"interruptible":     {interruptible: true, want: "no unclaimed interruptible Hardware (label " + InterruptibleLabel + "=true)"},
		"not interruptible": {want: "no unclaimed Hardware matches"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			scope := selectionScope(newHardwareTestClient(g))
			scope.tinkerbellMachine.Spec.Interruptible = tc.interruptible

			_, err := scope.hardwareForMachine()
			g.Expect(err).To(MatchError(ErrNoHardwareAvailable))

			scope.reportHardwareSelection(err)

			selected := conditions.Get(scope.tinkerbellMachine, infrastructurev1.HardwareSelectedCondition)
			g.Expect(selected).NotTo(BeNil())
			g.Expect(selected.Message).To(ContainSubstring(tc.want))
		})
	}
}
