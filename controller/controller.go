// Package controller provides the controller-runtime scheme for Tinkerbell and BMC resources.
package controller

import (
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

//nolint:gochecknoglobals
var (
	// SchemeBuilderTinkerbell adds the tinkerbell.org kinds CAPT uses to a scheme: the v1alpha2
	// kinds (Hardware, Workflow, Task) and the v1alpha1 Template.
	SchemeBuilderTinkerbell = runtime.NewSchemeBuilder(tinkv2.AddToScheme, addTinkerbellV1Alpha1)

	// AddToSchemeTinkerbell adds the tinkerbell.org kinds CAPT uses to the given scheme.
	AddToSchemeTinkerbell = SchemeBuilderTinkerbell.AddToScheme

	// SchemeBuilderBMC adds the bmc.tinkerbell.org/v1alpha2 kinds to a scheme.
	SchemeBuilderBMC = runtime.NewSchemeBuilder(rufiov2.AddToScheme)

	// AddToSchemeBMC adds the bmc.tinkerbell.org kinds CAPT uses to the given scheme.
	AddToSchemeBMC = SchemeBuilderBMC.AddToScheme
)

// addTinkerbellV1Alpha1 registers the one deprecated tinkerbell.org/v1alpha1 kind CAPT still
// uses: the Template, which templateRef and the template override annotation name, and which
// CAPT creates for a Workflow whose template has no v1alpha2 translation.
func addTinkerbellV1Alpha1(s *runtime.Scheme) error {
	s.AddKnownTypes(tinkv1.GroupVersion, &tinkv1.Template{}, &tinkv1.TemplateList{})
	metav1.AddToGroupVersion(s, tinkv1.GroupVersion)

	return nil
}
