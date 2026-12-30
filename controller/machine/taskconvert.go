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
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// The machine's tasks entries are written in CAPT's own copies of Tinkerbell's v1alpha2 Task and
// boot option types (see api/v1beta2/task_types.go). This file converts them to the Tinkerbell
// types CAPT creates Tasks and Workflows with.

// ErrBMCOperationNotConvertible is returned for a customboot operation Tinkerbell has no
// operation for, such as a boot device it does not know.
var ErrBMCOperationNotConvertible = errors.New("customboot operation has no Tinkerbell equivalent")

// maxWorkflowTaskName is the longest name of a Workflow task.
const maxWorkflowTaskName = 63

var invalidTaskNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// taskSpec returns the Tinkerbell TaskSpec of an inline Task. Its template text is Tinkerbell's
// to render, with v1alpha2 data, and is passed on as written.
func taskSpec(in *infrastructurev1.TaskSpec) tinkv2.TaskSpec {
	volumes := func(in []infrastructurev1.TaskVolume) []tinkv2.Volume {
		var out []tinkv2.Volume
		if len(in) > 0 {
			out = make([]tinkv2.Volume, 0, len(in))
		}

		for _, v := range in {
			out = append(out, tinkv2.Volume(v))
		}

		return out
	}

	out := tinkv2.TaskSpec{
		Env:     maps.Clone(in.Env),
		Vars:    maps.Clone(in.Vars),
		Volumes: volumes(in.Volumes),
	}

	for _, a := range in.Actions {
		action := tinkv2.Action{
			Name:    a.Name,
			If:      a.If,
			Image:   a.Image,
			Command: a.Command,
			Args:    slices.Clone(a.Args),
			Env:     maps.Clone(a.Env),
			Volumes: volumes(a.Volumes),
			Namespaces: tinkv2.Namespaces{
				Network: a.Namespaces.Network,
				PID:     a.Namespaces.PID,
			},
			TimeoutSeconds: a.TimeoutSeconds,
		}

		if a.Retries > 0 {
			retries := int32(min(a.Retries, int(^uint32(0)>>1))) //nolint:gosec // bounded above
			action.Retries = &retries
		}

		if a.Background {
			background := true
			action.Background = &background
		}

		out.Actions = append(out.Actions, action)
	}

	return out
}

// taskBoot returns the Tinkerbell boot of a task with boot options b, or nil when they ask for
// nothing.
func taskBoot(b *infrastructurev1.TaskBootOptions) (*tinkv2.Boot, error) {
	if b == nil {
		return nil, nil
	}

	out := &tinkv2.Boot{}
	if b.ToggleNetboot {
		out.NetbootPolicy = tinkv2.NetbootPolicyEnabledDuringTask
	}

	switch b.BootMode {
	case "":
	case infrastructurev1.BootModeNetboot:
		out.Method = tinkv2.BootMethodNetboot
	case infrastructurev1.BootModeIsoboot:
		out.Method = tinkv2.BootMethodISOBoot
		out.ISOBoot = &tinkv2.ISOBoot{URL: b.ISOURL}
	case infrastructurev1.BootModeCustomboot:
		out.Method = tinkv2.BootMethodCustomBoot

		var err error
		if out.CustomBoot, err = customBoot(b.Customboot); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("bootMode %q is not one of netboot, isoboot or customboot", b.BootMode)
	}

	if out.IsZero() {
		return nil, nil
	}

	return out, nil
}

// customBoot converts the customboot operations c.
func customBoot(c *infrastructurev1.TaskCustomboot) (*tinkv2.CustomBoot, error) {
	out := &tinkv2.CustomBoot{}
	if c == nil {
		return out, nil
	}

	var err error
	if out.PreOperations, err = bmcOperations("preOperations", c.PreOperations); err != nil {
		return nil, err
	}

	if out.PostOperations, err = bmcOperations("postOperations", c.PostOperations); err != nil {
		return nil, err
	}

	return out, nil
}

