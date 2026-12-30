package machine

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// ErrNoTasksFound is returned when no Tasks are configured for a machine at any level.
var ErrNoTasksFound = fmt.Errorf("no tasks found: set tasks on TinkerbellMachine, "+
	"hardware annotation %q, or tasks on TinkerbellCluster", HardwareTaskRefsAnnotation)

// errISOBootURLRequired is the error returned when the isoURL is required for iso boot mode.
var errISOBootURLRequired = errors.New("iso boot mode requires an isoURL")

func (scope *machineReconcileScope) getWorkflow() (*tinkv2.Workflow, error) {
	namespacedName := types.NamespacedName{
		Name:      scope.tinkerbellMachine.Name,
		Namespace: scope.tinkerbellNamespace(),
	}

	t := &tinkv2.Workflow{}

	err := scope.tinkerbellClient.Get(scope.ctx, namespacedName, t)
	if err != nil {
		return t, fmt.Errorf("getting workflow %s: %w", namespacedName, err)
	}

	return t, nil
}

// createWorkflow creates the machine's Workflow, which runs its Tasks on hw.
func (scope *machineReconcileScope) createWorkflow(hw *tinkv2.Hardware) error {
	if err := scope.ensureHardwareAgent(hw); err != nil {
		return err
	}

	tasks, origin, err := scope.taskSource(hw)
	if err != nil {
		return err
	}

	if len(tasks) == 0 {
		return scope.noTasksError()
	}

	return scope.createTaskWorkflow(hw, tasks, origin, scope.provisioningWorkflow())
}

// noTasksError returns ErrNoTasksFound, with why the Template of a machine or cluster written
// through v1beta1 was not translated to tasks, when that is why there are none.
func (scope *machineReconcileScope) noTasksError() error {
	for _, obj := range []struct {
		kind        string
		annotations map[string]string
	}{
		{sourceMachine, scope.tinkerbellMachine.Annotations},
		{sourceCluster, scope.tinkerbellCluster.Annotations},
	} {
		if reason := obj.annotations[infrastructurev1.AnnotationNotTranslated]; reason != "" {
			return fmt.Errorf("%w; the %s was written through v1beta1 and its %s", ErrNoTasksFound, obj.kind, reason)
		}
	}

	return ErrNoTasksFound
}

// machineBootOptions returns the machine's spec.bootOptions as the boot options of its first
// tasks entry: netboot is allowed on the Hardware while that Task runs, and the boot mode is
// carried out when hw has a BMC to do it through. The ISO URL gets the Hardware's MAC address
// before its file name, which is how Smee knows whose ISO it serves.
func (scope *machineReconcileScope) machineBootOptions(hw *tinkv2.Hardware) (*infrastructurev1.TaskBootOptions, error) {
	opts := scope.tinkerbellMachine.Spec.BootOptions
	out := &infrastructurev1.TaskBootOptions{ToggleNetboot: true}

	if !hasBMC(hw) {
		return out, nil
	}

	switch opts.BootMode {
	case infrastructurev1.BootModeNetboot:
		out.BootMode = infrastructurev1.BootModeNetboot
	case infrastructurev1.BootModeIsoboot:
		if opts.ISOURL == "" {
			return nil, errISOBootURLRequired
		}

		u, err := url.Parse(opts.ISOURL)
		if err != nil {
			return nil, fmt.Errorf("boot option isoURL is not parse-able: %w", err)
		}

		urlPath, file := path.Split(u.Path)
		u.Path = path.Join(urlPath, strings.Replace(hardwareLookupID(hw), ":", "-", 5), file)

		out.BootMode = infrastructurev1.BootModeIsoboot
		out.ISOURL = u.String()
	case infrastructurev1.BootModeCustomboot:
		out.BootMode = infrastructurev1.BootModeCustomboot
		out.Customboot = opts.Customboot
	}

	return out, nil
}

// removeWorkflow makes sure workflow for TinkerbellMachine has been cleaned up.
func (scope *machineReconcileScope) removeWorkflow() error {
	namespacedName := types.NamespacedName{
		Name:      scope.tinkerbellMachine.Name,
		Namespace: scope.tinkerbellNamespace(),
	}

	workflow := &tinkv2.Workflow{}

	err := scope.tinkerbellClient.Get(scope.ctx, namespacedName, workflow)
	if err != nil {
		if apierrors.IsNotFound(err) {
			scope.log.Info("Workflow already removed", "name", namespacedName)

			return nil
		}

		return fmt.Errorf("checking if workflow exists: %w", err)
	}

	scope.log.Info("Removing Workflow", "name", namespacedName)

	if err := scope.tinkerbellClient.Delete(scope.ctx, workflow); err != nil {
		return fmt.Errorf("ensuring workflow has been removed: %w", err)
	}

	return nil
}

// machineWorkerKey is the name the machine's Hardware identifier has in the Workflow's data.
const machineWorkerKey = "device_1"

// workflowTemplateData is the substitution data made available to the Workflow's Tasks.
//
// Only the hardware identifier is supplied. Anything else a Task needs, such as which
// operating system image to write, belongs on the Hardware object, which the Workflow
// controller exposes to templates in full. The infrastructure provider stays agnostic to it.
func (scope *machineReconcileScope) workflowTemplateData(hw *tinkv2.Hardware) map[string]string {
	return map[string]string{machineWorkerKey: hardwareLookupID(hw)}
}
