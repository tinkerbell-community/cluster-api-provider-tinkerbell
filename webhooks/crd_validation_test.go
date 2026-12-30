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

package webhooks_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const entryRuleMessage = "exactly one of taskRef and taskInline must be set"

func inlineEntry(name string) v1beta2.MachineTask {
	return v1beta2.MachineTask{
		Name:       name,
		TaskInline: &v1beta2.TaskSpec{Actions: []v1beta2.TaskAction{{Name: "a", Image: "alpine"}}},
	}
}

func refEntry(name, task string) v1beta2.MachineTask {
	return v1beta2.MachineTask{Name: name, TaskRef: &v1beta2.TaskRef{Name: task}}
}

func clusterTemplateWith(spec v1beta2.TinkerbellClusterSpec) *v1beta2.TinkerbellClusterTemplate {
	return &v1beta2.TinkerbellClusterTemplate{Spec: v1beta2.TinkerbellClusterTemplateSpec{
		Template: v1beta2.TinkerbellClusterTemplateResource{Spec: spec},
	}}
}

func poolWith(config v1beta2.TinkerbellMachineConfig) *v1beta2.TinkerbellMachinePool {
	return &v1beta2.TinkerbellMachinePool{Spec: v1beta2.TinkerbellMachinePoolSpec{TinkerbellMachineConfig: config}}
}

func poolTemplateWith(config v1beta2.TinkerbellMachineConfig) *v1beta2.TinkerbellMachinePoolTemplate {
	return &v1beta2.TinkerbellMachinePoolTemplate{Spec: v1beta2.TinkerbellMachinePoolTemplateSpec{
		Template: v1beta2.TinkerbellMachinePoolTemplateResource{Spec: config},
	}}
}

func machineWith(config v1beta2.TinkerbellMachineConfig) *v1beta2.TinkerbellMachine {
	return &v1beta2.TinkerbellMachine{Spec: v1beta2.TinkerbellMachineSpec{TinkerbellMachineConfig: config}}
}

// TestCRDValidation runs CAPT's CRDs in a real API server, so their CEL rules and list
// markers (which webhooks and the fake client do not apply) are exercised. It needs envtest's
// binaries (KUBEBUILDER_ASSETS) and is skipped without them.
func TestCRDValidation(t *testing.T) {
	t.Parallel()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run against CAPT's CRDs")
	}

	g := NewWithT(t)

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}

	cfg, err := env.Start()
	g.Expect(err).NotTo(HaveOccurred())

	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stopping envtest: %v", err)
		}
	})

	scheme := runtime.NewScheme()
	g.Expect(v1beta2.AddToScheme(scheme)).To(Succeed())

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	g.Expect(err).NotTo(HaveOccurred())

	rejected := rejectedObjects()

	for i, tt := range rejected {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			tt.obj.SetName(fmt.Sprintf("rejected-%d", i))
			tt.obj.SetNamespace(metav1.NamespaceDefault)

			err := c.Create(context.Background(), tt.obj)
			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring(tt.want))
		})
	}

	accepted := acceptedObjects()

	for i, tt := range accepted {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			tt.obj.SetName(fmt.Sprintf("accepted-%d", i))
			tt.obj.SetNamespace(metav1.NamespaceDefault)

			g.Expect(c.Create(context.Background(), tt.obj)).To(Succeed())
		})
	}
}

// rejectedObject is an object the CRDs must refuse, with part of the reason.
type rejectedObject struct {
	name string
	obj  client.Object
	want string
}

