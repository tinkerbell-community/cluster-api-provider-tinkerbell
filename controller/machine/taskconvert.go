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

	"github.com/tinkerbell/tinkerbell/api/conversion"
	rufiov1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/bmc"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// The machine's tasks entries are written in CAPT's own copies of Tinkerbell's earlier v1alpha2
// Task and boot option types (see api/v1beta2/task_types.go). This file converts them to the
// Tinkerbell types CAPT creates Tasks and Workflows with.

// ErrBMCOperationNotConvertible is returned for a customboot operation Tinkerbell has no
// operation for, such as a boot device it does not know.
var ErrBMCOperationNotConvertible = errors.New("customboot operation has no Tinkerbell equivalent")

// maxWorkflowTaskName is the longest name of a Workflow task.
const maxWorkflowTaskName = 63

var invalidTaskNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// taskSpec returns the Tinkerbell TaskSpec of an inline Task. Template text is rewritten from the
// paths of Tinkerbell's earlier v1alpha2 shape, which the entry was written against, to the
// current ones (conversion.RewriteTemplatePaths): .workflow.spec.globals.templateMap.device_1 is
// .workflow.spec.vars.device_1, .hardware.spec.arch is .hardware.spec.platform.arch, and so on.
// It returns the paths it could not rewrite, each prefixed with the field it is in.
func taskSpec(in *infrastructurev1.TaskSpec) (tinkv2.TaskSpec, []string) {
	var problems []string

	text := func(field, s string) string {
		out, lost, _ := conversion.RewriteTemplatePaths(s)
		for _, p := range lost {
			problems = append(problems, fmt.Sprintf("%s: %s %s", field, p.Path, p.Reason))
		}

		return out
	}

	textMap := func(field string, in map[string]string) map[string]string {
		if in == nil {
			return nil
		}

		out := make(map[string]string, len(in))
		for _, k := range slices.Sorted(maps.Keys(in)) {
			out[k] = text(field+"."+k, in[k])
		}

		return out
	}

	volumes := func(field string, in []infrastructurev1.TaskVolume) []tinkv2.Volume {
		var out []tinkv2.Volume
		if len(in) > 0 {
			out = make([]tinkv2.Volume, 0, len(in))
		}

		for i, v := range in {
			out = append(out, tinkv2.Volume(text(fmt.Sprintf("%s[%d]", field, i), string(v))))
		}

		return out
	}

	out := tinkv2.TaskSpec{}

	for i, a := range in.Actions {
		field := fmt.Sprintf("spec.actions[%d]", i)
		action := tinkv2.Action{
			Name:    a.Name,
			If:      text(field+".if", a.If),
			Image:   text(field+".image", a.Image),
			Command: text(field+".command", a.Command),
			Env:     textMap(field+".env", a.Env),
			Volumes: volumes(field+".volumes", a.Volumes),
			Namespaces: tinkv2.Namespaces{
				Network: a.Namespaces.Network,
				PID:     a.Namespaces.PID,
			},
			TimeoutSeconds: a.TimeoutSeconds,
		}

		for j, arg := range a.Args {
			action.Args = append(action.Args, text(fmt.Sprintf("%s.args[%d]", field, j), arg))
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

	out.Env = textMap("spec.env", in.Env)
	out.Vars = textMap("spec.vars", in.Vars)
	out.Volumes = volumes("spec.volumes", in.Volumes)

	return out, problems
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
// operation, through the conversion Tinkerbell migrates its own stored operations with. A power
// "status" does nothing and is left out; anything else without an equivalent is refused.
func bmcOperations(field string, in []infrastructurev1.BMCOperations) ([]rufiov2.Operation, error) {
	var out []rufiov2.Operation

	for i, op := range in {
		converted := conversion.ActionsToV1Alpha2Operations([]rufiov1.Action{bmcAction(op)})
		if len(converted) == 0 {
			if op.PowerAction != nil && *op.PowerAction == infrastructurev1.PowerActionStatus {
				continue
			}

			return nil, fmt.Errorf("%w: customboot.%s[%d]", ErrBMCOperationNotConvertible, field, i)
		}

		if op.TimeoutSeconds > 0 {
			for j := range converted {
				timeout := op.TimeoutSeconds
				converted[j].TimeoutSeconds = &timeout
			}
		}

		out = append(out, converted...)
	}

	return out, nil
}

// bmcAction returns op as the v1alpha1 BMC action it was copied from.
func bmcAction(op infrastructurev1.BMCOperations) rufiov1.Action {
	action := rufiov1.Action{}
	if op.PowerAction != nil {
		power := rufiov1.PowerAction(*op.PowerAction)
		action.PowerAction = &power
	}

	if d := op.BootDevice; d != nil {
		action.BootDevice = &rufiov1.BootDeviceConfig{Device: rufiov1.BootDevice(d.Name), Persistent: d.Persistent, EFIBoot: d.EFIBoot}
	}

	if v := op.VirtualMediaAction; v != nil {
		action.VirtualMediaAction = &rufiov1.VirtualMediaAction{MediaURL: v.MediaURL, Kind: rufiov1.VirtualMediaKind(v.Kind)}
	}

	if n := op.NetworkBootConfig; n != nil {
		action.NetworkBootConfig = &rufiov1.NetworkBootConfig{
			HTTPBootEnabled: n.HTTPBootEnabled,
			PXEBootEnabled:  n.PXEBootEnabled,
			HTTPBootURL:     n.HTTPBootURL,
			HTTPBootTLSMode: n.HTTPBootTLSMode,
		}
	}

	return action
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
