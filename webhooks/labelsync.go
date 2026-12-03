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

package webhooks

import (
	"k8s.io/apimachinery/pkg/util/validation/field"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/nodelabels"
)

// validateNodeLabelSync checks the label prefixes a cluster copies from Hardware to Nodes.
func validateNodeLabelSync(path *field.Path, sync *infrastructurev1.NodeLabelSync) field.ErrorList {
	if sync == nil {
		return nil
	}

	return validateLabelSyncPrefixes(path.Child("prefixes"), sync.Prefixes)
}

// validateLabelSyncPrefixes refuses empty prefixes and prefixes in the Kubernetes or CAPT label
// domains, except topology.kubernetes.io.
func validateLabelSyncPrefixes(path *field.Path, prefixes []string) field.ErrorList {
	var errs field.ErrorList

	for i, prefix := range prefixes {
		switch {
		case prefix == "":
			errs = append(errs, field.Required(path.Index(i), "a prefix must not be empty: it would copy every label"))
		case nodelabels.ReservedPrefix(prefix):
			errs = append(errs, field.Invalid(path.Index(i), prefix,
				"labels in the kubernetes.io, k8s.io and CAPT domains are not copied to Nodes; topology.kubernetes.io/ is the exception"))
		}
	}

	return errs
}
