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

package webhooks //nolint:testpackage

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/validation/field"
)

func TestValidateLabelSyncPrefixes(t *testing.T) {
	t.Parallel()

	for prefix, wantValid := range map[string]bool{
		"example.com/":             true,
		"topology.kubernetes.io/":  true,
		"kubernetes.io/":           false,
		"node.kubernetes.io/":      false,
		"node-role.kubernetes.io/": false,
		"k8s.io/":                  false,
		"sub.k8s.io/":              false,
		"capt.tinkerbell.org/":     false,
		"v1alpha1.tinkerbell.org/": false,
		"":                         false,
	} {
		errs := validateLabelSyncPrefixes(field.NewPath("spec", "nodeLabelSync", "prefixes"), []string{prefix})
		if (len(errs) == 0) != wantValid {
			t.Errorf("prefix %q: valid=%v, want %v (%v)", prefix, len(errs) == 0, wantValid, errs)
		}
	}
}
