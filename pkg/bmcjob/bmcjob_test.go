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

package bmcjob_test

import (
	"testing"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	"k8s.io/apimachinery/pkg/types"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/bmcjob"
)

func TestNewReferencesTheHardware(t *testing.T) {
	t.Parallel()

	job := bmcjob.New("j", "ns", types.NamespacedName{Name: "hw", Namespace: "hw-ns"},
		bmcjob.Power(rufiov2.PowerActionHardOff), bmcjob.Power(rufiov2.PowerActionOn))

	if job.Name != "j" || job.Namespace != "ns" {
		t.Errorf("job is %s/%s", job.Namespace, job.Name)
	}

	if job.Spec.HardwareRef == nil || job.Spec.HardwareRef.Name != "hw" || job.Spec.HardwareRef.Namespace != "hw-ns" {
		t.Errorf("hardwareRef is %+v", job.Spec.HardwareRef)
	}

	if len(job.Spec.Operations) != 2 || *job.Spec.Operations[0].PowerAction != rufiov2.PowerActionHardOff ||
		*job.Spec.Operations[1].PowerAction != rufiov2.PowerActionOn {
		t.Errorf("operations are %+v", job.Spec.Operations)
	}
}

func TestCompleted(t *testing.T) {
	t.Parallel()

	withCondition := func(c rufiov2.ConditionType) *rufiov2.Job {
		return &rufiov2.Job{Status: rufiov2.JobStatus{Conditions: []rufiov2.Condition{{Type: c, Status: rufiov2.ConditionStatusTrue}}}}
	}

	for name, tc := range map[string]struct {
		job          *rufiov2.Job
		done, failed bool
	}{
		"running":   {job: &rufiov2.Job{}},
		"completed": {job: withCondition(rufiov2.ConditionTypeCompleted), done: true},
		"failed":    {job: withCondition(rufiov2.ConditionTypeFailed), done: true, failed: true},
	} {
		done, failed := bmcjob.Completed(tc.job)
		if done != tc.done || failed != tc.failed {
			t.Errorf("%s: Completed = (%v, %v), want (%v, %v)", name, done, failed, tc.done, tc.failed)
		}
	}
}

func TestHasBMC(t *testing.T) {
	t.Parallel()

	if bmcjob.HasBMC(nil) {
		t.Error("nil Hardware has no BMC")
	}

	if bmcjob.HasBMC(&tinkv2.Hardware{}) {
		t.Error("Hardware without spec.bmc has no BMC")
	}

	withBMC := &tinkv2.Hardware{Spec: tinkv2.HardwareSpec{BMC: &tinkv2.BMC{Connection: &rufiov2.Connection{Host: "10.0.0.1"}}}}
	if !bmcjob.HasBMC(withBMC) {
		t.Error("Hardware with a BMC connection has a BMC")
	}
}
