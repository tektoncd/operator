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
	"context"
	"testing"

	mf "github.com/manifestival/manifestival"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	operatorfake "github.com/tektoncd/operator/pkg/client/clientset/versioned/fake"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	"github.com/tektoncd/operator/pkg/reconciler/shared/tektonconfig/pipeline"
	"github.com/tektoncd/operator/pkg/reconciler/shared/tektonconfig/upgrade"
	"gotest.tools/v3/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	discoveryfake "k8s.io/client-go/discovery/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
	"knative.dev/pkg/apis"
)

func TestPendingProxyDoesNotBlockKueue(t *testing.T) {
	ctx := t.Context()
	tc := &v1alpha1.TektonConfig{
		ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigResourceName, Labels: map[string]string{v1alpha1.ReleaseVersionKey: "test"}},
		Spec: v1alpha1.TektonConfigSpec{
			CommonSpec: v1alpha1.CommonSpec{TargetNamespace: "pipelines"},
			Profile:    v1alpha1.ProfileLite,
			Kueue: v1alpha1.Kueue{
				Disabled:           ptr.To(false),
				MultiClusterConfig: v1alpha1.MultiClusterConfig{MultiClusterRole: v1alpha1.MultiClusterRoleHub, FleetManager: v1alpha1.FleetManagerACM},
			},
		},
	}
	tc.Spec.TektonPruner.Disabled = ptr.To(true)
	tc.Status.SetPreUpgradeVersion("test")
	tc.Status.MarkPreUpgradeComplete()
	tp := pipeline.GetTektonPipelineCR(tc, "test")
	tp.Status.MarkPreReconcilerComplete()
	tp.Status.MarkInstallerSetAvailable()
	tp.Status.MarkInstallerSetReady()
	tp.Status.MarkPostReconcilerComplete()
	op := operatorfake.NewSimpleClientset(tc, tp)
	op.Discovery().(*discoveryfake.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "cert-manager.io/v1"},
		{GroupVersion: "kueue.x-k8s.io/v1beta1"},
	}
	kube := kubefake.NewSimpleClientset()
	r := &Reconciler{
		operatorClientSet: op, kubeClientSet: kube, operatorVersion: "test",
		extension: common.NoExtension(ctx), upgrade: upgrade.New("test", kube, op, nil),
	}
	assert.Equal(t, r.ReconcileKind(ctx, tc), v1alpha1.REQUEUE_EVENT_AFTER)
	proxy, err := op.OperatorV1alpha1().TektonMulticlusterProxyAAEs().Get(ctx, v1alpha1.MultiClusterProxyAAEResourceName, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Assert(t, !proxy.Status.IsReady())
	kueue, err := op.OperatorV1alpha1().TektonKueues().Get(ctx, v1alpha1.TektonKueueResourceName, metav1.GetOptions{})
	assert.NilError(t, err, "worker registration must start before the proxy has workers")
	assert.Equal(t, kueue.Spec.FleetManager, v1alpha1.FleetManagerACM)

	kueue.Status.MarkDependenciesInstalled()
	kueue.Status.MarkPreReconcilerComplete()
	kueue.Status.MarkInstallerSetAvailable()
	kueue.Status.MarkInstallerSetReady()
	kueue.Status.MarkPostReconcilerComplete()
	_, err = op.OperatorV1alpha1().TektonKueues().UpdateStatus(ctx, kueue, metav1.UpdateOptions{})
	assert.NilError(t, err)

	// Deselecting the plugin must also propagate while proxy readiness is pending.
	tc.Spec.Kueue.FleetManager = v1alpha1.FleetManagerManual
	assert.Equal(t, r.ReconcileKind(ctx, tc), v1alpha1.REQUEUE_EVENT_AFTER)
	kueue, err = op.OperatorV1alpha1().TektonKueues().Get(ctx, v1alpha1.TektonKueueResourceName, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, kueue.Spec.FleetManager, v1alpha1.FleetManagerManual)
	assert.Equal(t, r.ReconcileKind(ctx, tc), v1alpha1.REQUEUE_EVENT_AFTER)
	assert.Assert(t, !tc.Status.IsReady())
	assert.Equal(t, tc.Status.GetCondition(apis.ConditionReady).Message, "Components not in ready state: TektonMulticlusterProxyAAE is not ready")
}

