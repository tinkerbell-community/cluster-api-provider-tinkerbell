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

package metrics_test

import (
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

func TestMetricsAreRegistered(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]prometheus.Collector{
		"capt_hardware_claims_total":         metrics.HardwareClaims,
		"capt_workflows_total":               metrics.Workflows,
		"capt_provisioning_retries_total":    metrics.ProvisioningRetries,
		"capt_provisioning_duration_seconds": metrics.ProvisioningDuration,
		"capt_remediations_total":            metrics.Remediations,
		"capt_deprovisions_total":            metrics.Deprovisions,
	} {
		err := ctrlmetrics.Registry.Register(c)

		var already prometheus.AlreadyRegisteredError
		if !errors.As(err, &already) {
			t.Errorf("%s is not registered with the controller-runtime registry: %v", name, err)
		}
	}
}
