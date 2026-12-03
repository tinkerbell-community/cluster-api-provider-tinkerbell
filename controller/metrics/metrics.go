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

// Package metrics holds CAPT's Prometheus metrics, served on the manager's metrics endpoint.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

// Values of the result label.
const (
	ResultSucceeded = "succeeded"
	ResultFailed    = "failed"
	ResultTimedOut  = "timed_out"
	ResultSkipped   = "skipped"
	ResultRecovered = "recovered"
	ResultEscalated = "escalated"
)

// The collectors are package-level, as Prometheus collectors are everywhere: they are registered
// once with controller-runtime's registry and incremented from the controllers.
//
//nolint:gochecknoglobals // see above
var (
	// HardwareClaims counts Hardware claimed for a machine.
	HardwareClaims = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "capt_hardware_claims_total",
		Help: "Hardware claimed for a machine.",
	})

	// Workflows counts provisioning Workflows that finished, by result (succeeded, failed, timed_out).
	Workflows = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "capt_workflows_total",
		Help: "Provisioning Workflows that finished, by result.",
	}, []string{"result"})

	// ProvisioningRetries counts provisioning Workflows recreated after a failure or timeout.
	ProvisioningRetries = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "capt_provisioning_retries_total",
		Help: "Provisioning Workflows recreated after a failure or timeout.",
	})

	// ProvisioningDuration observes the time from claiming a machine's Hardware to its Workflow
	// succeeding, retries included.
	ProvisioningDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "capt_provisioning_duration_seconds",
		Help:    "Time from claiming a machine's Hardware to its provisioning Workflow succeeding.",
		Buckets: prometheus.ExponentialBuckets(60, 1.5, 12), // 1 minute to about 1.4 hours
	})

	// Remediations counts finished TinkerbellRemediations, by result (recovered, escalated).
	Remediations = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "capt_remediations_total",
		Help: "Finished TinkerbellRemediations, by result.",
	}, []string{"result"})

	// Deprovisions counts machine deletions by what their deprovision Tasks did (succeeded,
	// failed, skipped).
	Deprovisions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "capt_deprovisions_total",
		Help: "Deprovision Workflows run on machine deletion, by result.",
	}, []string{"result"})
)

//nolint:gochecknoinits // the collectors must be registered once, before the manager serves metrics
func init() {
	ctrlmetrics.Registry.MustRegister(
		HardwareClaims,
		Workflows,
		ProvisioningRetries,
		ProvisioningDuration,
		Remediations,
		Deprovisions,
	)
}
