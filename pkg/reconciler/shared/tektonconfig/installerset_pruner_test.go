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
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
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

func prunerInstallerSet(name, setType string) *v1alpha1.TektonInstallerSet {
	return &v1alpha1.TektonInstallerSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				v1alpha1.CreatedByKey:     labelCreatedByValue,
				v1alpha1.InstallerSetType: setType,
			},
		},
	}
}

func TestEnsureCronPrunerInstallerSetAbsentDeletesOnlyPrunerSet(t *testing.T) {
	prunerSet := prunerInstallerSet("tektoncd-pruner-mzgk9", v1alpha1.PrunerResourceName)
	otherSet := prunerInstallerSet("pipeline-main-static-s4gzn", "pipeline")
	client := operatorfake.NewSimpleClientset(prunerSet, otherSet)
	r := &Reconciler{operatorClientSet: client}

	assert.NilError(t, r.ensureCronPrunerInstallerSetAbsent(t.Context()))

	list, err := client.OperatorV1alpha1().TektonInstallerSets().List(t.Context(), metav1.ListOptions{})
	assert.NilError(t, err)
	assert.Equal(t, len(list.Items), 1)
	assert.Equal(t, list.Items[0].Name, otherSet.Name)
}

func TestEnsureCronPrunerInstallerSetAbsentRequeuesWhileSetRemains(t *testing.T) {
	prunerSet := prunerInstallerSet("tektoncd-pruner-mzgk9", v1alpha1.PrunerResourceName)
	client := operatorfake.NewSimpleClientset(prunerSet)
	client.PrependReactor("delete", "tektoninstallersets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, nil
	})
	r := &Reconciler{operatorClientSet: client}

	err := r.ensureCronPrunerInstallerSetAbsent(t.Context())
	assert.Equal(t, err, v1alpha1.REQUEUE_EVENT_AFTER)

	got, getErr := client.OperatorV1alpha1().TektonInstallerSets().Get(t.Context(), prunerSet.Name, metav1.GetOptions{})
	assert.NilError(t, getErr)
	assert.Equal(t, got.Name, prunerSet.Name)
}
