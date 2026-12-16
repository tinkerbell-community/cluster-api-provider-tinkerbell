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
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

// The CRD migrator watches, reads and patches CustomResourceDefinitions through the manager's
// clients, which can only handle kinds the manager's scheme knows.
func TestSchemeKnowsCustomResourceDefinitions(t *testing.T) {
	t.Parallel()

	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("building the scheme: %v", err)
	}

	if !scheme.Recognizes(apiextensionsv1.SchemeGroupVersion.WithKind("CustomResourceDefinition")) {
		t.Fatal("the manager's scheme does not know apiextensions.k8s.io/v1 CustomResourceDefinition")
	}
}

func TestSkipCRDMigrationPhasesFlag(t *testing.T) {
	t.Parallel()

	fs := testFlagSet()

	if err := fs.Parse([]string{"--skip-crd-migration-phases=StorageVersionMigration,CleanupManagedFields"}); err != nil {
		t.Fatalf("expected --skip-crd-migration-phases to parse, got: %v", err)
	}
}
