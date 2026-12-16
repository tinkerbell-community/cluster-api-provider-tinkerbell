/*
Copyright 2026 The Tinkerbell Authors.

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

package main

import (
	"fmt"
	"strings"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
)

// crd renders a CRD with the given labels that serves the given versions.
func crd(name string, labels map[string]string, versions ...string) string {
	var out strings.Builder

	fmt.Fprintf(&out, "---\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: %s\n  labels:\n", name)

	for key, value := range labels {
		fmt.Fprintf(&out, "    %s: %q\n", key, value)
	}

	out.WriteString("spec:\n  versions:\n")

	for _, version := range versions {
		fmt.Fprintf(&out, "  - name: %s\n    served: true\n", version)
	}

	return out.String()
}

func Test_Verify(t *testing.T) {
	t.Parallel()

	const other = "---\napiVersion: v1\nkind: Namespace\nmetadata:\n  name: capt-system\n"

	for name, tc := range map[string]struct {
		manifests string
		problems  []string
		wantErr   bool
	}{
		"labels that name served versions pass": {
			manifests: other +
				crd("both", map[string]string{"cluster.x-k8s.io/v1beta1": "v1beta1", "cluster.x-k8s.io/v1beta2": "v1beta2"}, "v1beta1", "v1beta2") +
				crd("one", map[string]string{"cluster.x-k8s.io/v1beta2": "v1beta2", "cluster.x-k8s.io/provider": "infrastructure-tinkerbell"}, "v1beta2"),
		},
		"a label naming a version the CRD does not serve is a problem": {
			manifests: crd("one", map[string]string{"cluster.x-k8s.io/v1beta1": "v1beta1", "cluster.x-k8s.io/v1beta2": "v1beta2"}, "v1beta2"),
			problems:  []string{`one: label cluster.x-k8s.io/v1beta1 names version "v1beta1", which the CRD does not serve (it serves v1beta2)`},
		},
		"every version of a list is checked": {
			manifests: crd("one", map[string]string{"cluster.x-k8s.io/v1beta2": "v1beta2_v1beta3"}, "v1beta2"),
			problems:  []string{`one: label cluster.x-k8s.io/v1beta2 names version "v1beta3", which the CRD does not serve (it serves v1beta2)`},
		},
		"a CRD without the current contract is a problem": {
			manifests: crd("one", map[string]string{"cluster.x-k8s.io/provider": "infrastructure-tinkerbell"}, "v1beta2"),
			problems:  []string{"one: no cluster.x-k8s.io/v1beta2 label"},
		},
		"manifests without a CRD are an error": {
			manifests: other,
			wantErr:   true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := NewWithT(t)

			problems, err := verify(strings.NewReader(tc.manifests))
			if tc.wantErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(problems).To(Equal(tc.problems))
		})
	}
}
