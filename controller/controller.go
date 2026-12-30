// Package controller provides the controller-runtime scheme for Tinkerbell and BMC resources.
package controller

import (
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	"k8s.io/apimachinery/pkg/runtime"
)

//nolint:gochecknoglobals
var (
	// SchemeBuilderTinkerbell adds the tinkerbell.org kinds CAPT uses to a scheme: the v1alpha2
	// kinds (Hardware, Workflow, Task).
	SchemeBuilderTinkerbell = runtime.NewSchemeBuilder(tinkv2.AddToScheme)

	// AddToSchemeTinkerbell adds the tinkerbell.org kinds CAPT uses to the given scheme.
	AddToSchemeTinkerbell = SchemeBuilderTinkerbell.AddToScheme

	// SchemeBuilderBMC adds the bmc.tinkerbell.org/v1alpha2 kinds to a scheme.
	SchemeBuilderBMC = runtime.NewSchemeBuilder(rufiov2.AddToScheme)

	// AddToSchemeBMC adds the bmc.tinkerbell.org kinds CAPT uses to the given scheme.
	AddToSchemeBMC = SchemeBuilderBMC.AddToScheme
)
