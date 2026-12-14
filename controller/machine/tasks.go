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
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// Where a machine's Task list came from, for events and logs.
const (
	sourceMachine  = "TinkerbellMachine"
	sourceHardware = "Hardware"
	sourceCluster  = "TinkerbellCluster"
)

// Reasons of the events recorded about a machine's Task list.
const (
	conflictingHardwareAnnotationsReason = "ConflictingHardwareAnnotations"
	deprecatedTemplateSourceReason       = "DeprecatedTemplateSource"
	bootOptionsIgnoredReason             = "BootOptionsIgnored"
	templatedCustombootConfigReason      = "TemplatedCustombootConfig"
	taskNotFoundReason                   = "TaskNotFound"
	taskNotReadableReason                = "TaskNotReadable"
	taskManagedByCAPTReason              = "TaskManagedByCAPT"
	taskConflictReason                   = "TaskConflict"
	workflowNotRenderedReason            = "WorkflowNotRendered"
	bootModeWithoutBMCReason             = "BootModeWithoutBMC"
	taskOutsideNamespaceReason           = "TaskOutsideNamespace"
	taskTemplatePathsReason              = "TaskTemplatePathsNotRewritten"
	varsOverriddenReason                 = "VarsOverridden"
)

var (
	// ErrTaskNotFound is returned when a Task a machine's tasks reference does not exist.
	ErrTaskNotFound = errors.New("task not found")

	// ErrTaskConflict is returned when a Task CAPT would create for a machine's inline tasks
	// entry already exists and is not the machine's.
	ErrTaskConflict = errors.New("task belongs to something else")

	// ErrTaskManagedByCAPT is returned when a taskRef names a Task CAPT created for a machine,
	// which CAPT deletes with that machine.
	ErrTaskManagedByCAPT = errors.New("task is managed by CAPT for a machine")

	// ErrTaskOutsideNamespace is returned when a taskRef names a Task in another namespace than
	// the machine's Workflow: a Workflow runs Tasks of its own namespace only.
	ErrTaskOutsideNamespace = errors.New("task is not in the Workflow's namespace")

	// errWorkflowNotRendered is returned while Tinkerbell cannot render the machine's Workflow.
	errWorkflowNotRendered = errors.New("workflow tasks did not render")
)

// ErrTemplatedCustombootConfig is returned when a machine running Tasks would take its boot
// options from a custombootConfig with template expressions: they are v1alpha1 data, which a
// Workflow running Tasks would render with v1alpha2 data.
var ErrTemplatedCustombootConfig = errors.New("bootOptions.custombootConfig contains template expressions, " +
	"which a Workflow running Tasks renders with v1alpha2 data; set bootOptions on the tasks entries instead")

// hardwareTaskRefs returns the Tasks hw's HardwareTaskRefsAnnotation names, in order, as
// entries referencing them in hw's namespace. Blank items are skipped and repeats kept.
func hardwareTaskRefs(hw *tinkv2.Hardware) []infrastructurev1.MachineTask {
	var tasks []infrastructurev1.MachineTask

	for item := range strings.SplitSeq(hw.Annotations[HardwareTaskRefsAnnotation], ",") {
		name := strings.TrimSpace(item)
		if name == "" {
			continue
		}

		tasks = append(tasks, infrastructurev1.MachineTask{
			Name:    name,
			TaskRef: &infrastructurev1.TaskRef{Name: name, Namespace: hw.Namespace},
		})
	}

	return tasks
}

// taskSource returns the Task list the machine is provisioned from and where it came from: the
// machine, its Hardware's HardwareTaskRefsAnnotation, or the cluster, the most specific level
// with any source winning. It returns nil when that source is a template, or there is none, so
// the template path applies exactly as before.
func (scope *machineReconcileScope) taskSource(hw *tinkv2.Hardware) ([]infrastructurev1.MachineTask, string) {
	machine := scope.tinkerbellMachine.Spec

	switch {
	case len(machine.Tasks) > 0:
		return machine.Tasks, sourceMachine
	case machine.TemplateInline != "" || machine.TemplateRef != nil:
		return nil, ""
	}

	if tasks := hardwareTaskRefs(hw); len(tasks) > 0 {
		if _, ok := hw.Annotations[HardwareTemplateOverrideAnnotation]; ok {
			scope.warnf(conflictingHardwareAnnotationsReason,
				"Hardware %s/%s sets both %s and %s; running the Tasks", hw.Namespace, hw.Name,
				HardwareTaskRefsAnnotation, HardwareTemplateOverrideAnnotation)
		}

		return tasks, sourceHardware
	}

	if _, ok := hw.Annotations[HardwareTemplateOverrideAnnotation]; ok {
		return nil, ""
	}

	if cluster := scope.tinkerbellCluster.Spec; len(cluster.Tasks) > 0 {
		return cluster.Tasks, sourceCluster
	}

	return nil, ""
}

