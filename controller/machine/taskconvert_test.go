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

package machine

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	"k8s.io/utils/ptr"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

func Test_taskSpec_rewrites_paths_and_maps_actions(t *testing.T) {
	t.Parallel()

	in := &infrastructurev1.TaskSpec{
		Actions: []infrastructurev1.TaskAction{{
			Name:           "write",
			If:             `{{ eq .hardware.spec.arch "amd64" }}`,
			Image:          "quay.io/x/image2disk:{{ .hardware.spec.arch }}",
			Command:        "/bin/write",
			Args:           []string{"--dest", "{{ .workflow.spec.globals.templateMap.device_1 }}"},
			Env:            map[string]string{"AGENT": "{{ .hardware.spec.agentID }}"},
			Volumes:        []infrastructurev1.TaskVolume{"/dev:/dev"},
			Namespaces:     infrastructurev1.TaskNamespaces{PID: "host"},
			Retries:        3,
			TimeoutSeconds: ptr.To[int64](600),
			Background:     true,
		}, {
			Name:  "plain",
			Image: "alpine",
		}},
		Env: map[string]string{
			"USERDATA": "{{ .hardware.spec.instance.userdata }}",
			"DIGGED":   `{{ dig "spec" "instance" "userdata" "" .hardware }}`,
		},
		Vars:    map[string]string{"disk": "{{ (index .hardware.spec.storageDevices 0).name }}"},
		Volumes: []infrastructurev1.TaskVolume{"/data:/data"},
	}

	got, problems := taskSpec(in)

	want := tinkv2.TaskSpec{
		Actions: []tinkv2.Action{{
			Name:           "write",
			If:             `{{ eq .hardware.spec.platform.arch "amd64" }}`,
			Image:          "quay.io/x/image2disk:{{ .hardware.spec.platform.arch }}",
			Command:        "/bin/write",
			Args:           []string{"--dest", "{{ .workflow.spec.vars.device_1 }}"},
			Env:            map[string]string{"AGENT": "{{ .hardware.spec.agent.id }}"},
			Volumes:        []tinkv2.Volume{"/dev:/dev"},
			Namespaces:     tinkv2.Namespaces{PID: "host"},
			Retries:        ptr.To[int32](3),
			TimeoutSeconds: ptr.To[int64](600),
			Background:     ptr.To(true),
		}, {
			Name:  "plain",
			Image: "alpine",
		}},
		Env: map[string]string{
			"USERDATA": "{{ .hardware.spec.instance.userData }}",
			"DIGGED":   `{{ dig "spec" "instance" "userData" "" .hardware }}`,
		},
		Vars:    map[string]string{"disk": "{{ (index .hardware.spec.storageDevices 0).name }}"},
		Volumes: []tinkv2.Volume{"/data:/data"},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("taskSpec() mismatch (-want +got):\n%s", diff)
	}

	if len(problems) != 0 {
		t.Errorf("problems = %v, want none", problems)
	}
}

func Test_taskSpec_reports_paths_it_cannot_rewrite(t *testing.T) {
	t.Parallel()

	in := &infrastructurev1.TaskSpec{Actions: []infrastructurev1.TaskAction{{
		Name:  "a",
		Image: "alpine",
		Env:   map[string]string{"TLS": "{{ .hardware.spec.bmc.connection.insecureTLS }}"},
	}}}

	_, problems := taskSpec(in)

	if want := []string{`spec.actions[0].env.TLS: .hardware.spec.bmc.connection.insecureTLS has no equivalent in upstream's v1alpha2`}; !cmp.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

func Test_taskBoot(t *testing.T) {
	t.Parallel()

	off := infrastructurev1.PowerActionHardOff
	status := infrastructurev1.PowerActionStatus

	tests := map[string]struct {
		in      *infrastructurev1.TaskBootOptions
		want    *tinkv2.Boot
		wantErr bool
	}{
		"nil":   {},
		"empty": {in: &infrastructurev1.TaskBootOptions{}},
		"netboot toggled": {
			in:   &infrastructurev1.TaskBootOptions{ToggleNetboot: true, BootMode: infrastructurev1.BootModeNetboot},
			want: &tinkv2.Boot{Method: tinkv2.BootMethodNetboot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
		},
		"toggle only": {
			in:   &infrastructurev1.TaskBootOptions{ToggleNetboot: true},
			want: &tinkv2.Boot{NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
		},
		"iso": {
			in:   &infrastructurev1.TaskBootOptions{BootMode: infrastructurev1.BootModeIsoboot, ISOURL: "http://x/hook.iso"},
			want: &tinkv2.Boot{Method: tinkv2.BootMethodISOBoot, ISOBoot: &tinkv2.ISOBoot{URL: "http://x/hook.iso"}},
		},
		"customboot": {
			in: &infrastructurev1.TaskBootOptions{
				BootMode: infrastructurev1.BootModeCustomboot,
				Customboot: &infrastructurev1.TaskCustomboot{
					PreOperations: []infrastructurev1.BMCOperations{
						{BootDevice: &infrastructurev1.BMCBootDeviceConfig{Name: infrastructurev1.BootDevicePXE, EFIBoot: true}},
						{PowerAction: &status},
					},
					PostOperations: []infrastructurev1.BMCOperations{{PowerAction: &off, TimeoutSeconds: 30}},
				},
			},
			want: &tinkv2.Boot{
				Method: tinkv2.BootMethodCustomBoot,
				CustomBoot: &tinkv2.CustomBoot{
					PreOperations:  []rufiov2.Operation{{BootDevice: &rufiov2.BootDeviceOperation{Name: rufiov2.BootDevicePXE, Mode: rufiov2.BootDeviceModeUEFI}}},
					PostOperations: []rufiov2.Operation{{Power: ptr.To(rufiov2.PowerOperationOff), TimeoutSeconds: ptr.To[int64](30)}},
				},
			},
		},
		"customboot with an unknown boot device": {
			in: &infrastructurev1.TaskBootOptions{
				BootMode: infrastructurev1.BootModeCustomboot,
				Customboot: &infrastructurev1.TaskCustomboot{PreOperations: []infrastructurev1.BMCOperations{
					{BootDevice: &infrastructurev1.BMCBootDeviceConfig{Name: "floppy"}},
				}},
			},
			wantErr: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := taskBoot(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("taskBoot() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_workflowTaskNames(t *testing.T) {
	t.Parallel()

	tasks := []infrastructurev1.MachineTask{
		{Name: "install"},
		{Name: "Talos.Install_v1"},
		{Name: "install"},
		{Name: "..."},
		{Name: "a-very-long-task-name-that-goes-on-and-on-well-past-sixty-three-characters"},
	}

	want := []string{
		"install",
		"talos-install-v1",
		"install-2",
		"task-3",
		"a-very-long-task-name-that-goes-on-and-on-well-past-sixty-three",
	}

	if diff := cmp.Diff(want, workflowTaskNames(tasks)); diff != "" {
		t.Errorf("workflowTaskNames() mismatch (-want +got):\n%s", diff)
	}
}
