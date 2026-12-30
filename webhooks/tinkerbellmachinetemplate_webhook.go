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

package webhooks

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// TinkerbellMachineTemplate implements webhook interfaces for the TinkerbellMachineTemplate API type.
type TinkerbellMachineTemplate struct{}

var _ admission.Validator[*infrastructurev1.TinkerbellMachineTemplate] = &TinkerbellMachineTemplate{}

// SetupWebhookWithManager sets up and registers the webhook with the manager.
func (w *TinkerbellMachineTemplate) SetupWebhookWithManager(mgr ctrl.Manager) error {
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachineTemplate{}).
		WithValidator(w).
		Complete(); err != nil {
		return fmt.Errorf("setting up TinkerbellMachineTemplate webhook: %w", err)
	}

	return nil
}

// +kubebuilder:webhook:verbs=create;update,path=/validate-infrastructure-cluster-x-k8s-io-v1beta2-tinkerbellmachinetemplate,mutating=false,failurePolicy=fail,matchPolicy=Equivalent,groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinetemplates,versions=v1beta2,name=validation.tinkerbellmachinetemplate.infrastructure.x-k8s.io,sideEffects=None,admissionReviewVersions=v1;v1beta1

// ValidateCreate implements admission.Validator.
// HardwareName and ProviderID are structurally prevented from appearing in templates
// because TinkerbellMachineTemplateResource.Spec uses TinkerbellMachineConfig (which
// does not include those fields) instead of TinkerbellMachineSpec.
func (w *TinkerbellMachineTemplate) ValidateCreate(_ context.Context, obj *infrastructurev1.TinkerbellMachineTemplate) (admission.Warnings, error) {
	return validateMachineTemplateSource(obj, "")
}

// ValidateUpdate implements admission.Validator. See validateTemplateSpecImmutable for what is
// frozen and why topology dry-run requests are exempted.
func (w *TinkerbellMachineTemplate) ValidateUpdate(
	ctx context.Context,
	oldTMT *infrastructurev1.TinkerbellMachineTemplate,
	newTMT *infrastructurev1.TinkerbellMachineTemplate,
) (admission.Warnings, error) {
	if err := validateTemplateSpecImmutable(
		ctx, "TinkerbellMachineTemplate", newTMT,
		oldTMT.Spec.Template.Spec, newTMT.Spec.Template.Spec,
	); err != nil {
		return nil, err
	}

	return validateMachineTemplateSource(newTMT, notTranslated(oldTMT))
}

// validateMachineTemplateSource checks what the machines stamped from tmt provision from, and
// warns about what a write through v1beta1 leaves to be done. was is what notTranslated says of
// the template before an update.
func validateMachineTemplateSource(tmt *infrastructurev1.TinkerbellMachineTemplate, was string) (admission.Warnings, error) {
	path := field.NewPath("spec", "template", "spec")
	spec := tmt.Spec.Template.Spec

	errs := validateSource(path, spec.Tasks)
	errs = append(errs, validateTranslation(path, tmt, was)...)
	errs = append(errs, validateReferences(path, tmt.Namespace, &spec)...)
	errs = append(errs, validateDeprovision(path.Child("deprovision"), spec.Deprovision)...)

	return translationWarnings(tmt), aggregateObjErrors(tmt.GroupVersionKind().GroupKind(), tmt.Name, errs)
}

// ValidateDelete implements admission.Validator.
func (w *TinkerbellMachineTemplate) ValidateDelete(_ context.Context, _ *infrastructurev1.TinkerbellMachineTemplate) (admission.Warnings, error) {
	return nil, nil
}
