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
	"cmp"
	"fmt"
	"strings"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// workflowOutcome is where a Workflow is, as its Succeeded condition says.
type workflowOutcome int

const (
	// workflowWaiting: the Workflow has not started running Actions (no condition yet, or
	// Unknown for any reason but Running).
	workflowWaiting workflowOutcome = iota
	// workflowRunning: the condition is Unknown with reason Running.
	workflowRunning
	// workflowSucceeded: the condition is True.
	workflowSucceeded
	// workflowFailed: the condition is False for any reason but TimedOut.
	workflowFailed
	// workflowTimedOut: the condition is False with reason TimedOut.
	workflowTimedOut
)

// outcomeOf returns where wf is. The Succeeded condition summarizes a Workflow: absent or Unknown
// while it has not finished, True when every Workflow task succeeded, False when one failed or,
// with reason TimedOut, timed out.
func outcomeOf(wf *tinkv2.Workflow) workflowOutcome {
	c := apimeta.FindStatusCondition(wf.Status.Conditions, tinkv2.WorkflowConditionSucceeded)

	switch {
	case c == nil:
		return workflowWaiting
	case c.Status == metav1.ConditionTrue:
		return workflowSucceeded
	case c.Status == metav1.ConditionFalse && c.Reason == tinkv2.ReasonTimedOut:
		return workflowTimedOut
	case c.Status == metav1.ConditionFalse:
		return workflowFailed
	case c.Reason == tinkv2.ReasonRunning:
		return workflowRunning
	default:
		return workflowWaiting
	}
}

// currentStep returns the Workflow task wf is at, the last one that left Pending, and the last of
// its Actions that left Pending. Either is nil when there is none.
func currentStep(wf *tinkv2.Workflow) (*tinkv2.WorkflowTaskStatus, *tinkv2.ActionStatus) {
	var task *tinkv2.WorkflowTaskStatus

	for i := range wf.Status.Tasks {
		if t := &wf.Status.Tasks[i]; t.State != "" && t.State != tinkv2.WorkflowTaskStatePending {
			task = t
		}
	}

	if task == nil {
		return nil, nil
	}

	var action *tinkv2.ActionStatus

	for i := range task.Actions {
		if a := &task.Actions[i]; a.State != "" && a.State != tinkv2.ActionStatePending {
			action = a
		}
	}

	return task, action
}

// workflowStatusMessage describes where wf is: its current task and action, and their message,
// such as why it failed.
func workflowStatusMessage(wf *tinkv2.Workflow) string {
	task, action := currentStep(wf)

	var parts []string

	if task != nil {
		parts = append(parts, fmt.Sprintf("task %q", task.Name))
	}

	if action != nil {
		parts = append(parts, fmt.Sprintf("action %q", action.Name))
	}

	msg := strings.Join(parts, ", ")

	var detail string

	if action != nil {
		detail = action.Message
	}

	if task != nil {
		detail = cmp.Or(detail, task.Message)
	}

	if c := apimeta.FindStatusCondition(wf.Status.Conditions, tinkv2.WorkflowConditionSucceeded); c != nil && c.Status == metav1.ConditionFalse {
		detail = cmp.Or(detail, c.Message)
	}

	if detail != "" {
		if msg != "" {
			msg += ": "
		}

		msg += detail
	}

	return msg
}

// actionsSucceeded reports whether every Action of wf succeeded, so that its failure came after
// them, in a task's boot operations after its Actions (such as ejecting an ISO). A task that
// lists no Actions and did not succeed, for one that failed to render or boot, means they did not.
func actionsSucceeded(wf *tinkv2.Workflow) bool {
	actions := 0

	for _, task := range wf.Status.Tasks {
		if len(task.Actions) == 0 && task.State != tinkv2.WorkflowTaskStateSucceeded {
			return false
		}

		for _, action := range task.Actions {
			if action.State != tinkv2.ActionStateSucceeded {
				return false
			}

			actions++
		}
	}

	return actions > 0
}
