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

package v1beta2

const (
	// AnnotationV1Beta1 is set on an object written through v1beta1 to the v1beta1 data it has no
	// field for, such as the Tinkerbell v1alpha1 Template its tasks were converted from, so that
	// the object reads back through v1beta1 as it was written. It belongs to the conversion: do
	// not edit it.
	AnnotationV1Beta1 = "conversion.infrastructure.cluster.x-k8s.io/v1beta1"

	// AnnotationTemplateRef is set on a TinkerbellCluster written through v1beta1 with a
	// templateOverrideRef, to the Tinkerbell v1alpha1 Template it names: <name>, or
	// <namespace>/<name>. v1beta2 has no field for a Template. Machines of the cluster that have
	// no tasks of their own run the Tasks Tinkerbell translated that Template to, which are
	// Tinkerbell v1alpha2 objects; CAPT never reads the Template. The cluster's own tasks win
	// over it.
	AnnotationTemplateRef = "infrastructure.cluster.x-k8s.io/v1beta1-template-ref"

	// AnnotationNotTranslated is set on an object written through v1beta1 whose Tinkerbell
	// v1alpha1 Template has no v1alpha2 form, to the reason why, such as a Template whose
	// structure depends on templating. Such an object has no tasks, and the validating webhooks
	// reject the write that makes it so.
	AnnotationNotTranslated = "infrastructure.cluster.x-k8s.io/v1alpha2-translation"
)

// Hub marks TinkerbellCluster as the hub (storage) version for conversion.
func (*TinkerbellCluster) Hub() {}

// Hub marks TinkerbellClusterList as the hub (storage) version for conversion.
func (*TinkerbellClusterList) Hub() {}

// Hub marks TinkerbellMachine as the hub (storage) version for conversion.
func (*TinkerbellMachine) Hub() {}

// Hub marks TinkerbellMachineList as the hub (storage) version for conversion.
func (*TinkerbellMachineList) Hub() {}

// Hub marks TinkerbellMachineTemplate as the hub (storage) version for conversion.
func (*TinkerbellMachineTemplate) Hub() {}

// Hub marks TinkerbellMachineTemplateList as the hub (storage) version for conversion.
func (*TinkerbellMachineTemplateList) Hub() {}