func rejectedObjects() []rejectedObject {
	bootISO := inlineEntry("a")
	bootISO.BootOptions = &v1beta2.TaskBootOptions{BootMode: "iso"}

	both := inlineEntry("a")
	both.TaskRef = &v1beta2.TaskRef{Name: "shared"}

	withRefs := inlineEntry("a")
	withRefs.TaskInline.References = map[string]v1beta2.TaskReference{"secret": {Name: "s", Resource: "secrets", Version: "v1"}}

	return append(append(referenceRejections(), secureBootRejections()...), []rejectedObject{
		{
			// The machine's own boot options take the boot modes of a tasks entry.
			name: "machine with the legacy iso boot mode",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks:       []v1beta2.MachineTask{inlineEntry("a")},
				BootOptions: v1beta2.BootOptions{BootMode: "iso", ISOURL: "http://example.com/hook.iso"},
			}),
			want: "Unsupported value",
		},
		{
			name: "machine with customboot operations and another boot mode",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks: []v1beta2.MachineTask{inlineEntry("a")},
				BootOptions: v1beta2.BootOptions{
					BootMode: v1beta2.BootModeNetboot,
					Customboot: &v1beta2.TaskCustomboot{
						PreOperations: []v1beta2.BMCOperations{{PowerAction: ptr.To(v1beta2.PowerActionHardOff)}},
					},
				},
			}),
			want: "customboot needs bootMode customboot",
		},
		{
			name: "entry with taskRef and taskInline",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{both}}),
			want: entryRuleMessage,
		},
		{
			name: "entry with neither taskRef nor taskInline",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{{Name: "a"}}}),
			want: entryRuleMessage,
		},
		{
			name: "two entries with the same name",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{inlineEntry("a"), refEntry("a", "shared")}}),
			want: "Duplicate value",
		},
		{
			name: "taskRef with an empty name",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{refEntry("a", "")}}),
			want: "at least 1 char",
		},
		{
			name: "inline task with references",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{withRefs}}),
			want: "taskInline cannot set references",
		},
		{
			name: "machine pool with an empty provider ID in its list",
			obj: &v1beta2.TinkerbellMachinePool{Spec: v1beta2.TinkerbellMachinePoolSpec{
				TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{inlineEntry("a")}},
				ProviderIDList:          []string{""},
			}},
			want: "at least 1 char",
		},
		{
			name: "entry with the legacy iso boot mode",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{Tasks: []v1beta2.MachineTask{bootISO}}),
			want: "Unsupported value",
		},
	}...)
}

// secureBootRejections are the secure boot operations the CRDs must refuse.
func secureBootRejections() []rejectedObject {
	return []rejectedObject{
		{
			name: "machine with a secure boot operation that does two things",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks: []v1beta2.MachineTask{inlineEntry("a")},
				BootOptions: v1beta2.BootOptions{
					BootMode: v1beta2.BootModeCustomboot,
					Customboot: &v1beta2.TaskCustomboot{
						PreOperations: []v1beta2.BMCOperations{{SecureBoot: &v1beta2.BMCSecureBootOperation{
							Enabled: ptr.To(true), Policy: v1beta2.SecureBootPolicyCustom,
						}}},
					},
				},
			}),
			want: "must have at most 1 ",
		},
		{
			name: "machine with a secure boot operation next to another",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks: []v1beta2.MachineTask{inlineEntry("a")},
				BootOptions: v1beta2.BootOptions{
					BootMode: v1beta2.BootModeCustomboot,
					Customboot: &v1beta2.TaskCustomboot{
						PreOperations: []v1beta2.BMCOperations{{
							PowerAction: ptr.To(v1beta2.PowerActionHardOff),
							SecureBoot:  &v1beta2.BMCSecureBootOperation{Enabled: ptr.To(true)},
						}},
					},
				},
			}),
			want: "or secureBoot can be specified",
		},
	}
}