// bmcOperations converts customboot operations. Each sets one field, which becomes one Tinkerbell
// operation. A power "status" does nothing and is left out; anything else without an equivalent
// is refused.
func bmcOperations(field string, in []infrastructurev1.BMCOperations) ([]rufiov2.Operation, error) {
	var out []rufiov2.Operation

	for i, op := range in {
		converted, ok := bmcOperation(op)
		if !ok {
			if op.PowerAction != nil && *op.PowerAction == infrastructurev1.PowerActionStatus {
				continue
			}

			return nil, fmt.Errorf("%w: customboot.%s[%d]", ErrBMCOperationNotConvertible, field, i)
		}

		if op.TimeoutSeconds > 0 {
			timeout := op.TimeoutSeconds
			converted.TimeoutSeconds = &timeout
		}

		out = append(out, converted)
	}

	return out, nil
}

// powerOperations are the Tinkerbell power operations of the power actions.
//
//nolint:gochecknoglobals // A lookup table.
var powerOperations = map[infrastructurev1.BMCPowerAction]rufiov2.PowerOperation{
	infrastructurev1.PowerActionOn:      rufiov2.PowerOperationOn,
	infrastructurev1.PowerActionHardOff: rufiov2.PowerOperationOff,
	infrastructurev1.PowerActionSoftOff: rufiov2.PowerOperationGracefulShutdown,
	infrastructurev1.PowerActionCycle:   rufiov2.PowerOperationPowerCycle,
	infrastructurev1.PowerActionReset:   rufiov2.PowerOperationForceRestart,
}

// bootDevices are the Tinkerbell boot devices of the boot device names.
//
//nolint:gochecknoglobals // A lookup table.
var bootDevices = map[string]rufiov2.BootDevice{
	"pxe":       rufiov2.BootDevicePXE,
	"disk":      rufiov2.BootDeviceDisk,
	"bios":      rufiov2.BootDeviceBIOS,
	"cdrom":     rufiov2.BootDeviceCDROM,
	"safe":      rufiov2.BootDeviceSafe,
	"usb":       rufiov2.BootDeviceUSB,
	"usb_cdrom": rufiov2.BootDeviceUSBCDROM,
	"uefi_http": rufiov2.BootDeviceUEFIHTTP,
}

// bmcOperation returns the Tinkerbell operation of op, which sets one field. It reports false for
// an operation Tinkerbell has none for.
func bmcOperation(op infrastructurev1.BMCOperations) (rufiov2.Operation, bool) {
	switch {
	case op.PowerAction != nil:
		power, ok := powerOperations[*op.PowerAction]
		if !ok {
			return rufiov2.Operation{}, false
		}

		return rufiov2.Operation{Power: &power}, true
	case op.BootDevice != nil:
		device, ok := bootDeviceOperation(op.BootDevice)
		if !ok {
			return rufiov2.Operation{}, false
		}

		return rufiov2.Operation{BootDevice: device}, true
	case op.VirtualMediaAction != nil:
		return rufiov2.Operation{VirtualMedia: virtualMediaOperation(op.VirtualMediaAction)}, true
	case op.NetworkBootConfig != nil:
		return rufiov2.Operation{NetworkBootConfig: networkBootConfigOperation(op.NetworkBootConfig)}, true
	case op.SecureBoot != nil:
		return rufiov2.Operation{SecureBoot: secureBootOperation(op.SecureBoot)}, true
	}

	return rufiov2.Operation{}, false
}

// bootDeviceOperation returns the Tinkerbell operation that sets the boot device in. It reports
// false for a device Tinkerbell does not know.
func bootDeviceOperation(in *infrastructurev1.BMCBootDeviceConfig) (*rufiov2.BootDeviceOperation, bool) {
	name, ok := bootDevices[strings.ToLower(string(in.Name))]
	if !ok {
		return nil, false
	}

	// Without efiBoot the device is booted in legacy BIOS mode, as it always was: an operation
	// without a mode boots UEFI.
	device := &rufiov2.BootDeviceOperation{Name: name, Mode: rufiov2.BootDeviceModeBIOS}
	if in.EFIBoot {
		device.Mode = rufiov2.BootDeviceModeUEFI
	}

	if in.Persistent {
		device.Override = rufiov2.BootOverridePersistent
	}

	return device, true
}

