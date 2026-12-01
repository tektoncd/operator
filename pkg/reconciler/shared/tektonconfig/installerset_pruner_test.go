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

package tektonconfig

import (
	"testing"

	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	operatorfake "github.com/tektoncd/operator/pkg/client/clientset/versioned/fake"
	"gotest.tools/v3/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPrunerInstallerSetReleaseVersionUpdatedInPlace(t *testing.T) {
	const (
		manifestHash = "manifest-hash"
		namespace    = "tekton-pipelines"
		oldVersion   = "v0.82.0"
		newVersion   = "upgrade-test"
	)
	// Pin the manifest hash so reconcile does not read kodata, and stop the
	// one-time directory scan from replacing it.
	prunerManifestHash.ComputedHash = manifestHash
	prunerYamlDirHashFunc.Do(func() {})

	set := &v1alpha1.TektonInstallerSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "tektoncd-pruner-phs4v",
			Labels: map[string]string{
				v1alpha1.CreatedByKey:      labelCreatedByValue,
				v1alpha1.InstallerSetType:  v1alpha1.PrunerResourceName,
				v1alpha1.ReleaseVersionKey: oldVersion,
			},
			Annotations: map[string]string{
				v1alpha1.TargetNamespaceKey: namespace,
				v1alpha1.LastAppliedHashKey: namespace + "-" + manifestHash,
			},
		},
	}
	client := operatorfake.NewSimpleClientset(set)
	r := &Reconciler{
		operatorClientSet: client,
		operatorVersion:   newVersion,
	}
	tc := &v1alpha1.TektonConfig{
		Spec: v1alpha1.TektonConfigSpec{
			CommonSpec: v1alpha1.CommonSpec{TargetNamespace: namespace},
		},
	}

	assert.NilError(t, r.reconcilePrunerInstallerSet(t.Context(), tc))

	list, err := client.OperatorV1alpha1().TektonInstallerSets().List(t.Context(), metav1.ListOptions{})
	assert.NilError(t, err)
	assert.Equal(t, len(list.Items), 1)
	assert.Equal(t, list.Items[0].Name, set.Name)
	assert.Equal(t, list.Items[0].Labels[v1alpha1.ReleaseVersionKey], newVersion)
	assert.Equal(t, list.Items[0].Annotations[v1alpha1.LastAppliedHashKey], namespace+"-"+manifestHash)
}
