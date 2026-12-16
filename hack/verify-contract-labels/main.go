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

// Command verify-contract-labels reads rendered manifests on standard input and checks the Cluster
// API contract labels of every CustomResourceDefinition in them.
//
// Cluster API finds the version of a provider's CRD to use from the CRD's
// cluster.x-k8s.io/<contract> label, whose value is an underscore-separated list of versions. The
// contract requires each listed version to be one the CRD has.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const (
	// contractLabelPrefix starts every contract label: cluster.x-k8s.io/v1beta1, and so on.
	contractLabelPrefix = "cluster.x-k8s.io/v"
	// currentContract is the contract every CRD of the provider has to implement.
	currentContract = "cluster.x-k8s.io/v1beta2"
	crdKind         = "CustomResourceDefinition"
)

func main() {
	problems, err := verify(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	for _, problem := range problems {
		fmt.Fprintln(os.Stderr, problem)
	}

	if len(problems) > 0 {
		os.Exit(1)
	}
}

// verify returns what is wrong with the contract labels of the CRDs in manifests.
func verify(manifests io.Reader) ([]string, error) {
	var problems []string

	seen := 0
	reader := utilyaml.NewYAMLReader(bufio.NewReader(manifests))

	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("reading manifests: %w", err)
		}

		crd := &apiextensionsv1.CustomResourceDefinition{}
		if err := yaml.Unmarshal(doc, crd); err != nil {
			return nil, fmt.Errorf("decoding a manifest: %w", err)
		}

		if crd.Kind != crdKind {
			continue
		}

		seen++

		problems = append(problems, verifyCRD(crd)...)
	}

	if seen == 0 {
		return nil, errors.New("no CustomResourceDefinition in the manifests")
	}

	return problems, nil
}

func verifyCRD(crd *apiextensionsv1.CustomResourceDefinition) []string {
	var problems []string

	served := make([]string, 0, len(crd.Spec.Versions))

	for _, version := range crd.Spec.Versions {
		if version.Served {
			served = append(served, version.Name)
		}
	}

	if _, ok := crd.Labels[currentContract]; !ok {
		problems = append(problems, fmt.Sprintf("%s: no %s label", crd.Name, currentContract))
	}

	for label, value := range crd.Labels {
		if !strings.HasPrefix(label, contractLabelPrefix) {
			continue
		}

		for version := range strings.SplitSeq(value, "_") {
			if !slices.Contains(served, version) {
				problems = append(problems, fmt.Sprintf("%s: label %s names version %q, which the CRD does not serve (it serves %s)",
					crd.Name, label, version, strings.Join(served, ", ")))
			}
		}
	}

	slices.Sort(problems)

	return problems
}
