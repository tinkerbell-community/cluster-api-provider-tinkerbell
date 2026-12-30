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

// Package bmcjob builds and reads the Rufio Jobs CAPT runs against a Hardware's BMC.
package bmcjob

import (
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// New returns a Job named name that runs operations, in order, against the BMC of the Hardware
// hardware: its spec.bmc or, for Hardware created through v1alpha1, the deprecated bmc Machine
// its bmcRef names (see HasBMC). A Job reads the Hardware in its own namespace, so it is created
// in the Hardware's.
func New(name string, hardware types.NamespacedName, operations ...rufiov2.Operation) *rufiov2.Job {
	return &rufiov2.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: hardware.Namespace,
		},
		Spec: rufiov2.JobSpec{
			HardwareRef: &rufiov2.SimpleReference{Name: hardware.Name},
			Operations:  operations,
		},
	}
}

// Power returns the operation that sets the power state to power.
func Power(power rufiov2.PowerOperation) rufiov2.Operation {
	return rufiov2.Operation{Power: &power}
}

// Completed reports whether Rufio finished job, and whether it failed.
func Completed(job *rufiov2.Job) (done, failed bool) {
	switch {
	case rufiov2.HasConditionStatus(job.Status.Conditions, rufiov2.ConditionTypeFailed, rufiov2.ConditionStatusTrue):
		return true, true
	case rufiov2.HasConditionStatus(job.Status.Conditions, rufiov2.ConditionTypeCompleted, rufiov2.ConditionStatusTrue):
		return true, false
	default:
		return false, false
	}
}

// HasBMC reports whether Rufio can reach hw's BMC from a Job that references hw: hw has its own
// spec.bmc. Hardware created through v1alpha1 with a bmcRef naming a bmc Machine gets one when
// Tinkerbell moves that Machine's connection into it.
func HasBMC(hw *tinkv2.Hardware) bool {
	return hw != nil && hw.Spec.BMC != nil && hw.Spec.BMC.Host != ""
}
