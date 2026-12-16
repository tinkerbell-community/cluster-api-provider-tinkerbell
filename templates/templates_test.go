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

package templates_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	bootstrapv1 "sigs.k8s.io/cluster-api/api/bootstrap/kubeadm/v1beta2"
	controlplanev1 "sigs.k8s.io/cluster-api/api/controlplane/kubeadm/v1beta2"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// variable matches what clusterctl substitutes: ${NAME} and ${NAME:=default}.
var variable = regexp.MustCompile(`\$\{([A-Z_]+)(?::=([^}]*))?\}`)

// values are what a user would set for the variables that have no default.
func values() map[string]string {
	return map[string]string{
		"CLUSTER_NAME":                "capt",
		"KUBERNETES_VERSION":          "v1.37.0",
		"CONTROL_PLANE_MACHINE_COUNT": "1",
		"WORKER_MACHINE_COUNT":        "2",
		"CONTROL_PLANE_VIP":           "192.0.2.10",
	}
}

// templateFiles are the cluster templates published with a release.
func templateFiles(g Gomega) []string {
	files, err := filepath.Glob("cluster-template*.yaml")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(files).NotTo(BeEmpty())

	return files
}

// currentScheme knows the current API version of every kind the templates use, and no older one.
func currentScheme(g Gomega) *runtime.Scheme {
	scheme := runtime.NewScheme()
	g.Expect(clusterv1.AddToScheme(scheme)).To(Succeed())
	g.Expect(bootstrapv1.AddToScheme(scheme)).To(Succeed())
	g.Expect(controlplanev1.AddToScheme(scheme)).To(Succeed())
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed())

	return scheme
}

// render reads a template the way clusterctl generate cluster does, and decodes its objects. An
// object of a version or with a field the current API does not have fails the test.
//
// The objects are returned as the template wrote them, not as their Go types: encoding a typed
// object drops what its type omits, an empty struct for one, and the API server would be sent
// something other than what a user applies.
func render(g Gomega, scheme *runtime.Scheme, file string) []*unstructured.Unstructured {
	data, err := os.ReadFile(file) //nolint:gosec // a test reading the templates next to it
	g.Expect(err).NotTo(HaveOccurred())

	set := values()
	data = variable.ReplaceAllFunc(data, func(match []byte) []byte {
		groups := variable.FindSubmatch(match)

		value, ok := set[string(groups[1])]
		if !ok {
			g.Expect(strings.Contains(string(match), ":=")).To(BeTrue(), "%s: no value for %s", file, match)

			value = string(groups[2])
		}

		return []byte(value)
	})

	var objects []*unstructured.Unstructured

	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))

	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}

		g.Expect(err).NotTo(HaveOccurred())

		meta := &metav1.TypeMeta{}
		g.Expect(yaml.Unmarshal(doc, meta)).To(Succeed())

		gvk := meta.GroupVersionKind()
		g.Expect(scheme.Recognizes(gvk)).To(BeTrue(), "%s: %s is not a current API version", file, gvk)

		typed, err := scheme.New(gvk)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(yaml.UnmarshalStrict(doc, typed)).To(Succeed(), "%s: %s", file, gvk)

		object := &unstructured.Unstructured{}
		g.Expect(yaml.Unmarshal(doc, &object.Object)).To(Succeed())

		object.SetNamespace(metav1.NamespaceDefault)

		objects = append(objects, object)
	}

	g.Expect(objects).NotTo(BeEmpty(), file)

	return objects
}

// Cluster API serves its v1beta1 API only for a limited time, and a template that still uses it
// stops working with the release that removes it.
func Test_Templates_use_the_current_API_versions(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)
	scheme := currentScheme(g)

	for _, file := range templateFiles(g) {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			render(NewWithT(t), scheme, file)
		})
	}
}

// clusterAPICRDs loads the CRDs of Cluster API and its kubeadm providers from the module the
// provider is built against, keeping the storage version only: the others need conversion webhooks.
func clusterAPICRDs(ctx context.Context, g Gomega) []*apiextensionsv1.CustomResourceDefinition {
	out, err := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", "sigs.k8s.io/cluster-api").Output()
	g.Expect(err).NotTo(HaveOccurred())

	module := strings.TrimSpace(string(out))

	var crds []*apiextensionsv1.CustomResourceDefinition

	for _, dir := range []string{"core/config/crd/bases", "bootstrap/kubeadm/config/crd/bases", "controlplane/kubeadm/config/crd/bases"} {
		files, err := filepath.Glob(filepath.Join(module, dir, "*.yaml"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(files).NotTo(BeEmpty(), dir)

		for _, file := range files {
			data, err := os.ReadFile(file) //nolint:gosec // a test reading the CRDs of a dependency
			g.Expect(err).NotTo(HaveOccurred())

			crd := &apiextensionsv1.CustomResourceDefinition{}
			g.Expect(yaml.Unmarshal(data, crd)).To(Succeed())

			var storage []apiextensionsv1.CustomResourceDefinitionVersion

			for _, version := range crd.Spec.Versions {
				if version.Storage {
					storage = append(storage, version)
				}
			}

			crd.Spec.Versions = storage
			crd.Spec.Conversion = nil

			crds = append(crds, crd)
		}
	}

	return crds
}

// Test_Templates_are_accepted_by_the_API_server creates what the templates render against a real
// API server that has the CRDs of Cluster API, its kubeadm providers and this provider, so their
// schemas and validation rules accept it. It needs envtest's binaries (KUBEBUILDER_ASSETS), and
// is skipped without them.
func Test_Templates_are_accepted_by_the_API_server(t *testing.T) {
	t.Parallel()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to create the templates against an API server")
	}

	g := NewWithT(t)
	scheme := currentScheme(g)

	env := &envtest.Environment{
		CRDs:                  clusterAPICRDs(t.Context(), g),
		CRDDirectoryPaths:     []string{"../config/crd/bases"},
		ErrorIfCRDPathMissing: true,
	}

	cfg, err := env.Start()
	g.Expect(err).NotTo(HaveOccurred())

	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stopping envtest: %v", err)
		}
	})

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	g.Expect(err).NotTo(HaveOccurred())

	for _, file := range templateFiles(g) {
		// The templates share object names, so each is only tried, not stored.
		for _, object := range render(g, scheme, file) {
			g.Expect(c.Create(t.Context(), object, client.DryRunAll)).To(Succeed(),
				"%s: %s %s", file, object.GetKind(), object.GetName())
		}
	}
}
