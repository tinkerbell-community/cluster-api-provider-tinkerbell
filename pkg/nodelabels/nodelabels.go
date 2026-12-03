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

// Package nodelabels decides which label keys CAPT may copy from a Hardware to a Node.
package nodelabels

import "strings"

// topologyDomain is the one Kubernetes label domain that may be copied: zone and region labels
// are the main reason to copy labels at all, and the kubelet does not set them on bare metal.
const topologyDomain = "topology.kubernetes.io"

// Reserved reports whether the label key belongs to Kubernetes or to CAPT itself, so that it is
// never copied to a Node whatever prefix was configured. Keys in the kubernetes.io and k8s.io
// domains are the kubelet's and Kubernetes' own (topology.kubernetes.io excepted); CAPT's own
// Hardware labels record ownership and mean nothing on a Node.
func Reserved(key string) bool {
	domain, _, found := strings.Cut(key, "/")
	if !found {
		return false
	}

	return reservedDomain(domain)
}

// ReservedPrefix reports whether a configured prefix names a reserved domain. A prefix without a
// "/" is not judged here; the keys it matches are still filtered by Reserved.
func ReservedPrefix(prefix string) bool {
	domain, _, found := strings.Cut(prefix, "/")
	if !found {
		return false
	}

	return reservedDomain(domain)
}

func reservedDomain(domain string) bool {
	switch {
	case domain == topologyDomain:
		return false
	case inDomain(domain, "kubernetes.io"), inDomain(domain, "k8s.io"):
		return true
	case domain == "capt.tinkerbell.org", domain == "v1alpha1.tinkerbell.org":
		return true
	default:
		return false
	}
}

// inDomain reports whether domain is parent or one of its subdomains.
func inDomain(domain, parent string) bool {
	return domain == parent || strings.HasSuffix(domain, "."+parent)
}
