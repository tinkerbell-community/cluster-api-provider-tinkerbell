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

package v1beta1

import (
	"math/rand"
	"strings"
	"testing"
	"text/template"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/apitesting/fuzzer"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	runtimeserializer "k8s.io/apimachinery/pkg/runtime/serializer"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/randfill"

	infrav2 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// cmpOpts are comparison options shared across all round-trip tests.
// EquateEmpty treats nil and empty slices/maps as equal.
var cmpOpts = cmp.Options{cmpopts.EquateEmpty()}

// cleanMeta removes Annotations (used by MarshalData/UnmarshalData for
// round-trip stashing) and ManagedFields (contains FieldsV1 CBOR that can't
// survive JSON round-trip) before fuzzing so they don't interfere.
func cleanMeta(obj metav1.Object) {
	obj.SetAnnotations(nil)
	obj.SetManagedFields(nil)
}

// testFuncs are template functions a v1alpha1 Template in these tests uses.
var testFuncs = template.FuncMap{"formatPartition": func(...any) string { return "" }}

// conversionAnnotations are the annotations the conversions keep their data in.
var conversionAnnotations = []string{dataAnnotation, infrav2.AnnotationV1Beta1, infrav2.AnnotationNotTranslated}

// dropConversionAnnotations removes what the conversions recorded on obj, to compare the rest.
func dropConversionAnnotations(obj metav1.Object) {
	deleteAnnotations(obj, conversionAnnotations...)
}

func v1beta1FuzzerFuncs(_ runtimeserializer.CodecFactory) []interface{} {
	return []interface{}{
		// A Template reference names an object: its name is not empty, and neither it nor its
		// namespace holds the "/" that separates them in infrav2.AnnotationTemplateRef.
		func(r *ObjectRef, c randfill.Continue) {
			c.FillNoCustom(r)

			r.Name = "t" + strings.ReplaceAll(r.Name, "/", "")
			r.Namespace = strings.ReplaceAll(r.Namespace, "/", "")
		},
		// A task Customboot is omitted from JSON when it has no operations (omitzero with
		// an IsZero method), so an empty one reads back as nil, as it does from the API server.
		func(b *infrav2.TaskBootOptions, c randfill.Continue) {
			c.FillNoCustom(b)
			if b.Customboot != nil && b.Customboot.IsZero() {
				b.Customboot = nil
			}
		},
		// Boot options without anything are omitted as a whole (omitzero with an IsZero
		// method), and so is their empty customboot.
		func(b *infrav2.BootOptions, c randfill.Continue) {
			c.FillNoCustom(b)
			if b.Customboot != nil && b.Customboot.IsZero() {
				b.Customboot = nil
			}
		},
	}
}

func TestFuzzyConversion(t *testing.T) {
	t.Parallel()
	f := fuzzer.FuzzerFor(fuzzer.MergeFuzzerFuncs(v1beta1FuzzerFuncs), rand.NewSource(0), runtimeserializer.CodecFactory{})

	t.Run("TinkerbellCluster spoke-hub-spoke", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			spoke := &TinkerbellCluster{}
			f.Fill(spoke)
			spoke.TypeMeta = metav1.TypeMeta{}
			cleanMeta(spoke)

			hub := &infrav2.TinkerbellCluster{}
			if err := ConvertClusterToHub(spoke, hub, testFuncs); err != nil {
				t.Fatalf("ConvertClusterToHub: %v", err)
			}
			result := &TinkerbellCluster{}
			if err := ConvertClusterFromHub(result, hub); err != nil {
				t.Fatalf("ConvertClusterFromHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(spoke, result, cmpOpts); diff != "" {
				t.Errorf("spoke-hub-spoke round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})

	t.Run("TinkerbellCluster hub-spoke-hub", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			hub := &infrav2.TinkerbellCluster{}
			f.Fill(hub)
			hub.TypeMeta = metav1.TypeMeta{}
			cleanMeta(hub)

			spoke := &TinkerbellCluster{}
			if err := ConvertClusterFromHub(spoke, hub); err != nil {
				t.Fatalf("ConvertClusterFromHub: %v", err)
			}
			result := &infrav2.TinkerbellCluster{}
			if err := ConvertClusterToHub(spoke, result, testFuncs); err != nil {
				t.Fatalf("ConvertClusterToHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(hub, result, cmpOpts); diff != "" {
				t.Errorf("hub-spoke-hub round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})

	t.Run("TinkerbellMachine spoke-hub-spoke", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			spoke := &TinkerbellMachine{}
			f.Fill(spoke)
			spoke.TypeMeta = metav1.TypeMeta{}
			cleanMeta(spoke)

			hub := &infrav2.TinkerbellMachine{}
			if err := ConvertMachineToHub(spoke, hub, testFuncs); err != nil {
				t.Fatalf("ConvertMachineToHub: %v", err)
			}
			result := &TinkerbellMachine{}
			if err := ConvertMachineFromHub(result, hub); err != nil {
				t.Fatalf("ConvertMachineFromHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(spoke, result, cmpOpts); diff != "" {
				t.Errorf("spoke-hub-spoke round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})

	t.Run("TinkerbellMachine hub-spoke-hub", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			hub := &infrav2.TinkerbellMachine{}
			f.Fill(hub)
			hub.TypeMeta = metav1.TypeMeta{}
			cleanMeta(hub)

			spoke := &TinkerbellMachine{}
			if err := ConvertMachineFromHub(spoke, hub); err != nil {
				t.Fatalf("ConvertMachineFromHub: %v", err)
			}
			result := &infrav2.TinkerbellMachine{}
			if err := ConvertMachineToHub(spoke, result, testFuncs); err != nil {
				t.Fatalf("ConvertMachineToHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(hub, result, cmpOpts); diff != "" {
				t.Errorf("hub-spoke-hub round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})

	t.Run("TinkerbellMachineTemplate spoke-hub-spoke", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			spoke := &TinkerbellMachineTemplate{}
			f.Fill(spoke)
			spoke.TypeMeta = metav1.TypeMeta{}
			cleanMeta(spoke)

			hub := &infrav2.TinkerbellMachineTemplate{}
			if err := ConvertMachineTemplateToHub(spoke, hub, testFuncs); err != nil {
				t.Fatalf("ConvertMachineTemplateToHub: %v", err)
			}
			result := &TinkerbellMachineTemplate{}
			if err := ConvertMachineTemplateFromHub(result, hub); err != nil {
				t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(spoke, result, cmpOpts); diff != "" {
				t.Errorf("spoke-hub-spoke round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})

	t.Run("TinkerbellMachineTemplate hub-spoke-hub", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			hub := &infrav2.TinkerbellMachineTemplate{}
			f.Fill(hub)
			hub.TypeMeta = metav1.TypeMeta{}
			cleanMeta(hub)

			spoke := &TinkerbellMachineTemplate{}
			if err := ConvertMachineTemplateFromHub(spoke, hub); err != nil {
				t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
			}
			result := &infrav2.TinkerbellMachineTemplate{}
			if err := ConvertMachineTemplateToHub(spoke, result, testFuncs); err != nil {
				t.Fatalf("ConvertMachineTemplateToHub: %v", err)
			}
			dropConversionAnnotations(result)
			if diff := cmp.Diff(hub, result, cmpOpts); diff != "" {
				t.Errorf("hub-spoke-hub round-trip mismatch (-want +got):\n%s", diff)
			}
		}
	})
}

// sampleTasks is a tasks list with an inline entry carrying boot options and a reference.
func sampleTasks() []infrav2.MachineTask {
	return []infrav2.MachineTask{
		{
			Name:        "install",
			BootOptions: &infrav2.TaskBootOptions{ToggleNetboot: true, BootMode: infrav2.BootModeNetboot},
			TaskInline: &infrav2.TaskSpec{Actions: []infrav2.TaskAction{
				{Name: "stream-image", Image: "quay.io/tinkerbell/actions/image2disk:latest"},
			}},
		},
		{Name: "shared", TaskRef: &infrav2.TaskRef{Name: "shared", Namespace: "tink"}},
	}
}

// TestTasksSurviveRoundTrip checks that the v1beta2-only tasks field survives a trip through
// v1beta1, which has no such field, for every kind that carries it.
func TestTasksSurviveRoundTrip(t *testing.T) {
	t.Parallel()

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachine{}
		want.Spec.Tasks = sampleTasks()

		spoke := &TinkerbellMachine{}
		if err := ConvertMachineFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachine{}
		if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec, got.Spec, cmpOpts); diff != "" {
			t.Errorf("tasks lost in the round trip (-want +got):\n%s", diff)
		}
	})

	t.Run("TinkerbellMachineTemplate", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachineTemplate{}
		want.Spec.Template.Spec.Tasks = sampleTasks()

		spoke := &TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineTemplateToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec.Template.Spec, got.Spec.Template.Spec, cmpOpts); diff != "" {
			t.Errorf("tasks lost in the round trip (-want +got):\n%s", diff)
		}
	})

	t.Run("TinkerbellCluster", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellCluster{}
		want.Spec.Tasks = sampleTasks()

		spoke := &TinkerbellCluster{}
		if err := ConvertClusterFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertClusterFromHub: %v", err)
		}

		got := &infrav2.TinkerbellCluster{}
		if err := ConvertClusterToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertClusterToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec, got.Spec, cmpOpts); diff != "" {
			t.Errorf("tasks lost in the round trip (-want +got):\n%s", diff)
		}
	})
}

// sampleReferences is a references block naming a machine's TalosConfig with templates.
func sampleReferences() map[string]infrav2.WorkflowReference {
	return map[string]infrav2.WorkflowReference{
		"talos": {
			Group:     "bootstrap.cluster.x-k8s.io",
			Version:   "v1beta1",
			Resource:  "talosconfigs",
			Name:      "{{ .bootstrap_config_name }}",
			Namespace: "{{ .machine_namespace }}",
		},
	}
}

func sampleVars() map[string]string {
	return map[string]string{"schematic_id": "{{ .references.talos.status.imageFactory.schematicID }}"}
}

// TestReferencesAndVarsSurviveRoundTrip checks that the v1beta2-only references and vars
// fields survive a trip through v1beta1, which has neither, for every kind that carries them.
func TestReferencesAndVarsSurviveRoundTrip(t *testing.T) {
	t.Parallel()

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachine{}
		want.Spec.References = sampleReferences()
		want.Spec.Vars = sampleVars()
		want.Spec.ReuseInstalledImage = true

		spoke := &TinkerbellMachine{}
		if err := ConvertMachineFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachine{}
		if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec, got.Spec, cmpOpts); diff != "" {
			t.Errorf("references or vars lost in the round trip (-want +got):\n%s", diff)
		}
	})

	t.Run("TinkerbellMachineTemplate", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachineTemplate{}
		want.Spec.Template.Spec.References = sampleReferences()
		want.Spec.Template.Spec.Vars = sampleVars()
		want.Spec.Template.Spec.ReuseInstalledImage = true

		spoke := &TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineTemplateToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec.Template.Spec, got.Spec.Template.Spec, cmpOpts); diff != "" {
			t.Errorf("references or vars lost in the round trip (-want +got):\n%s", diff)
		}
	})
}

func TestProvisioningAttemptsSurviveRoundTrip(t *testing.T) {
	t.Parallel()

	want := &infrav2.TinkerbellMachine{}
	want.Status.ProvisioningAttempts = 2

	spoke := &TinkerbellMachine{}
	if err := ConvertMachineFromHub(spoke, want); err != nil {
		t.Fatalf("ConvertMachineFromHub: %v", err)
	}

	got := &infrav2.TinkerbellMachine{}
	if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
		t.Fatalf("ConvertMachineToHub: %v", err)
	}

	if got.Status.ProvisioningAttempts != 2 {
		t.Errorf("provisioningAttempts lost in the round trip: got %d", got.Status.ProvisioningAttempts)
	}
}

func TestFailureDomainsSurviveRoundTrip(t *testing.T) {
	t.Parallel()

	t.Run("TinkerbellCluster", func(t *testing.T) {
		t.Parallel()

		controlPlane := true
		domains := []clusterv1.FailureDomain{{Name: "rack-a", ControlPlane: &controlPlane, Attributes: map[string]string{"pdu": "1"}}}

		want := &infrav2.TinkerbellCluster{}
		want.Spec.FailureDomains = domains
		want.Status.FailureDomains = domains

		spoke := &TinkerbellCluster{}
		if err := ConvertClusterFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertClusterFromHub: %v", err)
		}

		got := &infrav2.TinkerbellCluster{}
		if err := ConvertClusterToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertClusterToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec.FailureDomains, got.Spec.FailureDomains); diff != "" {
			t.Errorf("spec.failureDomains lost (-want +got):\n%s", diff)
		}

		if diff := cmp.Diff(want.Status.FailureDomains, got.Status.FailureDomains); diff != "" {
			t.Errorf("status.failureDomains lost (-want +got):\n%s", diff)
		}
	})

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachine{}
		want.Status.FailureDomain = "rack-a"

		spoke := &TinkerbellMachine{}
		if err := ConvertMachineFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachine{}
		if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineToHub: %v", err)
		}

		if got.Status.FailureDomain != "rack-a" {
			t.Errorf("status.failureDomain lost: got %q", got.Status.FailureDomain)
		}
	})
}

