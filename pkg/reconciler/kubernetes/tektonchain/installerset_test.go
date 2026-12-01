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

package tektonchain

import (
	"testing"

	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	operatorfake "github.com/tektoncd/operator/pkg/client/clientset/versioned/fake"
	"gotest.tools/v3/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestEnsureChainSecretInstallerSetUpdatesReleaseVersion(t *testing.T) {
	secretManifest := []unstructured.Unstructured{{
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]interface{}{
				"name": "signing-secrets",
			},
		},
	}}
	set := &v1alpha1.TektonInstallerSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "chain-secret-jq5fc",
			Labels: map[string]string{
				v1alpha1.ReleaseVersionKey: "v0.82.0",
			},
			Annotations: map[string]string{
				secretTISSigningAnnotation: "false",
			},
		},
		Spec: v1alpha1.TektonInstallerSetSpec{
			Manifests: secretManifest,
		},
	}
	client := operatorfake.NewSimpleClientset(set)
	r := &Reconciler{
		operatorClientSet: client,
		operatorVersion:   "upgrade-test",
	}
	tc := &v1alpha1.TektonChain{
		ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ChainResourceName},
	}

	assert.NilError(t, r.ensureChainSecretInstallerSet(t.Context(), tc, set))

	updated, err := client.OperatorV1alpha1().TektonInstallerSets().Get(t.Context(), set.Name, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, updated.Labels[v1alpha1.ReleaseVersionKey], "upgrade-test")
	assert.Equal(t, len(updated.Spec.Manifests), 1)
	assert.Equal(t, updated.Spec.Manifests[0].GetName(), "signing-secrets")

	// A second pass with the current version must leave the set alone.
	assert.NilError(t, r.ensureChainSecretInstallerSet(t.Context(), tc, updated))
	again, err := client.OperatorV1alpha1().TektonInstallerSets().Get(t.Context(), set.Name, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, again.ResourceVersion, updated.ResourceVersion)
}