// taskBootOptions returns the boot of each of tasks, index-aligned with them.
//
// When any entry sets bootOptions, every entry's are converted as written, and entries without get
// none: what the user writes is what runs, as in a Tinkerbell v1alpha2 Workflow. Otherwise the
// first entry gets the boot CAPT has always given a machine (defaultBootOptions).
func (scope *machineReconcileScope) taskBootOptions(hw *tinkv2.Hardware, tasks []infrastructurev1.MachineTask) ([]*tinkv2.Boot, error) {
	options := make([]*tinkv2.Boot, len(tasks))

	explicit := false

	for i, task := range tasks {
		if task.BootOptions == nil {
			continue
		}

		boot, err := taskBoot(task.BootOptions)
		if err != nil {
			return nil, fmt.Errorf("tasks entry %q: bootOptions: %w", task.Name, err)
		}

		options[i] = boot
		explicit = true
	}

	if explicit {
		if !equality.Semantic.DeepEqual(scope.tinkerbellMachine.Spec.BootOptions, infrastructurev1.BootOptions{}) {
			scope.warnf(bootOptionsIgnoredReason,
				"spec.bootOptions is ignored: the tasks entries set their own bootOptions")
		}

		for _, name := range bootModesWithoutBMC(hw, tasks) {
			scope.warnf(bootModeWithoutBMCReason,
				"tasks entry %q sets bootOptions.bootMode, but Hardware %s/%s has no BMC: Tinkerbell will fail the Workflow", name, hw.Namespace, hw.Name)
		}

		return options, nil
	}

	if len(tasks) == 0 {
		return options, nil
	}

	first, err := scope.defaultBootOptions(hw)
	if err != nil {
		return nil, err
	}

	options[0] = first

	return options, nil
}

// bootModesWithoutBMC returns the names of the entries of tasks that set a boot mode, which
// Tinkerbell carries out through the Hardware's BMC, when hw has no BMC.
func bootModesWithoutBMC(hw *tinkv2.Hardware, tasks []infrastructurev1.MachineTask) []string {
	if hasBMC(hw) {
		return nil
	}

	var names []string

	for _, task := range tasks {
		if task.BootOptions != nil && task.BootOptions.BootMode != "" {
			names = append(names, task.Name)
		}
	}

	return names
}

// defaultBootOptions returns, as a v1alpha2 boot, the boot options CAPT gives a machine's Workflow
// from spec.bootOptions: netboot toggled, plus the boot mode when the Hardware has a BMC.
// They are those of the v1alpha1 Workflow CAPT has always built (newWorkflow), converted.
func (scope *machineReconcileScope) defaultBootOptions(hw *tinkv2.Hardware) (*tinkv2.Boot, error) {
	wf, err := scope.newWorkflow(hw)
	if err != nil {
		return nil, err
	}

	if templatedBootOptions(wf) {
		scope.warnf(templatedCustombootConfigReason, "%s", ErrTemplatedCustombootConfig.Error())

		return nil, ErrTemplatedCustombootConfig
	}

	if len(wf.Spec.Tasks) == 0 {
		return nil, nil
	}

	return wf.Spec.Tasks[0].Boot, nil
}

// createTaskWorkflow creates the machine's inline Tasks and a native v1alpha2 Workflow that runs
// tasks, in order, on hw. origin says where tasks came from (see taskSource).
//
// Nothing is created until everything the Workflow needs is known to be there: the referenced
// Tasks exist, no inline Task's name is taken, and the boot options and references resolve.
func (scope *machineReconcileScope) createTaskWorkflow(hw *tinkv2.Hardware, tasks []infrastructurev1.MachineTask, origin string, opts workflowOptions) error {
	if len(hw.Spec.StorageDevices) < 1 {
		return ErrHardwareMissingDiskConfiguration
	}

	refs, inline, err := scope.resolveTasks(tasks, origin, opts.taskPrefix)
	if err != nil {
		return err
	}

	boot, err := scope.taskBootOptions(hw, tasks)
	if err != nil {
		return err
	}

	var references map[string]tinkv2.Reference

	if opts.references {
		if references, err = scope.workflowReferences(hw); err != nil {
			return err
		}
	}

	if err := scope.ensureTasks(inline); err != nil {
		return err
	}

	wf := scope.taskWorkflow(hw, workflowTaskNames(tasks), refs, boot, references, opts)
	if err := scope.setResourceOwnership(wf); err != nil {
		return fmt.Errorf("setting workflow ownership: %w", err)
	}

	if err := scope.tinkerbellClient.Create(scope.ctx, wf); err != nil {
		return fmt.Errorf("creating workflow: %w", err)
	}

	scope.log.Info("created Workflow running v1alpha2 Tasks", "workflow", wf.Name, "tasks", len(tasks), "from", origin)

	return nil
}

