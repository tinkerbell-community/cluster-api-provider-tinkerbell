package remediation

import (
	"encoding/json"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// ProgressAnnotation keeps a copy of a remediation's progress in its metadata. clusterctl move
// recreates the remediation under a new UID and never restores status; from this copy the moved
// remediation follows the same Jobs, still removes the taint it added, and does not power cycle a
// machine again that it is already waiting on. A remediation the MachineHealthCheck creates for a
// new episode has none, so it starts afresh.
const ProgressAnnotation = "capt.tinkerbell.org/remediation-progress"

// progress is the part of a remediation's status needed to carry on after a move, and the key its
// Jobs are named with.
type progress struct {
	Key                    string       `json:"key"`
	Phase                  string       `json:"phase,omitempty"`
	Message                string       `json:"message,omitempty"`
	RetryCount             int32        `json:"retryCount,omitempty"`
	LastRemediated         *metav1.Time `json:"lastRemediated,omitempty"`
	OutOfServiceTaintAdded bool         `json:"outOfServiceTaintAdded,omitempty"`
}

// savedProgress returns the progress recorded on rem, if any.
func savedProgress(rem *infrastructurev1.TinkerbellRemediation) (progress, bool) {
	raw, ok := rem.GetAnnotations()[ProgressAnnotation]
	if !ok {
		return progress{}, false
	}

	var p progress
	if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Key == "" {
		return progress{}, false
	}

	return p, true
}

// jobKey is the key rem's Jobs are named with: the one recorded before a move, or the start of
// rem's UID.
func jobKey(rem *infrastructurev1.TinkerbellRemediation) string {
	if p, ok := savedProgress(rem); ok {
		return p.Key
	}

	return uidPrefix(rem)
}

// restoreProgress fills in the status of a remediation that lost it in a move.
func restoreProgress(rem *infrastructurev1.TinkerbellRemediation) {
	if rem.Status.Phase != "" {
		return
	}

	p, ok := savedProgress(rem)
	if !ok || p.Phase == "" {
		return
	}

	rem.Status.Phase = p.Phase
	rem.Status.Message = p.Message
	rem.Status.RetryCount = p.RetryCount
	rem.Status.LastRemediated = p.LastRemediated
	rem.Status.OutOfServiceTaintAdded = p.OutOfServiceTaintAdded
}

// recordProgress copies rem's progress into ProgressAnnotation.
func recordProgress(rem *infrastructurev1.TinkerbellRemediation) {
	raw, err := json.Marshal(progress{
		Key:                    jobKey(rem),
		Phase:                  rem.Status.Phase,
		Message:                rem.Status.Message,
		RetryCount:             rem.Status.RetryCount,
		LastRemediated:         rem.Status.LastRemediated,
		OutOfServiceTaintAdded: rem.Status.OutOfServiceTaintAdded,
	})
	if err != nil {
		return
	}

	annotations := rem.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}

	annotations[ProgressAnnotation] = string(raw)
	rem.SetAnnotations(annotations)
}