// v1beta1 has no interruptible field, in the spec or in the status.
func TestInterruptibleSurvivesRoundTrip(t *testing.T) {
	t.Parallel()

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()

		interruptible := true

		want := &infrav2.TinkerbellMachine{}
		want.Spec.Interruptible = true
		want.Status.Interruptible = &interruptible

		spoke := &TinkerbellMachine{}
		if err := ConvertMachineFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachine{}
		if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineToHub: %v", err)
		}

		if !got.Spec.Interruptible {
			t.Error("spec.interruptible lost")
		}

		if got.Status.Interruptible == nil || !*got.Status.Interruptible {
			t.Errorf("status.interruptible lost: got %v", got.Status.Interruptible)
		}
	})

	t.Run("TinkerbellMachineTemplate", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachineTemplate{}
		want.Spec.Template.Spec.Interruptible = true

		spoke := &TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineTemplateToHub: %v", err)
		}

		if !got.Spec.Template.Spec.Interruptible {
			t.Error("spec.template.spec.interruptible lost")
		}
	})
}

// v1beta1 templates have no status, so a v1beta1 client that reads a template and writes it back
// would otherwise wipe what the autoscaler scales from zero with.
func TestMachineTemplateStatusSurvivesRoundTrip(t *testing.T) {
	t.Parallel()

	want := &infrav2.TinkerbellMachineTemplate{}
	want.Status.Capacity = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8"), corev1.ResourceMemory: resource.MustParse("32Gi")}
	want.Status.NodeInfo = infrav2.NodeInfo{Architecture: infrav2.ArchitectureArm64, OperatingSystem: "linux"}

	spoke := &TinkerbellMachineTemplate{}
	if err := ConvertMachineTemplateFromHub(spoke, want); err != nil {
		t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
	}

	got := &infrav2.TinkerbellMachineTemplate{}
	if err := ConvertMachineTemplateToHub(spoke, got, testFuncs); err != nil {
		t.Fatalf("ConvertMachineTemplateToHub: %v", err)
	}

	if diff := cmp.Diff(want.Status, got.Status); diff != "" {
		t.Errorf("status lost in the round trip (-want +got):\n%s", diff)
	}
}