// virtualMediaOperation returns the Tinkerbell operation of the virtual media action in: it
// inserts the media at its URL, and ejects what is inserted when it has none.
func virtualMediaOperation(in *infrastructurev1.BMCVirtualMediaAction) *rufiov2.VirtualMediaOperation {
	media := &rufiov2.VirtualMediaOperation{
		Kind:  rufiov2.VirtualMediaKind(in.Kind),
		State: rufiov2.VirtualMediaStateEjected,
	}

	if in.MediaURL != "" {
		media.State, media.URL = rufiov2.VirtualMediaStateInserted, in.MediaURL
	}

	return media
}

// networkBootConfigOperation returns the Tinkerbell operation that applies the network boot
// configuration in.
func networkBootConfigOperation(in *infrastructurev1.BMCNetworkBootConfig) *rufiov2.NetworkBootConfigOperation {
	config := &rufiov2.NetworkBootConfigOperation{}

	if in.PXEBootEnabled != nil {
		config.PXE = &rufiov2.PXEBootConfig{Enabled: in.PXEBootEnabled}
	}

	if in.HTTPBootEnabled != nil || in.HTTPBootURL != nil || in.HTTPBootTLSMode != nil {
		config.HTTP = &rufiov2.HTTPBootConfig{Enabled: in.HTTPBootEnabled, URL: in.HTTPBootURL}

		if in.HTTPBootTLSMode != nil {
			mode := rufiov2.HTTPBootTLSMode(*in.HTTPBootTLSMode)
			config.HTTP.TLSMode = &mode
		}
	}

	return config
}

// secureBootOperation returns the Tinkerbell operation of the Secure Boot operation in.
func secureBootOperation(in *infrastructurev1.BMCSecureBootOperation) *rufiov2.SecureBootOperation {
	out := &rufiov2.SecureBootOperation{Enabled: in.Enabled, Policy: rufiov2.SecureBootPolicy(in.Policy)}

	if r := in.ResetKeys; r != nil {
		out.ResetKeys = &rufiov2.SecureBootResetKeys{Database: r.Database, ResetType: r.ResetType}
	}

	if c := in.CertificateImport; c != nil {
		out.CertificateImport = &rufiov2.SecureBootCertificateImport{
			Database: c.Database,
			CertificatePEMConfigMapRef: rufiov2.ConfigMapKeyReference{
				Name: c.CertificatePEMConfigMapRef.Name,
				Key:  c.CertificatePEMConfigMapRef.Key,
			},
		}
	}

	return out
}

// workflowTaskNames returns the names of the Workflow tasks running tasks, index-aligned with
// them: each entry's name made a DNS label, and made unique with a -<n> suffix.
func workflowTaskNames(tasks []infrastructurev1.MachineTask) []string {
	names := make([]string, len(tasks))
	seen := map[string]bool{}

	for i, task := range tasks {
		base := strings.Trim(invalidTaskNameChars.ReplaceAllString(strings.ToLower(task.Name), "-"), "-")
		if len(base) > maxWorkflowTaskName {
			base = strings.TrimRight(base[:maxWorkflowTaskName], "-")
		}

		if base == "" {
			base = "task-" + strconv.Itoa(i)
		}

		name := base
		for n := 2; seen[name]; n++ {
			suffix := "-" + strconv.Itoa(n)
			name = strings.TrimRight(base[:min(len(base), maxWorkflowTaskName-len(suffix))], "-") + suffix
		}

		seen[name] = true
		names[i] = name
	}

	return names
}
