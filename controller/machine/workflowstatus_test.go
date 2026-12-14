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

package machine

import (
	"testing"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// statusFor returns a Workflow status whose Succeeded condition puts the Workflow at outcome.
func statusFor(outcome workflowOutcome) tinkv2.WorkflowStatus {
	condition := func(status metav1.ConditionStatus, reason string) []metav1.Condition {
		return []metav1.Condition{{Type: tinkv2.WorkflowConditionSucceeded, Status: status, Reason: reason}}
	}

	switch outcome {
	case workflowRunning:
		return tinkv2.WorkflowStatus{StartTime: &metav1.Time{}, Conditions: condition(metav1.ConditionUnknown, tinkv2.ReasonRunning)}
	case workflowSucceeded:
		return tinkv2.WorkflowStatus{StartTime: &metav1.Time{}, Conditions: condition(metav1.ConditionTrue, tinkv2.ReasonSucceeded)}
	case workflowFailed:
		return tinkv2.WorkflowStatus{StartTime: &metav1.Time{}, Conditions: condition(metav1.ConditionFalse, tinkv2.ReasonActionFailed)}
	case workflowTimedOut:
		return tinkv2.WorkflowStatus{StartTime: &metav1.Time{}, Conditions: condition(metav1.ConditionFalse, tinkv2.ReasonTimedOut)}
	default:
		return tinkv2.WorkflowStatus{Conditions: condition(metav1.ConditionUnknown, tinkv2.ReasonPending)}
	}
}

// withAction adds an Action in state, with message, to the Workflow task named task of status,
// adding the task when it has none, and gives the task the state its Actions put it in.
func withAction(status tinkv2.WorkflowStatus, task, action string, state tinkv2.ActionState, message string) tinkv2.WorkflowStatus {
	i := -1

	for j := range status.Tasks {
		if status.Tasks[j].Name == task {
			i = j
		}
	}

	if i < 0 {
		status.Tasks = append(status.Tasks, tinkv2.WorkflowTaskStatus{Name: task})
		i = len(status.Tasks) - 1
	}

	t := &status.Tasks[i]
	t.Actions = append(t.Actions, tinkv2.ActionStatus{Action: tinkv2.Action{Name: action}, State: state, Message: message})

	// A failed or running Action puts its task in the same state; others leave it running.
	t.State = map[tinkv2.ActionState]tinkv2.WorkflowTaskState{
		tinkv2.ActionStateFailed:  tinkv2.WorkflowTaskStateFailed,
		tinkv2.ActionStateRunning: tinkv2.WorkflowTaskStateRunning,
	}[state]
	if t.State == "" {
		t.State = tinkv2.WorkflowTaskStateRunning
	}

	return status
}

func Test_outcomeOf(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		conditions []metav1.Condition
		want       workflowOutcome
	}{
		"no condition": {want: workflowWaiting},
		"pending":      {conditions: statusFor(workflowWaiting).Conditions, want: workflowWaiting},
		"disabled": {
			conditions: []metav1.Condition{{Type: tinkv2.WorkflowConditionSucceeded, Status: metav1.ConditionUnknown, Reason: tinkv2.ReasonDisabled}},
			want:       workflowWaiting,
		},
		"running":   {conditions: statusFor(workflowRunning).Conditions, want: workflowRunning},
		"succeeded": {conditions: statusFor(workflowSucceeded).Conditions, want: workflowSucceeded},
		"failed":    {conditions: statusFor(workflowFailed).Conditions, want: workflowFailed},
		"boot failed": {
			conditions: []metav1.Condition{{Type: tinkv2.WorkflowConditionSucceeded, Status: metav1.ConditionFalse, Reason: tinkv2.ReasonBootFailed}},
			want:       workflowFailed,
		},
		"timed out": {conditions: statusFor(workflowTimedOut).Conditions, want: workflowTimedOut},
		"another condition only": {
			conditions: []metav1.Condition{{Type: tinkv2.Queued, Status: metav1.ConditionTrue, Reason: tinkv2.QueuedReasonWaitingForWorkflow}},
			want:       workflowWaiting,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			wf := &tinkv2.Workflow{Status: tinkv2.WorkflowStatus{Conditions: tc.conditions}}
			if got := outcomeOf(wf); got != tc.want {
				t.Errorf("outcomeOf() = %v, want %v", got, tc.want)
			}
		})
	}
}

func Test_workflowStatusMessage(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		status tinkv2.WorkflowStatus
		want   string
	}{
		"nothing started": {status: statusFor(workflowWaiting), want: ""},
		"the action that failed, not the pending one after it": {
			status: withAction(withAction(withAction(statusFor(workflowFailed),
				"install", "stream", tinkv2.ActionStateSucceeded, ""),
				"install", "image2disk", tinkv2.ActionStateFailed, "disk not found"),
				"install", "kexec", tinkv2.ActionStatePending, ""),
			want: `task "install", action "image2disk": disk not found`,
		},
		"the task's message when its boot failed": {
			status: func() tinkv2.WorkflowStatus {
				s := statusFor(workflowFailed)
				s.Tasks = []tinkv2.WorkflowTaskStatus{{Name: "install", State: tinkv2.WorkflowTaskStateFailed, Message: "power on: BMC unreachable"}}

				return s
			}(),
			want: `task "install": power on: BMC unreachable`,
		},
		"the condition's message when nothing else has one": {
			status: func() tinkv2.WorkflowStatus {
				s := statusFor(workflowTimedOut)
				s.Conditions[0].Message = "the Workflow ran longer than 3600s"

				return s
			}(),
			want: "the Workflow ran longer than 3600s",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := workflowStatusMessage(&tinkv2.Workflow{Status: tc.status}); got != tc.want {
				t.Errorf("workflowStatusMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}

func Test_actionsSucceeded(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		status tinkv2.WorkflowStatus
		want   bool
	}{
		"no tasks": {status: statusFor(workflowFailed), want: false},
		"an action failed": {
			status: withAction(withAction(statusFor(workflowFailed),
				"install", "image2disk", tinkv2.ActionStateSucceeded, ""),
				"install", "kexec", tinkv2.ActionStateFailed, ""),
			want: false,
		},
		"every action succeeded, the task failed after them": {
			status: func() tinkv2.WorkflowStatus {
				s := withAction(withAction(statusFor(workflowFailed),
					"install", "image2disk", tinkv2.ActionStateSucceeded, ""),
					"install", "kexec", tinkv2.ActionStateSucceeded, "")
				s.Tasks[0].State = tinkv2.WorkflowTaskStateFailed

				return s
			}(),
			want: true,
		},
		"a later task failed before listing actions": {
			status: func() tinkv2.WorkflowStatus {
				s := withAction(statusFor(workflowFailed), "install", "image2disk", tinkv2.ActionStateSucceeded, "")
				s.Tasks = append(s.Tasks, tinkv2.WorkflowTaskStatus{Name: "configure", State: tinkv2.WorkflowTaskStateFailed})

				return s
			}(),
			want: false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := actionsSucceeded(&tinkv2.Workflow{Status: tc.status}); got != tc.want {
				t.Errorf("actionsSucceeded() = %v, want %v", got, tc.want)
			}
		})
	}
}
