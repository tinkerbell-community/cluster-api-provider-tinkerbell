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
	"flag"
	"io"
	"testing"

	"k8s.io/client-go/rest"
	capifeature "sigs.k8s.io/cluster-api/pkg/features"
)

// The manager's client is limited to what --kube-api-qps and --kube-api-burst say, and to what
// Cluster API's own managers default to when they are not given.
func TestClientLimits(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		args  []string
		qps   float32
		burst int
	}{
		"defaults": {qps: 100, burst: 200},
		"flags":    {args: []string{"--kube-api-qps=7.5", "--kube-api-burst=15"}, qps: 7.5, burst: 15},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := &config{gates: capifeature.MutableGates.DeepCopy()}

			fs := flag.NewFlagSet("capt-test", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			cfg.initFlags(fs)

			if err := fs.Parse(tc.args); err != nil {
				t.Fatalf("parsing %v: %v", tc.args, err)
			}

			// What controller-runtime would otherwise leave in place.
			got := cfg.withClientLimits(&rest.Config{QPS: 20, Burst: 30})

			if got.QPS != tc.qps || got.Burst != tc.burst {
				t.Errorf("got QPS %v and burst %d, want %v and %d", got.QPS, got.Burst, tc.qps, tc.burst)
			}
		})
	}
}