// TestMarkUpgradeRefreshesPipelinesAsCodeDefaults guards against a PAC
// settings configmap key added by a newer operator release being silently
// skipped on upgrade: the webhook may still be running the old binary while
// the reconciler is already on the new one, so markUpgrade must apply PAC
// defaulting itself rather than depending solely on admission webhook.
func TestMarkUpgradeRefreshesPipelinesAsCodeDefaults(t *testing.T) {
	ctx := t.Context()
	tc := &v1alpha1.TektonConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:   v1alpha1.ConfigResourceName,
			Labels: map[string]string{v1alpha1.ReleaseVersionKey: "old"},
		},
		Spec: v1alpha1.TektonConfigSpec{
			Platforms: v1alpha1.Platforms{
				Kubernetes: &v1alpha1.Kubernetes{
					PipelinesAsCode: &v1alpha1.PipelinesAsCode{
						Enable: ptr.To(true),
						PACSettings: v1alpha1.PACSettings{
							// Simulates a CR persisted by an older operator
							// release that predates a newer PAC settings key.
							Settings: map[string]string{},
						},
					},
				},
			},
		},
	}
	op := operatorfake.NewSimpleClientset(tc)
	r := &Reconciler{operatorClientSet: op, operatorVersion: "new"}

	err := r.markUpgrade(ctx, tc)
	assert.Equal(t, err, v1alpha1.RECONCILE_AGAIN_ERR)
	assert.Assert(t, len(tc.Spec.Platforms.Kubernetes.PipelinesAsCode.PACSettings.Settings) > 0,
		"PAC settings configmap keys must be defaulted during upgrade, not left empty")
}

// TestMarkUpgradeAddsNewPipelinesAsCodeSettingsField simulates upgrading from
// a release whose PAC settings configmap predates a field that a newer PAC
// release added. The missing key must appear with its default value once
// markUpgrade runs, while a value the user had already customized on an
// existing key must be left untouched.
func TestMarkUpgradeAddsNewPipelinesAsCodeSettingsField(t *testing.T) {
	ctx := t.Context()

	// Discover the full set of settings keys/defaults the currently running
	// operator knows about.
	reference := &v1alpha1.TektonConfig{
		Spec: v1alpha1.TektonConfigSpec{
			Platforms: v1alpha1.Platforms{
				Kubernetes: &v1alpha1.Kubernetes{
					PipelinesAsCode: &v1alpha1.PipelinesAsCode{
						Enable:      ptr.To(true),
						PACSettings: v1alpha1.PACSettings{Settings: map[string]string{}},
					},
				},
			},
		},
	}
	reference.SetPipelinesAsCodeDefaults(ctx)
	fullDefaults := reference.Spec.Platforms.Kubernetes.PipelinesAsCode.PACSettings.Settings

	const (
		newField    = "api-retry-max-attempts"
		customField = "custom-console-name"
		customValue = "my-custom-console"
	)
	_, ok := fullDefaults[newField]
	assert.Assert(t, ok, "test fixture assumption invalid: %q is no longer a known PAC settings key", newField)

	// Build a settings map representing a CR persisted before newField
	// existed, carrying every other default plus a user customization.
	oldSettings := map[string]string{}
	for k, v := range fullDefaults {
		oldSettings[k] = v
	}
	delete(oldSettings, newField)
	oldSettings[customField] = customValue

	tc := &v1alpha1.TektonConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:   v1alpha1.ConfigResourceName,
			Labels: map[string]string{v1alpha1.ReleaseVersionKey: "old"},
		},
		Spec: v1alpha1.TektonConfigSpec{
			Platforms: v1alpha1.Platforms{
				Kubernetes: &v1alpha1.Kubernetes{
					PipelinesAsCode: &v1alpha1.PipelinesAsCode{
						Enable:      ptr.To(true),
						PACSettings: v1alpha1.PACSettings{Settings: oldSettings},
					},
				},
			},
		},
	}
	op := operatorfake.NewSimpleClientset(tc)
	r := &Reconciler{operatorClientSet: op, operatorVersion: "new"}

	err := r.markUpgrade(ctx, tc)
	assert.Equal(t, err, v1alpha1.RECONCILE_AGAIN_ERR)

	settings := tc.Spec.Platforms.Kubernetes.PipelinesAsCode.PACSettings.Settings
	assert.Equal(t, settings[newField], fullDefaults[newField],
		"a PAC settings field introduced after this CR was created must be backfilled with its default on upgrade")
	assert.Equal(t, settings[customField], customValue,
		"upgrade defaulting must not clobber a value the user already customized")
}

