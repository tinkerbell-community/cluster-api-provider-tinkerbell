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

package crdmigration_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/crdmigrator"
	"sigs.k8s.io/cluster-api/util/contract"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/crdmigration"
)

const (
	crdDir   = "../../config/crd/bases"
	rolePath = "../../config/rbac/role.yaml"
)

// providerCRDs reads the CRDs generated from the API types.
func providerCRDs(g Gomega) []*apiextensionsv1.CustomResourceDefinition {
	files, err := filepath.Glob(filepath.Join(crdDir, "*.yaml"))
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(files).NotTo(BeEmpty())

	crds := make([]*apiextensionsv1.CustomResourceDefinition, 0, len(files))

	for _, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // a test reading the CRDs of its own repository
		g.Expect(err).NotTo(HaveOccurred())

		crd := &apiextensionsv1.CustomResourceDefinition{}
		g.Expect(yaml.Unmarshal(data, crd)).To(Succeed())

		crds = append(crds, crd)
	}

	return crds
}

// configByCRDName is Config keyed the way the migrator keys it.
func configByCRDName(g Gomega) map[string]crdmigrator.ByObjectConfig {
	scheme := runtime.NewScheme()
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed())

	byName := map[string]crdmigrator.ByObjectConfig{}

	for obj, cfg := range crdmigration.Config() {
		gvk, err := apiutil.GVKForObject(obj, scheme)
		g.Expect(err).NotTo(HaveOccurred())

		byName[contract.CalculateCRDName(gvk.Group, gvk.Kind)] = cfg
	}

	return byName
}

// hasStatusSubresource reports whether the storage version of crd has a status subresource.
func hasStatusSubresource(crd *apiextensionsv1.CustomResourceDefinition) bool {
	for _, version := range crd.Spec.Versions {
		if version.Storage {
			return version.Subresources != nil && version.Subresources.Status != nil
		}
	}

	return false
}

// A CRD the migrator is not configured for is never migrated, and neither is a namespace the
// manager's cache does not hold.
func Test_Config_covers_every_CRD_of_the_provider(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)

	crds := providerCRDs(g)
	config := configByCRDName(g)

	g.Expect(config).To(HaveLen(len(crds)), "Config must name exactly the CRDs in %s", crdDir)

	for _, crd := range crds {
		cfg, ok := config[crd.Name]
		g.Expect(ok).To(BeTrue(), "Config has no entry for %s", crd.Name)
		g.Expect(cfg.UseCache).To(BeFalse(), "%s must be read live, the cache may hold one namespace", crd.Name)
		g.Expect(cfg.UseStatusForStorageVersionMigration).To(Equal(hasStatusSubresource(crd)),
			"%s must be rewritten through its status subresource exactly when it has one", crd.Name)
	}
}

// The migrator annotates each CRD, sets its stored versions, lists the objects of the CRD and
// patches them, through status where Config says so.
func Test_Manager_role_lets_the_migrator_work(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)

	data, err := os.ReadFile(rolePath)
	g.Expect(err).NotTo(HaveOccurred())

	role := &rbacv1.ClusterRole{}
	g.Expect(yaml.Unmarshal(data, role)).To(Succeed())

	allows := func(group, resource, verb, name string) bool {
		return slices.ContainsFunc(role.Rules, func(rule rbacv1.PolicyRule) bool {
			return slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) && slices.Contains(rule.Verbs, verb) &&
				(len(rule.ResourceNames) == 0 || slices.Contains(rule.ResourceNames, name))
		})
	}

	for _, verb := range []string{"get", "list", "watch"} {
		g.Expect(allows(apiextensionsv1.GroupName, "customresourcedefinitions", verb, "")).To(BeTrue(), "%s on CRDs", verb)
	}

	config := configByCRDName(g)

	for _, crd := range providerCRDs(g) {
		g.Expect(allows(apiextensionsv1.GroupName, "customresourcedefinitions", "patch", crd.Name)).To(BeTrue(), "patch on the CRD %s", crd.Name)
		g.Expect(allows(apiextensionsv1.GroupName, "customresourcedefinitions/status", "patch", crd.Name)).To(BeTrue(), "patch on the status of the CRD %s", crd.Name)

		resource := crd.Spec.Names.Plural

		for _, verb := range []string{"get", "list", "patch"} {
			g.Expect(allows(crd.Spec.Group, resource, verb, "")).To(BeTrue(), "%s on %s", verb, resource)
		}

		if config[crd.Name].UseStatusForStorageVersionMigration {
			g.Expect(allows(crd.Spec.Group, resource+"/status", "patch", "")).To(BeTrue(), "patch on %s/status", resource)
		}
	}
}

