/*
Copyright 2026 The Tekton Authors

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
	"os"
	"sort"
	"testing"

	securityv1 "github.com/openshift/api/security/v1"
	openshiftsort "github.com/openshift/apiserver-library-go/pkg/securitycontextconstraints/util/sort"
	"gotest.tools/v3/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

const pipelinesSCCManifest = "kodata/openshift/00-prereconcile/openshift-pipelines-scc.yaml"

// TestPipelinesSCCYieldsToRestrictedV2 guards the SCC selection order introduced
// to fix tektoncd/operator#4738. pipelines-scc must remain eligible for
// workloads that need its elevated settings, but it must not outrank the more
// restrictive restricted-v2 SCC. OpenShift's ByPriority sorter falls back to
// restriction scores when priorities are equal, so an explicit priority here
// would make pipelines-scc win for restricted-v2-compatible pods and prevent
// admission from injecting a namespace-range UID.
func TestPipelinesSCCYieldsToRestrictedV2(t *testing.T) {
	manifest, err := os.ReadFile(pipelinesSCCManifest)
	assert.NilError(t, err)

	var pipelinesSCC securityv1.SecurityContextConstraints
	err = yaml.Unmarshal(manifest, &pipelinesSCC)
	assert.NilError(t, err)

	assert.Equal(t, "security.openshift.io/v1", pipelinesSCC.APIVersion)
	assert.Equal(t, "SecurityContextConstraints", pipelinesSCC.Kind)
	assert.Equal(t, "pipelines-scc", pipelinesSCC.Name)
	assert.Assert(t, pipelinesSCC.Priority == nil, "priority must remain unset so restricted-v2 is preferred at equal priority")
	assert.DeepEqual(t, []string{"*"}, pipelinesSCC.SeccompProfiles)

	// This is the security-relevant part of the cluster-provided restricted-v2
	// SCC: it constrains UIDs to the namespace range and requires SELinux.
	restrictedV2 := &securityv1.SecurityContextConstraints{
		ObjectMeta: metav1.ObjectMeta{Name: "restricted-v2"},
		RunAsUser: securityv1.RunAsUserStrategyOptions{
			Type: securityv1.RunAsUserStrategyMustRunAsRange,
		},
		SELinuxContext: securityv1.SELinuxContextStrategyOptions{
			Type: securityv1.SELinuxStrategyMustRunAs,
		},
	}

	// Start with pipelines-scc first so the assertion exercises OpenShift's
	// sort order rather than merely preserving the input order.
	sccs := openshiftsort.ByPriority{&pipelinesSCC, restrictedV2}
	sort.Stable(sccs)

	assert.Equal(t, "restricted-v2", sccs[0].Name)
	assert.Equal(t, "pipelines-scc", sccs[1].Name)
}