// resolveTasks returns the Task each of tasks runs, index-aligned with them, and the inline
// Tasks to create for the machine. Every referenced Task must exist (all missing ones are
// reported together) and be one the user manages, and an inline Task's name must not be taken by
// a Task that is not the machine's.
func (scope *machineReconcileScope) resolveTasks(tasks []infrastructurev1.MachineTask, origin, prefix string) ([]tinkv2.SimpleReference, []tinkv2.Task, error) {
	refs := make([]tinkv2.SimpleReference, len(tasks))

	var (
		inline  []tinkv2.Task
		missing []string
	)

	for i, task := range tasks {
		if task.TaskRef == nil {
			created := scope.inlineTask(task, prefix)
			if err := scope.setResourceOwnership(&created); err != nil {
				return nil, nil, fmt.Errorf("setting Task ownership: %w", err)
			}

			inline = append(inline, created)
			refs[i] = tinkv2.SimpleReference{Name: created.Name}

			continue
		}

		ref, err := scope.referencedTask(task, origin)

		switch {
		case errors.Is(err, ErrTaskNotFound):
			missing = append(missing, scope.tinkerbellNamespace()+"/"+ref.Name)

			continue
		case err != nil:
			return nil, nil, err
		}

		refs[i] = ref
	}

	if len(missing) > 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrTaskNotFound, strings.Join(missing, ", "))
	}

	reason, err := scope.taskConflict(inline)
	if err != nil {
		return nil, nil, err
	}

	if reason != "" {
		scope.warnf(taskConflictReason, "%s", reason)

		return nil, nil, fmt.Errorf("%w: %s", ErrTaskConflict, reason)
	}

	return refs, inline, nil
}

// referencedTask returns the reference to the existing Task task names, its namespace
// defaulted to the Tinkerbell namespace, where the Workflow is. It returns ErrTaskOutsideNamespace
// for a Task in any other namespace, which a Workflow cannot run, ErrTaskNotFound when the Task
// does not exist, and ErrTaskManagedByCAPT when CAPT created it for a machine, which would delete
// it with that machine; each problem is recorded on the TinkerbellMachine.
func (scope *machineReconcileScope) referencedTask(task infrastructurev1.MachineTask, origin string) (tinkv2.SimpleReference, error) {
	key := types.NamespacedName{Name: task.TaskRef.Name, Namespace: cmp.Or(task.TaskRef.Namespace, scope.tinkerbellNamespace())}
	ref := tinkv2.SimpleReference{Name: key.Name}

	if key.Namespace != scope.tinkerbellNamespace() {
		scope.warnf(taskOutsideNamespaceReason,
			"Task %s, entry %q of the %s tasks, is not in namespace %q, where the machine's Workflow runs Tasks from",
			key, task.Name, origin, scope.tinkerbellNamespace())

		return ref, fmt.Errorf("%w: %s", ErrTaskOutsideNamespace, key)
	}

	existing := &tinkv2.Task{}
	if err := scope.tinkerbellClient.Get(scope.ctx, key, existing); err != nil {
		if apierrors.IsNotFound(err) {
			scope.warnf(taskNotFoundReason, "Task %s, entry %q of the %s tasks, does not exist", key, task.Name, origin)

			return ref, ErrTaskNotFound
		}

		scope.warnf(taskNotReadableReason, "Task %s, entry %q of the %s tasks, cannot be read: %v", key, task.Name, origin, err)

		return ref, fmt.Errorf("getting Task %s: %w", key, err)
	}

	if owner, managed := existing.Labels[LabelMachineName]; managed {
		scope.warnf(taskManagedByCAPTReason,
			"Task %s, entry %q of the %s tasks, was created by CAPT for machine %s and is deleted with it; use taskInline, or reference a Task you manage",
			key, task.Name, origin, owner)

		return ref, fmt.Errorf("%w: %s", ErrTaskManagedByCAPT, key)
	}

	return ref, nil
}