// referenceRejections are the references and vars objects the CRDs must refuse.
func referenceRejections() []rejectedObject {
	talos := v1beta2.WorkflowReference{
		Group: "bootstrap.cluster.x-k8s.io", Version: "v1beta1", Resource: "talosconfigs",
		Name: "{{ .bootstrap_config_name }}",
	}

	noVersion := talos
	noVersion.Version = ""

	tooMany := map[string]v1beta2.WorkflowReference{}
	for i := range 17 {
		tooMany[fmt.Sprintf("r%d", i)] = talos
	}

	return []rejectedObject{
		{
			name: "reference without a version",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{References: map[string]v1beta2.WorkflowReference{"talos": noVersion}}),
			want: "at least 1 char",
		},
		{
			name: "seventeen references",
			obj:  machineWith(v1beta2.TinkerbellMachineConfig{References: tooMany}),
			want: "must have at most 16 items",
		},
	}
}

// acceptedObject is an object the CRDs must take.
type acceptedObject struct {
	name string
	obj  client.Object
}

func acceptedObjects() []acceptedObject {
	mixed := []v1beta2.MachineTask{inlineEntry("install"), refEntry("cleanup", "shared")}

	return []acceptedObject{
		{name: "machine with a mixed list", obj: machineWith(v1beta2.TinkerbellMachineConfig{Tasks: mixed})},
		{
			name: "machine template with a mixed list",
			obj: &v1beta2.TinkerbellMachineTemplate{Spec: v1beta2.TinkerbellMachineTemplateSpec{
				Template: v1beta2.TinkerbellMachineTemplateResource{Spec: v1beta2.TinkerbellMachineConfig{Tasks: mixed}},
			}},
		},
		{name: "cluster with a mixed list", obj: &v1beta2.TinkerbellCluster{Spec: v1beta2.TinkerbellClusterSpec{Tasks: mixed}}},
		{name: "cluster template with a mixed list", obj: clusterTemplateWith(v1beta2.TinkerbellClusterSpec{Tasks: mixed})},
		{name: "machine pool with a mixed list", obj: poolWith(v1beta2.TinkerbellMachineConfig{Tasks: mixed})},
		{name: "machine pool template with a mixed list", obj: poolTemplateWith(v1beta2.TinkerbellMachineConfig{Tasks: mixed})},
		{
			name: "machine pool with provider IDs",
			obj: &v1beta2.TinkerbellMachinePool{Spec: v1beta2.TinkerbellMachinePoolSpec{
				TinkerbellMachineConfig: v1beta2.TinkerbellMachineConfig{Tasks: mixed},
				ProviderIDList:          []string{"tinkerbell://hw/a", "tinkerbell://hw/b"},
			}},
		},
		{name: "machine without tasks", obj: machineWith(v1beta2.TinkerbellMachineConfig{})},
		{
			name: "machine with customboot boot options",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks: mixed,
				BootOptions: v1beta2.BootOptions{
					BootMode: v1beta2.BootModeCustomboot,
					Customboot: &v1beta2.TaskCustomboot{
						PreOperations: []v1beta2.BMCOperations{
							{PowerAction: ptr.To(v1beta2.PowerActionHardOff)},
							{SecureBoot: &v1beta2.BMCSecureBootOperation{Policy: v1beta2.SecureBootPolicyCustom}},
							{SecureBoot: &v1beta2.BMCSecureBootOperation{
								ResetKeys: &v1beta2.BMCSecureBootResetKeys{Database: "dbx", ResetType: "DeleteAllKeys"},
							}},
							{SecureBoot: &v1beta2.BMCSecureBootOperation{Enabled: ptr.To(true)}},
						},
					},
				},
			}),
		},
		{
			name: "machine with tasks, references and vars",
			obj: machineWith(v1beta2.TinkerbellMachineConfig{
				Tasks: mixed,
				References: map[string]v1beta2.WorkflowReference{"talos": {
					Group: "bootstrap.cluster.x-k8s.io", Version: "v1beta1", Resource: "talosconfigs",
					Name: "{{ .bootstrap_config_name }}", Namespace: "{{ .machine_namespace }}",
				}},
				Vars: map[string]string{"schematic_id": "{{ .references.talos.status.imageFactory.schematicID }}"},
			}),
		},
	}
}