func Test_ParsePhases(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		value   string
		want    []crdmigrator.Phase
		wantErr bool
	}{
		"nothing is skipped by default": {value: ""},
		"one phase":                     {value: "StorageVersionMigration", want: []crdmigrator.Phase{crdmigrator.StorageVersionMigrationPhase}},
		"both phases, with spaces": {
			value: "StorageVersionMigration, CleanupManagedFields",
			want:  []crdmigrator.Phase{crdmigrator.StorageVersionMigrationPhase, crdmigrator.CleanupManagedFieldsPhase},
		},
		"an unknown phase is refused": {value: "StorageVersionMigration,Everything", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := NewWithT(t)

			got, err := crdmigration.ParsePhases(tc.value)
			if tc.wantErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(got).To(Equal(tc.want))
		})
	}
}

// machineTemplateCRD is the CRD the envtest below migrates: it has two versions and no status
// subresource, so it is rewritten through the resource itself.
const machineTemplateCRD = "tinkerbellmachinetemplates.infrastructure.cluster.x-k8s.io"

// setStorageVersion makes version the storage version of crd.
func setStorageVersion(crd *apiextensionsv1.CustomResourceDefinition, version string) {
	for i := range crd.Spec.Versions {
		crd.Spec.Versions[i].Storage = crd.Spec.Versions[i].Name == version
	}
}

// Test_Migrator_rewrites_objects_stored_in_an_old_version runs the migrator against a real API
// server that holds a TinkerbellMachineTemplate written while v1beta1 was the storage version. It
// needs envtest's binaries (KUBEBUILDER_ASSETS), and is skipped without them.
func Test_Migrator_rewrites_objects_stored_in_an_old_version(t *testing.T) {
	t.Parallel()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run the CRD migrator against an API server")
	}

	g := NewWithT(t)
	ctx := t.Context()

	crds := providerCRDs(g)
	for _, crd := range crds {
		if crd.Name == machineTemplateCRD {
			setStorageVersion(crd, "v1beta1")
		}
	}

	env := &envtest.Environment{CRDs: crds}

	cfg, err := env.Start()
	g.Expect(err).NotTo(HaveOccurred())

	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stopping envtest: %v", err)
		}
	})

	scheme := runtime.NewScheme()
	g.Expect(clientgoscheme.AddToScheme(scheme)).To(Succeed())
	g.Expect(apiextensionsv1.AddToScheme(scheme)).To(Succeed())
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed())

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	g.Expect(err).NotTo(HaveOccurred())

	// Written while v1beta1 is the storage version, so it is in etcd as v1beta1.
	template := &unstructured.Unstructured{}
	template.SetAPIVersion(infrastructurev1.GroupVersion.Group + "/v1beta1")
	template.SetKind("TinkerbellMachineTemplate")
	template.SetNamespace(metav1.NamespaceDefault)
	template.SetName("workers")
	g.Expect(unstructured.SetNestedMap(template.Object, map[string]any{}, "spec", "template", "spec")).To(Succeed())
	g.Expect(c.Create(ctx, template)).To(Succeed())

	// What an upgrade of the provider does: v1beta2 becomes the storage version, and the CRD
	// records that objects of both versions may be stored.
	crd := &apiextensionsv1.CustomResourceDefinition{}
	g.Expect(c.Get(ctx, client.ObjectKey{Name: machineTemplateCRD}, crd)).To(Succeed())
	setStorageVersion(crd, "v1beta2")
	g.Expect(c.Update(ctx, crd)).To(Succeed())
	g.Eventually(func(g Gomega) {
		g.Expect(c.Get(ctx, client.ObjectKey{Name: machineTemplateCRD}, crd)).To(Succeed())
		g.Expect(crd.Status.StoredVersions).To(ConsistOf("v1beta1", "v1beta2"))
	}, 30*time.Second, 200*time.Millisecond).Should(Succeed())

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(crdmigration.SetupWithManager(ctx, mgr, nil)).To(Succeed())

	go func() {
		if err := mgr.Start(ctx); err != nil {
			t.Errorf("running the manager: %v", err)
		}
	}()

	g.Eventually(func(g Gomega) {
		g.Expect(c.Get(ctx, client.ObjectKey{Name: machineTemplateCRD}, crd)).To(Succeed())
		g.Expect(crd.Status.StoredVersions).To(Equal([]string{"v1beta2"}))

		// Every CRD of the provider is looked at, not only the one that had something to migrate.
		list := &apiextensionsv1.CustomResourceDefinitionList{}
		g.Expect(c.List(ctx, list)).To(Succeed())
		g.Expect(list.Items).To(HaveLen(len(crds)))

		for i := range list.Items {
			g.Expect(list.Items[i].Annotations).To(HaveKey(clusterv1.CRDMigrationObservedGenerationAnnotation), list.Items[i].Name)
		}
	}, time.Minute, 500*time.Millisecond).Should(Succeed())
}