func TestNodeLabelSyncSurvivesRoundTrip(t *testing.T) {
	t.Parallel()

	want := &infrav2.TinkerbellCluster{}
	want.Spec.NodeLabelSync = &infrav2.NodeLabelSync{Prefixes: []string{"example.com/"}}

	spoke := &TinkerbellCluster{}
	if err := ConvertClusterFromHub(spoke, want); err != nil {
		t.Fatalf("ConvertClusterFromHub: %v", err)
	}

	got := &infrav2.TinkerbellCluster{}
	if err := ConvertClusterToHub(spoke, got, testFuncs); err != nil {
		t.Fatalf("ConvertClusterToHub: %v", err)
	}

	if diff := cmp.Diff(want.Spec.NodeLabelSync, got.Spec.NodeLabelSync); diff != "" {
		t.Errorf("nodeLabelSync lost (-want +got):\n%s", diff)
	}
}

func TestDeprovisionSurvivesRoundTrip(t *testing.T) {
	t.Parallel()

	deprovision := &infrav2.Deprovision{Tasks: sampleTasks(), TimeoutSeconds: 900}

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachine{}
		want.Spec.Deprovision = deprovision

		spoke := &TinkerbellMachine{}
		if err := ConvertMachineFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachine{}
		if err := ConvertMachineToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec.Deprovision, got.Spec.Deprovision, cmpOpts); diff != "" {
			t.Errorf("deprovision lost (-want +got):\n%s", diff)
		}
	})

	t.Run("TinkerbellMachineTemplate", func(t *testing.T) {
		t.Parallel()

		want := &infrav2.TinkerbellMachineTemplate{}
		want.Spec.Template.Spec.Deprovision = deprovision

		spoke := &TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateFromHub(spoke, want); err != nil {
			t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
		}

		got := &infrav2.TinkerbellMachineTemplate{}
		if err := ConvertMachineTemplateToHub(spoke, got, testFuncs); err != nil {
			t.Fatalf("ConvertMachineTemplateToHub: %v", err)
		}

		if diff := cmp.Diff(want.Spec.Template.Spec.Deprovision, got.Spec.Template.Spec.Deprovision, cmpOpts); diff != "" {
			t.Errorf("deprovision lost (-want +got):\n%s", diff)
		}
	})
}
