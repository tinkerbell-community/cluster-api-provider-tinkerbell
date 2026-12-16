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

package machine_test

import (
	"os"
	"slices"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// managerRole reads the ClusterRole generated from the kubebuilder markers.
func managerRole(t *testing.T) *rbacv1.ClusterRole {
	t.Helper()

	g := NewWithT(t)

	data, err := os.ReadFile("../../config/rbac/role.yaml")
	g.Expect(err).NotTo(HaveOccurred())

	role := &rbacv1.ClusterRole{}
	g.Expect(yaml.Unmarshal(data, role)).To(Succeed())

	return role
}

// roleAllows reports whether role grants verb on resource in group.
func roleAllows(role *rbacv1.ClusterRole, group, resource, verb string) bool {
	for _, rule := range role.Rules {
		if slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) && slices.Contains(rule.Verbs, verb) {
			return true
		}
	}

	return false
}

// A paused Cluster's machines drop their owner references from every Workflow, Task, Template and
// bmc Job they own, and take them back when it is unpaused. A kind the role does not let the
// manager patch would keep the block-move annotation on the machine for good.
func Test_Manager_role_allows_patching_what_a_move_releases(t *testing.T) {
	t.Parallel()

	role := managerRole(t)

	for _, tc := range []struct{ group, resource string }{
		{"tinkerbell.org", "workflows"},
		{"tinkerbell.org", "tasks"},
		{"tinkerbell.org", "templates"},
		{"bmc.tinkerbell.org", "jobs"},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			t.Parallel()

			NewWithT(t).Expect(roleAllows(role, tc.group, tc.resource, "patch")).To(BeTrue(),
				"the manager role must allow patch on %s.%s", tc.resource, tc.group)
		})
	}
}
