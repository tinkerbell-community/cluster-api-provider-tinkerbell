/*
Copyright 2026 The Tinkerbell Authors.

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

// TinkerbellMachinePool implements webhook interfaces for the TinkerbellMachinePool API type.
//
// The pool's configuration stays mutable: a change replaces the pool's replicas one at a time,
// each replica keeping the configuration it was created with.
type TinkerbellMachinePool struct{}

var _ admission.Validator[*infrastructurev1.TinkerbellMachinePool] = &TinkerbellMachinePool{}

// SetupWebhookWithManager sets up and registers the webhook with the manager.
func (w *TinkerbellMachinePool) SetupWebhookWithManager(mgr ctrl.Manager) error {
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachinePool{}).
		WithValidator(w).
		Complete(); err != nil {
		return fmt.Errorf("setting up TinkerbellMachinePool webhook: %w", err)
	}

	return nil
}

// +kubebuilder:webhook:verbs=create;update,path=/validate-infrastructure-cluster-x-k8s-io-v1beta2-tinkerbellmachinepool,mutating=false,failurePolicy=fail,matchPolicy=Equivalent,groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinepools,versions=v1beta2,name=validation.tinkerbellmachinepool.infrastructure.cluster.x-k8s.io,sideEffects=None,admissionReviewVersions=v1;v1beta1

// ValidateCreate implements admission.Validator.
func (w *TinkerbellMachinePool) ValidateCreate(_ context.Context, obj *infrastructurev1.TinkerbellMachinePool) (admission.Warnings, error) {
	return validateMachinePool(obj)
}

// ValidateUpdate implements admission.Validator.
func (w *TinkerbellMachinePool) ValidateUpdate(_ context.Context, _, newPool *infrastructurev1.TinkerbellMachinePool) (admission.Warnings, error) {
	return validateMachinePool(newPool)
}

// ValidateDelete implements admission.Validator.
func (w *TinkerbellMachinePool) ValidateDelete(_ context.Context, _ *infrastructurev1.TinkerbellMachinePool) (admission.Warnings, error) {
	return nil, nil
}

func validateMachinePool(pool *infrastructurev1.TinkerbellMachinePool) (admission.Warnings, error) {
	path := field.NewPath("spec")
	config := &pool.Spec.TinkerbellMachineConfig

	return deprecationWarnings(path, config.TemplateInline, config.TemplateRef),
		aggregateObjErrors(pool.GroupVersionKind().GroupKind(), pool.Name, validateMachineConfig(path, pool.Namespace, config))
}

// TinkerbellMachinePoolTemplate implements webhook interfaces for the
// TinkerbellMachinePoolTemplate API type.
type TinkerbellMachinePoolTemplate struct{}

var _ admission.Validator[*infrastructurev1.TinkerbellMachinePoolTemplate] = &TinkerbellMachinePoolTemplate{}

// SetupWebhookWithManager sets up and registers the webhook with the manager.
func (w *TinkerbellMachinePoolTemplate) SetupWebhookWithManager(mgr ctrl.Manager) error {
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachinePoolTemplate{}).
		WithValidator(w).
		Complete(); err != nil {
		return fmt.Errorf("setting up TinkerbellMachinePoolTemplate webhook: %w", err)
	}

	return nil
}

// +kubebuilder:webhook:verbs=create;update,path=/validate-infrastructure-cluster-x-k8s-io-v1beta2-tinkerbellmachinepooltemplate,mutating=false,failurePolicy=fail,matchPolicy=Equivalent,groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellmachinepooltemplates,versions=v1beta2,name=validation.tinkerbellmachinepooltemplate.infrastructure.cluster.x-k8s.io,sideEffects=None,admissionReviewVersions=v1;v1beta1

// ValidateCreate implements admission.Validator.
func (w *TinkerbellMachinePoolTemplate) ValidateCreate(_ context.Context, obj *infrastructurev1.TinkerbellMachinePoolTemplate) (admission.Warnings, error) {
	return validateMachinePoolTemplate(obj)
}

// ValidateUpdate implements admission.Validator. See validateTemplateSpecImmutable for what is
// frozen and why topology dry-run requests are exempted.
func (w *TinkerbellMachinePoolTemplate) ValidateUpdate(
	ctx context.Context,
	oldTemplate *infrastructurev1.TinkerbellMachinePoolTemplate,
	newTemplate *infrastructurev1.TinkerbellMachinePoolTemplate,
) (admission.Warnings, error) {
	if err := validateTemplateSpecImmutable(
		ctx, "TinkerbellMachinePoolTemplate", newTemplate,
		oldTemplate.Spec.Template.Spec, newTemplate.Spec.Template.Spec,
	); err != nil {
		return nil, err
	}

	return validateMachinePoolTemplate(newTemplate)
}

// ValidateDelete implements admission.Validator.
func (w *TinkerbellMachinePoolTemplate) ValidateDelete(_ context.Context, _ *infrastructurev1.TinkerbellMachinePoolTemplate) (admission.Warnings, error) {
	return nil, nil
}

func validateMachinePoolTemplate(tmpl *infrastructurev1.TinkerbellMachinePoolTemplate) (admission.Warnings, error) {
	path := field.NewPath("spec", "template", "spec")
	config := &tmpl.Spec.Template.Spec

	return deprecationWarnings(path, config.TemplateInline, config.TemplateRef),
		aggregateObjErrors(tmpl.GroupVersionKind().GroupKind(), tmpl.Name, validateMachineConfig(path, tmpl.Namespace, config))
}
