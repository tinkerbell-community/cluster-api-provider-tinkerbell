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

package webhooks_test

import (
	"context"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/webhooks"
)

func Test_valid_tinkerbell_machine(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	existingValidMachine := &v1beta2.TinkerbellMachine{}
	w := &webhooks.TinkerbellMachine{}

	for _, machine := range []v1beta2.TinkerbellMachine{
		// preferred affinity weight ranges
		{
			Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				HardwareAffinity: &v1beta2.HardwareAffinity{
					Preferred: []v1beta2.WeightedHardwareAffinityTerm{
						{
							Weight: 1,
							HardwareAffinityTerm: v1beta2.HardwareAffinityTerm{
								LabelSelector: metav1.LabelSelector{
									MatchLabels: map[string]string{"foo": "bar"},
								},
							},
						},
					},
				},
			}},
		},
		{
			Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				HardwareAffinity: &v1beta2.HardwareAffinity{
					Preferred: []v1beta2.WeightedHardwareAffinityTerm{
						{
							Weight: 50,
							HardwareAffinityTerm: v1beta2.HardwareAffinityTerm{
								LabelSelector: metav1.LabelSelector{
									MatchLabels: map[string]string{"foo": "bar"},
								},
							},
						},
					},
				},
			}},
		},
		{
			Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				HardwareAffinity: &v1beta2.HardwareAffinity{
					Preferred: []v1beta2.WeightedHardwareAffinityTerm{
						{
							Weight: 100,
							HardwareAffinityTerm: v1beta2.HardwareAffinityTerm{
								LabelSelector: metav1.LabelSelector{
									MatchLabels: map[string]string{"foo": "bar"},
								},
							},
						},
					},
				},
			}},
		},
	} {
		_, err := w.ValidateCreate(context.Background(), &machine)
		g.Expect(err).ToNot(HaveOccurred())
		_, err = w.ValidateUpdate(context.Background(), existingValidMachine, &machine)
		g.Expect(err).ToNot(HaveOccurred())
	}
}

func Test_invalid_tinkerbell_machine(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	existingValidMachine := &v1beta2.TinkerbellMachine{}
	w := &webhooks.TinkerbellMachine{}

	for _, machine := range []v1beta2.TinkerbellMachine{
		// invalid preferred affinity weight values
		{
			Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				HardwareAffinity: &v1beta2.HardwareAffinity{
					Preferred: []v1beta2.WeightedHardwareAffinityTerm{
						{
							Weight: -1,
							HardwareAffinityTerm: v1beta2.HardwareAffinityTerm{
								LabelSelector: metav1.LabelSelector{
									MatchLabels: map[string]string{"foo": "bar"},
								},
							},
						},
					},
				},
			}},
		},
		{
			Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				HardwareAffinity: &v1beta2.HardwareAffinity{
					Preferred: []v1beta2.WeightedHardwareAffinityTerm{
						{
							Weight: 101,
							HardwareAffinityTerm: v1beta2.HardwareAffinityTerm{
								LabelSelector: metav1.LabelSelector{
									MatchLabels: map[string]string{"foo": "bar"},
								},
							},
						},
					},
				},
			}},
		},
	} {
		_, err := w.ValidateCreate(context.Background(), &machine)
		g.Expect(err).To(HaveOccurred())
		_, err = w.ValidateUpdate(context.Background(), existingValidMachine, &machine)
		g.Expect(err).To(HaveOccurred())
	}
}

func Test_tinkerbell_machine_address_from_pool_is_immutable_once_hardware_is_selected(t *testing.T) {
	t.Parallel()

	pool := func(name string) *v1beta2.TinkerbellMachine {
		return &v1beta2.TinkerbellMachine{Spec: v1beta2.TinkerbellMachineSpec{
			TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{
				AddressFromPool: &ipamv1.IPPoolReference{APIGroup: "ipam.cluster.x-k8s.io", Kind: "InClusterIPPool", Name: name},
			},
		}}
	}

	t.Run("allowed_before_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), pool("a"), pool("b"))
		g.Expect(err).NotTo(HaveOccurred())
	})

	t.Run("rejected_after_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		old := pool("a")
		old.Spec.HardwareName = "hw"
		updated := pool("b")
		updated.Spec.HardwareName = "hw"

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), old, updated)
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("spec.addressFromPool"))
	})

	t.Run("unchanged_pool_is_fine_after_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		old := pool("a")
		old.Spec.HardwareName = "hw"
		updated := pool("a")
		updated.Spec.HardwareName = "hw"

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), old, updated)
		g.Expect(err).NotTo(HaveOccurred())
	})
}

// Hardware is selected once, by what the machine asked for at that time. Changing the request
// afterwards would leave the machine on Hardware of the other kind.
func Test_tinkerbell_machine_interruptible_is_immutable_once_hardware_is_selected(t *testing.T) {
	t.Parallel()

	machine := func(interruptible bool, hardwareName string) *v1beta2.TinkerbellMachine {
		return &v1beta2.TinkerbellMachine{Spec: v1beta2.TinkerbellMachineSpec{
			TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{Interruptible: interruptible},
			HardwareName:            hardwareName,
		}}
	}

	t.Run("allowed_before_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), machine(false, ""), machine(true, ""))
		g.Expect(err).NotTo(HaveOccurred())
	})

	t.Run("rejected_after_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), machine(false, "hw"), machine(true, "hw"))
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("spec.interruptible"))
	})

	t.Run("unchanged_is_fine_after_hardware_selection", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := (&webhooks.TinkerbellMachine{}).ValidateUpdate(context.Background(), machine(true, "hw"), machine(true, "hw"))
		g.Expect(err).NotTo(HaveOccurred())
	})
}
