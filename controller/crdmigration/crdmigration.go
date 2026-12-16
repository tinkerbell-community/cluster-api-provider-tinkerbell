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

// Package crdmigration runs Cluster API's CRD migrator for the provider's own CRDs.
//
// When a CRD changes its storage version, the objects already in etcd stay in the old version
// until something rewrites them, and that version cannot be removed from the CRD while
// status.storedVersions still lists it. clusterctl used to do the rewrite during an upgrade; since
// Cluster API v1.13 it no longer does, and each provider migrates its own CRDs. The migrator also
// removes managed fields entries of versions that are no longer served, which would otherwise make
// server-side apply fail.
package crdmigration

import (
	"context"
	"fmt"
	"strings"

	"sigs.k8s.io/cluster-api/controllers/crdmigrator"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// The resourceNames below and Config have to name the same CRDs.

// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch
// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions;customresourcedefinitions/status,verbs=update;patch,resourceNames=tinkerbellclusters.infrastructure.cluster.x-k8s.io;tinkerbellclustertemplates.infrastructure.cluster.x-k8s.io;tinkerbellmachines.infrastructure.cluster.x-k8s.io;tinkerbellmachinetemplates.infrastructure.cluster.x-k8s.io;tinkerbellmachinepools.infrastructure.cluster.x-k8s.io;tinkerbellmachinepooltemplates.infrastructure.cluster.x-k8s.io;tinkerbellremediations.infrastructure.cluster.x-k8s.io;tinkerbellremediationtemplates.infrastructure.cluster.x-k8s.io
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellclusters;tinkerbellclustertemplates;tinkerbellmachines;tinkerbellmachinetemplates;tinkerbellmachinepools;tinkerbellmachinepooltemplates;tinkerbellremediations;tinkerbellremediationtemplates,verbs=get;list;patch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=tinkerbellclusters/status;tinkerbellmachines/status;tinkerbellmachinetemplates/status;tinkerbellmachinepools/status;tinkerbellremediations/status,verbs=patch

// Config names every kind the provider has a CRD for, so a kind that gains a version later is
// migrated without anyone having to remember it.
//
// None of them is read through the cache: with --namespace the cache holds one namespace, and a
// migration that rewrote only that namespace would still mark the whole CRD as migrated. The kinds
// with a status subresource are rewritten through it, which keeps the validating webhook of the
// kind from rejecting an object that was valid when it was written.
func Config() map[client.Object]crdmigrator.ByObjectConfig {
	return map[client.Object]crdmigrator.ByObjectConfig{
		&infrastructurev1.TinkerbellCluster{}:             {UseStatusForStorageVersionMigration: true},
		&infrastructurev1.TinkerbellClusterTemplate{}:     {},
		&infrastructurev1.TinkerbellMachine{}:             {UseStatusForStorageVersionMigration: true},
		&infrastructurev1.TinkerbellMachineTemplate{}:     {UseStatusForStorageVersionMigration: true},
		&infrastructurev1.TinkerbellMachinePool{}:         {UseStatusForStorageVersionMigration: true},
		&infrastructurev1.TinkerbellMachinePoolTemplate{}: {},
		&infrastructurev1.TinkerbellRemediation{}:         {UseStatusForStorageVersionMigration: true},
		&infrastructurev1.TinkerbellRemediationTemplate{}: {},
	}
}

// ParsePhases reads the value of --skip-crd-migration-phases: a comma-separated list of the phases
// not to run.
func ParsePhases(value string) ([]crdmigrator.Phase, error) {
	var phases []crdmigrator.Phase

	for name := range strings.SplitSeq(value, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}

		switch phase := crdmigrator.Phase(name); phase {
		case crdmigrator.StorageVersionMigrationPhase, crdmigrator.CleanupManagedFieldsPhase:
			phases = append(phases, phase)
		default:
			return nil, fmt.Errorf("unknown CRD migration phase %q: valid phases are %s and %s",
				name, crdmigrator.StorageVersionMigrationPhase, crdmigrator.CleanupManagedFieldsPhase)
		}
	}

	return phases, nil
}

// SetupWithManager adds the CRD migrator to mgr. The scheme of mgr has to know
// apiextensions.k8s.io/v1.
func SetupWithManager(ctx context.Context, mgr ctrl.Manager, skip []crdmigrator.Phase) error {
	migrator := &crdmigrator.CRDMigrator{
		Client:                 mgr.GetClient(),
		APIReader:              mgr.GetAPIReader(),
		SkipCRDMigrationPhases: skip,
		Config:                 Config(),
	}

	// One CRD at a time: a migration patches every object of the CRD, and several at once could
	// overwhelm the API server.
	if err := migrator.SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: 1}); err != nil {
		return fmt.Errorf("setting up the CRD migrator: %w", err)
	}

	return nil
}
