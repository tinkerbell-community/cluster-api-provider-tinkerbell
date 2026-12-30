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
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	"k8s.io/utils/ptr"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

func Test_taskSpec_passes_template_paths_through_and_maps_actions(t *testing.T) {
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

	got := taskSpec(in)

	want := tinkv2.TaskSpec{
		Actions: []tinkv2.Action{{
			Name:           "write",
			If:             `{{ eq .hardware.spec.arch "amd64" }}`,
			Image:          "quay.io/x/image2disk:{{ .hardware.spec.arch }}",
			Command:        "/bin/write",
			Args:           []string{"--dest", "{{ .workflow.spec.globals.templateMap.device_1 }}"},
			Env:            map[string]string{"AGENT": "{{ .hardware.spec.agentID }}"},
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
			"USERDATA": "{{ .hardware.spec.instance.userdata }}",
			"DIGGED":   `{{ dig "spec" "instance" "userdata" "" .hardware }}`,
		},
		Vars:    map[string]string{"disk": "{{ (index .hardware.spec.storageDevices 0).name }}"},
		Volumes: []tinkv2.Volume{"/data:/data"},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("taskSpec() mismatch (-want +got):\n%s", diff)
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

func Test_bmcOperation(t *testing.T) {
	t.Parallel()

	power := func(a infrastructurev1.BMCPowerAction) infrastructurev1.BMCOperations {
		return infrastructurev1.BMCOperations{PowerAction: &a}
	}
	device := func(name infrastructurev1.BMCBootDevice, efi, persistent bool) infrastructurev1.BMCOperations {
		return infrastructurev1.BMCOperations{BootDevice: &infrastructurev1.BMCBootDeviceConfig{Name: name, EFIBoot: efi, Persistent: persistent}}
	}

	tests := map[string]struct {
		in     infrastructurev1.BMCOperations
		want   rufiov2.Operation
		wantOK bool
	}{
		"power on":       {in: power(infrastructurev1.PowerActionOn), want: rufiov2.Operation{Power: ptr.To(rufiov2.PowerOperationOn)}, wantOK: true},
		"power off":      {in: power(infrastructurev1.PowerActionHardOff), want: rufiov2.Operation{Power: ptr.To(rufiov2.PowerOperationOff)}, wantOK: true},
		"power soft off": {in: power(infrastructurev1.PowerActionSoftOff), want: rufiov2.Operation{Power: ptr.To(rufiov2.PowerOperationGracefulShutdown)}, wantOK: true},
		"power cycle":    {in: power(infrastructurev1.PowerActionCycle), want: rufiov2.Operation{Power: ptr.To(rufiov2.PowerOperationPowerCycle)}, wantOK: true},
		"power reset":    {in: power(infrastructurev1.PowerActionReset), want: rufiov2.Operation{Power: ptr.To(rufiov2.PowerOperationForceRestart)}, wantOK: true},
		"power status":   {in: power(infrastructurev1.PowerActionStatus)},
		"unknown power":  {in: power("explode")},
		"boot device bios mode": {
			in:     device(infrastructurev1.BootDevicePXE, false, false),
			want:   rufiov2.Operation{BootDevice: &rufiov2.BootDeviceOperation{Name: rufiov2.BootDevicePXE, Mode: rufiov2.BootDeviceModeBIOS}},
			wantOK: true,
		},
		"boot device efi": {
			in:     device(infrastructurev1.BootDeviceDisk, true, false),
			want:   rufiov2.Operation{BootDevice: &rufiov2.BootDeviceOperation{Name: rufiov2.BootDeviceDisk, Mode: rufiov2.BootDeviceModeUEFI}},
			wantOK: true,
		},
		"boot device persistent": {
			in: device(infrastructurev1.BootDeviceCDROM, true, true),
			want: rufiov2.Operation{BootDevice: &rufiov2.BootDeviceOperation{
				Name: rufiov2.BootDeviceCDROM, Mode: rufiov2.BootDeviceModeUEFI, Override: rufiov2.BootOverridePersistent,
			}},
			wantOK: true,
		},
		"boot device name is case insensitive": {
			in:     device("UEFI_HTTP", true, false),
			want:   rufiov2.Operation{BootDevice: &rufiov2.BootDeviceOperation{Name: rufiov2.BootDeviceUEFIHTTP, Mode: rufiov2.BootDeviceModeUEFI}},
			wantOK: true,
		},
		"unknown boot device": {in: device("floppy", false, false)},
		"virtual media insert": {
			in: infrastructurev1.BMCOperations{VirtualMediaAction: &infrastructurev1.BMCVirtualMediaAction{
				Kind: infrastructurev1.VirtualMediaCD, MediaURL: "http://x/a.iso",
			}},
			want: rufiov2.Operation{VirtualMedia: &rufiov2.VirtualMediaOperation{
				Kind: rufiov2.VirtualMediaCD, State: rufiov2.VirtualMediaStateInserted, URL: "http://x/a.iso",
			}},
			wantOK: true,
		},
		"virtual media eject": {
			in: infrastructurev1.BMCOperations{VirtualMediaAction: &infrastructurev1.BMCVirtualMediaAction{Kind: infrastructurev1.VirtualMediaCD}},
			want: rufiov2.Operation{VirtualMedia: &rufiov2.VirtualMediaOperation{
				Kind: rufiov2.VirtualMediaCD, State: rufiov2.VirtualMediaStateEjected,
			}},
			wantOK: true,
		},
		"network boot config": {
			in: infrastructurev1.BMCOperations{NetworkBootConfig: &infrastructurev1.BMCNetworkBootConfig{
				PXEBootEnabled:  ptr.To(false),
				HTTPBootEnabled: ptr.To(true),
				HTTPBootURL:     ptr.To("http://x/boot.efi"),
				HTTPBootTLSMode: ptr.To("None"),
			}},
			want: rufiov2.Operation{NetworkBootConfig: &rufiov2.NetworkBootConfigOperation{
				PXE: &rufiov2.PXEBootConfig{Enabled: ptr.To(false)},
				HTTP: &rufiov2.HTTPBootConfig{
					Enabled: ptr.To(true), URL: ptr.To("http://x/boot.efi"), TLSMode: ptr.To(rufiov2.HTTPBootTLSModeNone),
				},
			}},
			wantOK: true,
		},
		"network boot config pxe only": {
			in:     infrastructurev1.BMCOperations{NetworkBootConfig: &infrastructurev1.BMCNetworkBootConfig{PXEBootEnabled: ptr.To(true)}},
			want:   rufiov2.Operation{NetworkBootConfig: &rufiov2.NetworkBootConfigOperation{PXE: &rufiov2.PXEBootConfig{Enabled: ptr.To(true)}}},
			wantOK: true,
		},
		"secure boot enabled": {
			in:     infrastructurev1.BMCOperations{SecureBoot: &infrastructurev1.BMCSecureBootOperation{Enabled: ptr.To(true)}},
			want:   rufiov2.Operation{SecureBoot: &rufiov2.SecureBootOperation{Enabled: ptr.To(true)}},
			wantOK: true,
		},
		"secure boot policy": {
			in: infrastructurev1.BMCOperations{SecureBoot: &infrastructurev1.BMCSecureBootOperation{
				Policy: infrastructurev1.SecureBootPolicyCustom,
			}},
			want:   rufiov2.Operation{SecureBoot: &rufiov2.SecureBootOperation{Policy: rufiov2.SecureBootPolicyCustom}},
			wantOK: true,
		},
		"secure boot reset keys": {
			in: infrastructurev1.BMCOperations{SecureBoot: &infrastructurev1.BMCSecureBootOperation{
				ResetKeys: &infrastructurev1.BMCSecureBootResetKeys{Database: "dbx", ResetType: "DeleteAllKeys"},
			}},
			want: rufiov2.Operation{SecureBoot: &rufiov2.SecureBootOperation{
				ResetKeys: &rufiov2.SecureBootResetKeys{Database: "dbx", ResetType: "DeleteAllKeys"},
			}},
			wantOK: true,
		},
		"secure boot certificate import": {
			in: infrastructurev1.BMCOperations{SecureBoot: &infrastructurev1.BMCSecureBootOperation{
				CertificateImport: &infrastructurev1.BMCSecureBootCertificateImport{
					Database:                   "db",
					CertificatePEMConfigMapRef: infrastructurev1.BMCConfigMapKeyReference{Name: "db-cert", Key: "cert.pem"},
				},
			}},
			want: rufiov2.Operation{SecureBoot: &rufiov2.SecureBootOperation{
				CertificateImport: &rufiov2.SecureBootCertificateImport{
					Database:                   "db",
					CertificatePEMConfigMapRef: rufiov2.ConfigMapKeyReference{Name: "db-cert", Key: "cert.pem"},
				},
			}},
			wantOK: true,
		},
		"no operation": {in: infrastructurev1.BMCOperations{}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, ok := bmcOperation(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("bmcOperation() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_bmcOperations(t *testing.T) {
	t.Parallel()

	status, on := infrastructurev1.PowerActionStatus, infrastructurev1.PowerActionOn

	t.Run("per-operation timeout and skipped status", func(t *testing.T) {
		t.Parallel()

		got, err := bmcOperations("preOperations", []infrastructurev1.BMCOperations{
			{PowerAction: &status},
			{PowerAction: &on, TimeoutSeconds: 45},
			{PowerAction: &on},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []rufiov2.Operation{
			{Power: ptr.To(rufiov2.PowerOperationOn), TimeoutSeconds: ptr.To[int64](45)},
			{Power: ptr.To(rufiov2.PowerOperationOn)},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("bmcOperations() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("unknown boot device is not convertible and names its place", func(t *testing.T) {
		t.Parallel()

		_, err := bmcOperations("postOperations", []infrastructurev1.BMCOperations{
			{PowerAction: &on},
			{BootDevice: &infrastructurev1.BMCBootDeviceConfig{Name: "floppy"}},
		})
		if !errors.Is(err, ErrBMCOperationNotConvertible) {
			t.Fatalf("err = %v, want ErrBMCOperationNotConvertible", err)
		}

		if want := "customboot.postOperations[1]"; !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
	})

	t.Run("nothing in, nothing out", func(t *testing.T) {
		t.Parallel()

		got, err := bmcOperations("preOperations", nil)
		if err != nil || got != nil {
			t.Errorf("got %v, %v; want nil, nil", got, err)
		}
	})
}
