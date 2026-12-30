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

package webhooks

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// validateSource checks what a machine or cluster spec at path provisions from: tasks whose
// entries each set exactly one of taskRef and taskInline under a unique name, with no references
// in an inline Task. The CRD's CEL rules say the same; the webhook also sees a v1beta1 write,
// whose tasks the conversion makes from a Tinkerbell v1alpha1 Template.
func validateSource(path *field.Path, tasks []infrastructurev1.MachineTask) field.ErrorList {
	var errs field.ErrorList

	seen := make(map[string]bool, len(tasks))

	for i, task := range tasks {
		entry := path.Child("tasks").Index(i)

		errs = append(errs, validateTask(entry, task)...)

		if seen[task.Name] {
			errs = append(errs, field.Duplicate(entry.Child("name"), task.Name))
		}

		seen[task.Name] = true
	}

	return errs
}

// validateTranslation rejects the write that leaves obj, written through v1beta1, with a
// Tinkerbell v1alpha1 Template that has no v1alpha2 form: the conversion gave it no tasks and
// recorded why in infrastructurev1.AnnotationNotTranslated. was is what notTranslated says of
// the object before an update, "" on create. An object that was already so is let through: it is
// stored, and refusing its writes would also refuse the ones that remove a finalizer.
func validateTranslation(path *field.Path, obj metav1.Object, was string) field.ErrorList {
	reason := notTranslated(obj)
	if reason == "" || reason == was {
		return nil
	}

	return field.ErrorList{field.Forbidden(path.Child("templateOverride"),
		reason+"; write the object through v1beta2 with tasks")}
}

// notTranslated returns why the Tinkerbell v1alpha1 Template of obj, written through v1beta1,
// was not translated to tasks, or "".
func notTranslated(obj metav1.Object) string {
	return obj.GetAnnotations()[infrastructurev1.AnnotationNotTranslated]
}

// translationWarnings warns about what a v1beta1 write of obj leaves to be done by hand.
func translationWarnings(obj metav1.Object) admission.Warnings {
	var warnings admission.Warnings

	if reason := notTranslated(obj); reason != "" {
		warnings = append(warnings, reason+"; machines get no tasks from it until it is written through v1beta2 with tasks")
	}

	if ref := obj.GetAnnotations()[infrastructurev1.AnnotationTemplateRef]; ref != "" {
		warnings = append(warnings, fmt.Sprintf("templateOverrideRef is deprecated: machines run the Tasks Tinkerbell translated "+
			"Template %q to; name those Tasks in spec.tasks through v1beta2", ref))
	}

	return warnings
}

// validateTask checks one tasks entry at path: exactly one of taskRef and taskInline, a named
// taskRef, and no references in an inline Task.
func validateTask(path *field.Path, task infrastructurev1.MachineTask) field.ErrorList {
	var errs field.ErrorList

	if (task.TaskRef != nil) == (task.TaskInline != nil) {
		errs = append(errs, field.Invalid(path, task.Name, "exactly one of taskRef and taskInline must be set"))
	}

	if task.TaskRef != nil && task.TaskRef.Name == "" {
		errs = append(errs, field.Required(path.Child("taskRef", "name"), "a taskRef names the Task it runs"))
	}

	// A Task's references read other objects with the access Tinkerbell's Policy gives
	// Tasks; CAPT does not create them for whoever can write a machine.
	if task.TaskInline != nil && len(task.TaskInline.References) > 0 {
		errs = append(errs, field.Forbidden(path.Child("taskInline", "references"),
			"taskInline cannot set references; reference a Task you manage with taskRef instead"))
	}

	return errs
}

// validateDeprovision checks the deprovision Tasks at path like tasks entries.
func validateDeprovision(path *field.Path, deprovision *infrastructurev1.Deprovision) field.ErrorList {
	if deprovision == nil {
		return nil
	}

	var errs field.ErrorList

	for i, task := range deprovision.Tasks {
		errs = append(errs, validateTask(path.Child("tasks").Index(i), task)...)
	}

	return errs
}