// postProbe records whether PostReconcile ran while the cron-pruner set
// was still present. Cleanup must not run before this hook.
type postProbe struct {
	sawPrunerSet bool
	called       bool
	sets         interface {
		Get(context.Context, string, metav1.GetOptions) (*v1alpha1.TektonInstallerSet, error)
	}
	prunerSetName string
}

func (p *postProbe) Transformers(v1alpha1.TektonComponent) []mf.Transformer { return nil }
func (p *postProbe) PreReconcile(context.Context, v1alpha1.TektonComponent) error {
	return nil
}
func (p *postProbe) PostReconcile(ctx context.Context, _ v1alpha1.TektonComponent) error {
	p.called = true
	_, err := p.sets.Get(ctx, p.prunerSetName, metav1.GetOptions{})
	p.sawPrunerSet = err == nil
	return nil
}
func (p *postProbe) Finalize(context.Context, v1alpha1.TektonComponent) error { return nil }
func (p *postProbe) GetPlatformData() string                                  { return "" }

func TestDisabledCronPrunerCleanupRunsAfterPostReconcile(t *testing.T) {
	ctx := t.Context()
	const version = "test"
	tc := &v1alpha1.TektonConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:   v1alpha1.ConfigResourceName,
			Labels: map[string]string{v1alpha1.ReleaseVersionKey: version},
		},
		Spec: v1alpha1.TektonConfigSpec{
			CommonSpec: v1alpha1.CommonSpec{TargetNamespace: "tekton-pipelines"},
			Profile:    v1alpha1.ProfileLite,
			Pruner:     v1alpha1.Prune{Disabled: true},
		},
	}
	tc.Spec.TektonPruner.Disabled = ptr.To(true)
	tc.Status.SetPreUpgradeVersion(version)
	tc.Status.SetPostUpgradeVersion(version)
	tc.Status.MarkPreUpgradeComplete()
	tc.Status.MarkPostUpgradeComplete()

	tp := pipeline.GetTektonPipelineCR(tc, version)
	tp.Status.MarkPreReconcilerComplete()
	tp.Status.MarkInstallerSetAvailable()
	tp.Status.MarkInstallerSetReady()
	tp.Status.MarkPostReconcilerComplete()

	prunerSet := &v1alpha1.TektonInstallerSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "tektoncd-pruner-mzgk9",
			Labels: map[string]string{
				v1alpha1.CreatedByKey:     labelCreatedByValue,
				v1alpha1.InstallerSetType: v1alpha1.PrunerResourceName,
			},
		},
	}
	op := operatorfake.NewSimpleClientset(tc, tp, prunerSet)
	// Accept the delete but leave the set in place, as a finalizer would.
	op.PrependReactor("delete", "tektoninstallersets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, nil
	})
	probe := &postProbe{
		sets:          op.OperatorV1alpha1().TektonInstallerSets(),
		prunerSetName: prunerSet.Name,
	}
	r := &Reconciler{
		operatorClientSet: op,
		kubeClientSet:     kubefake.NewSimpleClientset(),
		operatorVersion:   version,
		extension:         probe,
		upgrade:           upgrade.New(version, kubefake.NewSimpleClientset(), op, nil),
	}

	assert.Equal(t, r.ReconcileKind(ctx, tc), v1alpha1.REQUEUE_EVENT_AFTER)
	assert.Assert(t, probe.called)
	assert.Assert(t, probe.sawPrunerSet, "cleanup must run after PostReconcile")
	_, err := op.OperatorV1alpha1().TektonPipelines().Get(ctx, v1alpha1.PipelineResourceName, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Assert(t, !tc.Status.IsReady())
}
