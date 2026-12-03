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
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/nodelabels"
)

// SyncedLabelsAnnotation lists, comma separated, the Node labels CAPT copied from the machine's
// Hardware. Only those are ever removed again, so labels set on the Node by anyone else stay.
const SyncedLabelsAnnotation = "capt.tinkerbell.org/synced-labels"

// reconcileNodeLabels copies the labels of hw that the cluster's nodeLabelSync selects to the
// machine's Node. A workload cluster that cannot be reached, or a Node that does not exist yet,
// is not an error: the next resync tries again.
func (scope *machineReconcileScope) reconcileNodeLabels(hw *tinkv2.Hardware) {
	if scope.clusterCache == nil || scope.machine == nil || scope.tinkerbellCluster == nil ||
		scope.tinkerbellCluster.Spec.NodeLabelSync == nil || scope.machine.Status.NodeRef.Name == "" {
		return
	}

	key := client.ObjectKey{Namespace: scope.machine.Namespace, Name: scope.machine.Spec.ClusterName}

	workload, err := scope.clusterCache.GetClient(scope.ctx, key)
	if err != nil {
		if !errors.Is(err, clustercache.ErrClusterNotConnected) {
			scope.log.Error(err, "getting a client for the workload cluster to sync Node labels")
		}

		scope.requeue(time.Minute)

		return
	}

	if err := syncNodeLabels(scope.ctx, workload, scope.machine.Status.NodeRef.Name, hw.Labels,
		scope.tinkerbellCluster.Spec.NodeLabelSync.Prefixes); err != nil {
		scope.warnf("NodeLabelSyncFailed", "copying Hardware labels to Node %s: %v", scope.machine.Status.NodeRef.Name, err)
	}
}

// syncNodeLabels sets on the Node every label of hwLabels whose key starts with one of prefixes,
// and removes the labels it copied before that hwLabels no longer has. Reserved keys (see
// nodelabels.Reserved) are never copied. Nothing is written when the Node is already in sync.
func syncNodeLabels(ctx context.Context, c client.Client, nodeName string, hwLabels map[string]string, prefixes []string) error {
	node := &corev1.Node{}
	if err := c.Get(ctx, client.ObjectKey{Name: nodeName}, node); err != nil {
		return fmt.Errorf("getting Node: %w", err)
	}

	desired := copiedLabels(hwLabels, prefixes)
	base := node.DeepCopy()

	labels, annotations := syncedNodeMetadata(node, desired)
	if maps.Equal(labels, base.Labels) && maps.Equal(annotations, base.Annotations) {
		return nil
	}

	node.Labels = labels
	node.Annotations = annotations

	if err := c.Patch(ctx, node, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching Node labels: %w", err)
	}

	return nil
}

// copiedLabels returns the labels of hwLabels that prefixes select, reserved keys excepted.
func copiedLabels(hwLabels map[string]string, prefixes []string) map[string]string {
	desired := map[string]string{}

	for key, value := range hwLabels {
		if !nodelabels.Reserved(key) && slices.ContainsFunc(prefixes, func(p string) bool { return p != "" && strings.HasPrefix(key, p) }) {
			desired[key] = value
		}
	}

	return desired
}

// syncedNodeMetadata returns node's labels and annotations with desired copied in. A label the
// Node already has that CAPT did not copy is left as it is: CAPT neither overwrites nor records
// it, so it never removes it either. The labels CAPT copied before and desired no longer has are
// removed, and the record of copied keys is updated.
func syncedNodeMetadata(node *corev1.Node, desired map[string]string) (labels, annotations map[string]string) {
	labels = maps.Clone(node.Labels)
	if labels == nil {
		labels = map[string]string{}
	}

	recorded := map[string]bool{}
	for _, key := range syncedLabels(node) {
		recorded[key] = true
	}

	applied := map[string]string{}

	for key, value := range desired {
		if _, someoneElses := labels[key]; recorded[key] || !someoneElses {
			applied[key] = value
		}
	}

	for key := range recorded {
		if _, keep := applied[key]; !keep {
			delete(labels, key)
		}
	}

	maps.Copy(labels, applied)

	desired = applied

	annotations = maps.Clone(node.Annotations)
	if annotations == nil {
		annotations = map[string]string{}
	}

	if len(desired) == 0 {
		delete(annotations, SyncedLabelsAnnotation)
	} else {
		annotations[SyncedLabelsAnnotation] = strings.Join(slices.Sorted(maps.Keys(desired)), ",")
	}

	return labels, annotations
}

// syncedLabels returns the label keys CAPT copied to node before.
func syncedLabels(node *corev1.Node) []string {
	value := node.Annotations[SyncedLabelsAnnotation]
	if value == "" {
		return nil
	}

	return strings.Split(value, ",")
}