// taskWorkflow returns the machine's Workflow running the Tasks refs, named names, on hw, each
// with its boot from boot (index-aligned), as opts says: named opts.name, bounded by
// opts.timeoutSeconds, and with the rendered references and the machine's vars when
// opts.references.
//
// The vars always hold the machine variables and device_1, the identifier templates have always
// had: Tasks read them all as .workflow.spec.vars. They win over the machine's spec.vars entries
// of the same name, which are recorded on the TinkerbellMachine.
func (scope *machineReconcileScope) taskWorkflow(
	hw *tinkv2.Hardware, names []string, refs []tinkv2.SimpleReference, boot []*tinkv2.Boot, references map[string]tinkv2.Reference, opts workflowOptions,
) *tinkv2.Workflow {
	var vars map[string]string
	if opts.references {
		vars = maps.Clone(scope.tinkerbellMachine.Spec.Vars)
	}

	system := scope.taskTemplateData(hw)

	var overridden []string

	for _, key := range slices.Sorted(maps.Keys(system)) {
		if value, ok := vars[key]; ok && value != system[key] {
			overridden = append(overridden, key)
		}
	}

	if len(overridden) > 0 {
		scope.warnf(varsOverriddenReason,
			"spec.vars %s are machine variables, which the Workflow's vars carry instead", strings.Join(overridden, ", "))
	}

	if vars == nil {
		vars = make(map[string]string, len(system))
	}

	maps.Copy(vars, system)

	wf := &tinkv2.Workflow{
		ObjectMeta: metav1.ObjectMeta{Name: opts.name, Namespace: scope.tinkerbellNamespace()},
		Spec: tinkv2.WorkflowSpec{
			References: references,
			TaskInputs: tinkv2.TaskInputs{Vars: vars},
			Tasks:      make([]tinkv2.WorkflowTask, len(refs)),
		},
	}

	if opts.timeoutSeconds > 0 {
		wf.Spec.TimeoutSeconds = &opts.timeoutSeconds
	}

	for i, ref := range refs {
		wf.Spec.Tasks[i] = tinkv2.WorkflowTask{
			Name:         names[i],
			Target:       tinkv2.WorkflowTaskTarget{HardwareRef: &tinkv2.SimpleReference{Name: hw.Name}},
			RenderPolicy: tinkv2.RenderPolicyOnCreate,
			TaskRef:      ref.DeepCopy(),
			Boot:         boot[i],
		}
	}

	return wf
}

// workflowOptions says which of the machine's Workflows createTaskWorkflow builds.
type workflowOptions struct {
	// name is the Workflow's name.
	name string
	// taskPrefix goes between the machine's name and an inline entry's name in the Task's name.
	taskPrefix string
	// timeoutSeconds, when positive, bounds the Workflow.
	timeoutSeconds int64
	// references adds the machine's references and vars to the Workflow.
	references bool
}

// provisioningWorkflow is the Workflow that installs the machine: named after it, with its
// references and vars.
func (scope *machineReconcileScope) provisioningWorkflow() workflowOptions {
	return workflowOptions{name: scope.tinkerbellMachine.Name, references: true}
}

// inlineTaskName returns the name of the Task CAPT creates for the machine from an inline tasks
// entry: the machine's name, prefix and the entry's name.
func (scope *machineReconcileScope) inlineTaskName(task infrastructurev1.MachineTask, prefix string) string {
	return scope.tinkerbellMachine.Name + "-" + prefix + task.Name
}

// inlineTask returns the Task CAPT creates for the machine from an inline tasks entry, named
// inlineTaskName. Template paths that could not be rewritten to the current Tinkerbell shape are
// recorded on the TinkerbellMachine; Tinkerbell reports the render failure they cause.
func (scope *machineReconcileScope) inlineTask(task infrastructurev1.MachineTask, prefix string) tinkv2.Task {
	spec, problems := taskSpec(task.TaskInline)
	if len(problems) > 0 {
		scope.warnf(taskTemplatePathsReason, "tasks entry %q: template paths not rewritten to the current Tinkerbell shape: %s",
			task.Name, strings.Join(problems, "; "))
	}

	return tinkv2.Task{
		ObjectMeta: metav1.ObjectMeta{
			Name:      scope.inlineTaskName(task, prefix),
			Namespace: scope.tinkerbellNamespace(),
		},
		Spec: spec,
	}
}

// notRenderedMessage returns why Tinkerbell could not render wf, while it has not started and
// says so, or "".
func notRenderedMessage(wf *tinkv2.Workflow) string {
	if wf.Status.StartTime != nil {
		return ""
	}

	for _, c := range wf.Status.Conditions {
		if c.Type == tinkv2.TemplateRenderedSuccess && c.Status == metav1.ConditionFalse {
			return cmp.Or(c.Message, c.Reason, "no reason given")
		}
	}

	return ""
}
