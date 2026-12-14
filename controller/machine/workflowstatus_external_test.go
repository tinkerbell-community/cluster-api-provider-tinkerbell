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

package machine_test

import (
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// workflowAt returns a started Workflow status with the Succeeded condition status and reason,
// whose task "install" is at its action "image2disk", in actionState with message.
func workflowAt(status metav1.ConditionStatus, reason string, actionState tinkv2.ActionState, message string) tinkv2.WorkflowStatus {
	taskState := map[tinkv2.ActionState]tinkv2.WorkflowTaskState{
		tinkv2.ActionStateRunning:   tinkv2.WorkflowTaskStateRunning,
		tinkv2.ActionStateFailed:    tinkv2.WorkflowTaskStateFailed,
		tinkv2.ActionStateSucceeded: tinkv2.WorkflowTaskStateSucceeded,
	}[actionState]

	return tinkv2.WorkflowStatus{
		StartTime:  &metav1.Time{},
		Conditions: []metav1.Condition{{Type: tinkv2.WorkflowConditionSucceeded, Status: status, Reason: reason}},
		Tasks: []tinkv2.WorkflowTaskStatus{{
			Name:    "install",
			State:   taskState,
			Actions: []tinkv2.ActionStatus{{Action: tinkv2.Action{Name: "image2disk"}, State: actionState, Message: message}},
		}},
	}
}
