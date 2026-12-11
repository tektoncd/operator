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

package namespacesync

import (
	"context"
	"fmt"
	"sort"
	"testing"

	securityv1 "github.com/openshift/api/security/v1"
	fakesecurity "github.com/openshift/client-go/security/clientset/versioned/fake"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	operatorfake "github.com/tektoncd/operator/pkg/client/clientset/versioned/fake"
	operatorinformers "github.com/tektoncd/operator/pkg/client/informers/externalversions"
	"gotest.tools/v3/assert"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubeinformers "k8s.io/client-go/informers"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func boolPtr(b bool) *bool { return &b }

// newTestReconciler builds a Reconciler backed by fake clients and pre-populates
// the informer stores. Namespaces listed here are reachable via r.nsLister.Get.
func newTestReconciler(t *testing.T, tc *v1alpha1.TektonConfig, namespaces []corev1.Namespace) (*Reconciler, *kubefake.Clientset) {
	t.Helper()

	kubeClient := kubefake.NewSimpleClientset()
	operatorClient := operatorfake.NewSimpleClientset(tc)

	kubeInformers := kubeinformers.NewSharedInformerFactory(kubeClient, 0)
	operatorInfs := operatorinformers.NewSharedInformerFactory(operatorClient, 0)

	tcInformer := operatorInfs.Operator().V1alpha1().TektonConfigs()
	nsInformer := kubeInformers.Core().V1().Namespaces()
	saInformer := kubeInformers.Core().V1().ServiceAccounts()

	assert.NilError(t, tcInformer.Informer().GetStore().Add(tc))
	for i := range namespaces {
		assert.NilError(t, nsInformer.Informer().GetStore().Add(&namespaces[i]))
	}

	return &Reconciler{
		kubeClient:         kubeClient,
		operatorClient:     operatorClient,
		nsLister:           nsInformer.Lister(),
		saLister:           saInformer.Lister().ServiceAccounts(""),
		tektonConfigLister: tcInformer.Lister(),
	}, kubeClient
}

func minimalTC(cfg *v1alpha1.NamespaceSyncConfig) *v1alpha1.TektonConfig {
	return &v1alpha1.TektonConfig{
		ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigResourceName},
		Spec: v1alpha1.TektonConfigSpec{
			Platforms: v1alpha1.Platforms{
				OpenShift: &v1alpha1.OpenShift{
					NamespaceSync: cfg,
				},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Reconcile top-level routing
// ---------------------------------------------------------------------------

func TestReconcile_TektonConfigNotFound(t *testing.T) {
	kubeClient := kubefake.NewSimpleClientset()
	operatorClient := operatorfake.NewSimpleClientset() // no TektonConfig in store

	kubeInformers := kubeinformers.NewSharedInformerFactory(kubeClient, 0)
	operatorInfs := operatorinformers.NewSharedInformerFactory(operatorClient, 0)

	r := &Reconciler{
		kubeClient:         kubeClient,
		operatorClient:     operatorClient,
		nsLister:           kubeInformers.Core().V1().Namespaces().Lister(),
		saLister:           kubeInformers.Core().V1().ServiceAccounts().Lister().ServiceAccounts(""),
		tektonConfigLister: operatorInfs.Operator().V1alpha1().TektonConfigs().Lister(),
	}

	// TektonConfig lister cache is empty → should return nil without error.
	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
}

func TestReconcile_NamespaceSyncNil(t *testing.T) {
	tc := minimalTC(nil)
	r, _ := newTestReconciler(t, tc, nil)

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
}

// TestReconcile_DefaultsAppliedForPreExistingTektonConfig simulates a
// TektonConfig that was persisted before this controller existed: on
// OpenShift, spec.platforms.openshift.namespaceSync is absent from the stored
// object entirely (nil), exactly as it would be for a CR that was never
// spec-edited after the operator upgraded. Reconcile must apply defaulting
// in-memory and keep syncing rather than treating the nil block as "feature
// disabled".
func TestReconcile_DefaultsAppliedForPreExistingTektonConfig(t *testing.T) {
	t.Setenv("PLATFORM", "openshift")

	tc := minimalTC(nil)
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// CreateEditRoleBinding also defaults to true, so the reconciler needs the
	// edit ClusterRole to exist before it will create the RoleBinding.
	_, err := kubeClient.RbacV1().ClusterRoles().Create(context.Background(), &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: editClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	// CreatePipelineSA defaults to true once defaulting is applied, so the
	// pipeline SA must have been created even though the stored TektonConfig
	// never had spec.platforms.openshift.namespaceSync set.
	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, pipelineSA, sa.Name)
}

// TestReconcile_NamespaceDeleted_RemovesClusterInterceptorsSubject verifies
// that reconciling a namespace which no longer exists in the lister (as
// happens once the informer processes its Delete event) removes its pipeline
// SA subject from the cluster-scoped ClusterInterceptors ClusterRoleBinding
// instead of just returning nil, since that cluster-scoped resource is not
// garbage collected automatically when the namespace goes away.
func TestReconcile_NamespaceDeleted_RemovesClusterInterceptorsSubject(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{})

	kubeClient := kubefake.NewSimpleClientset()
	operatorClient := operatorfake.NewSimpleClientset(tc)
	kubeInformers := kubeinformers.NewSharedInformerFactory(kubeClient, 0)
	operatorInfs := operatorinformers.NewSharedInformerFactory(operatorClient, 0)
	nsInformer := kubeInformers.Core().V1().Namespaces()

	assert.NilError(t, operatorInfs.Operator().V1alpha1().TektonConfigs().Informer().GetStore().Add(tc))
	nsA := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-a"}}
	nsB := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-b"}}
	assert.NilError(t, nsInformer.Informer().GetStore().Add(nsA))
	assert.NilError(t, nsInformer.Informer().GetStore().Add(nsB))

	r := &Reconciler{
		kubeClient:         kubeClient,
		operatorClient:     operatorClient,
		nsLister:           nsInformer.Lister(),
		saLister:           kubeInformers.Core().V1().ServiceAccounts().Lister().ServiceAccounts(""),
		tektonConfigLister: operatorInfs.Operator().V1alpha1().TektonConfigs().Lister(),
	}

	for _, nsName := range []string{"ns-a", "ns-b"} {
		_, err := kubeClient.CoreV1().ServiceAccounts(nsName).Create(context.Background(), &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: nsName},
		}, metav1.CreateOptions{})
		assert.NilError(t, err)
		assert.NilError(t, r.Reconcile(context.Background(), nsName))
	}

	crb, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 2, len(crb.Subjects))

	// Remove ns-a from the lister's store and delete its pipeline SA — as
	// Kubernetes garbage collection would once the namespace is fully gone —
	// then reconcile it again, as the informer's Delete handler would.
	assert.NilError(t, nsInformer.Informer().GetStore().Delete(nsA))
	assert.NilError(t, kubeClient.CoreV1().ServiceAccounts("ns-a").Delete(context.Background(), pipelineSA, metav1.DeleteOptions{}))
	assert.NilError(t, r.Reconcile(context.Background(), "ns-a"))

	crb, err = kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(crb.Subjects))
	assert.Equal(t, "ns-b", crb.Subjects[0].Namespace)
}

func TestReconcile_SystemNamespaceIgnored(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(true)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "openshift-operators"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "openshift-operators")
	assert.NilError(t, err)

	// pipeline SA must NOT be created in system namespaces.
	_, err = kubeClient.CoreV1().ServiceAccounts("openshift-operators").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

func TestReconcile_TerminatingNamespaceIgnored(t *testing.T) {
	now := metav1.Now()
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(true)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns", DeletionTimestamp: &now}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

// ---------------------------------------------------------------------------
// namespaceMatchesSelector
// ---------------------------------------------------------------------------

func TestNamespaceMatchesSelector_NilSelectorMatchesAll(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	cfg := &v1alpha1.NamespaceSyncConfig{}
	assert.Equal(t, true, namespaceMatchesSelector(ns, cfg))
}

// An explicit-but-empty selector ({}) must match ALL namespaces, consistent
// with standard Kubernetes label-selector semantics.
func TestNamespaceMatchesSelector_EmptySelectorMatchesAll(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns", Labels: map[string]string{"team": "a"}}}
	cfg := &v1alpha1.NamespaceSyncConfig{NamespaceSelector: &metav1.LabelSelector{}}
	assert.Equal(t, true, namespaceMatchesSelector(ns, cfg))
}

// An empty selector must also match a namespace with no labels (matches-all means matches-all).
func TestNamespaceMatchesSelector_EmptySelectorMatchesUnlabelledNamespace(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	cfg := &v1alpha1.NamespaceSyncConfig{NamespaceSelector: &metav1.LabelSelector{}}
	assert.Equal(t, true, namespaceMatchesSelector(ns, cfg))
}

func TestNamespaceMatchesSelector_MatchLabelsMatches(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns", Labels: map[string]string{"team": "a"}}}
	cfg := &v1alpha1.NamespaceSyncConfig{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"team": "a"}},
	}
	assert.Equal(t, true, namespaceMatchesSelector(ns, cfg))
}

func TestNamespaceMatchesSelector_MatchLabelsExcludesNonMatching(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns", Labels: map[string]string{"team": "b"}}}
	cfg := &v1alpha1.NamespaceSyncConfig{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"team": "a"}},
	}
	assert.Equal(t, false, namespaceMatchesSelector(ns, cfg))
}

// A malformed selector must fail closed (match nothing) so that a typo in the
// selector cannot silently widen namespace sync to the entire cluster.
func TestNamespaceMatchesSelector_MalformedSelectorFailsClosed(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns", Labels: map[string]string{"team": "a"}}}
	cfg := &v1alpha1.NamespaceSyncConfig{
		NamespaceSelector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key:      "team",
				Operator: "NotAnOperator",
			}},
		},
	}
	assert.Equal(t, false, namespaceMatchesSelector(ns, cfg))
}

// ---------------------------------------------------------------------------
// ensurePipelineSA
// ---------------------------------------------------------------------------

func TestEnsurePipelineSA_CreatesWhenAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(true)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, pipelineSA, sa.Name)
	assert.Equal(t, 1, len(sa.OwnerReferences))
	assert.Equal(t, v1alpha1.ConfigResourceName, sa.OwnerReferences[0].Name)
}

func TestEnsurePipelineSA_SetsOwnerRefOnExistingSA(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(true)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// pre-create a pipeline SA with no owner reference
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	// owner ref should be set on the existing SA
	assert.Equal(t, 1, len(sa.OwnerReferences))
	assert.Equal(t, v1alpha1.ConfigResourceName, sa.OwnerReferences[0].Name)
}

func TestEnsurePipelineSA_IdempotentWhenOwnerRefPresent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(true)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	ownerRef := tektonConfigOwnerRef(tc)
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name:            pipelineSA,
			Namespace:       "my-ns",
			OwnerReferences: []metav1.OwnerReference{ownerRef},
		},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	// Reconcile twice — should be a no-op on the second call.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(sa.OwnerReferences))
}

func TestEnsurePipelineSA_SkippedWhenDisabled(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(false)})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

// ---------------------------------------------------------------------------
// ensureEditRoleBinding
// ---------------------------------------------------------------------------

func TestEnsureEditRoleBinding_CreatesWhenAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:      boolPtr(false),
		CreateEditRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// The reconciler verifies that the edit ClusterRole exists before creating the binding.
	_, err := kubeClient.RbacV1().ClusterRoles().Create(context.Background(), &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: editClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	rb, err := kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), PipelineRoleBinding, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, editClusterRole, rb.RoleRef.Name)
	assert.Equal(t, pipelineSA, rb.Subjects[0].Name)
	// New RoleBindings must carry the TektonConfig owner reference so they are
	// garbage collected when the TektonConfig CR is deleted.
	assert.Equal(t, 1, len(rb.OwnerReferences))
	assert.Equal(t, v1alpha1.ConfigResourceName, rb.OwnerReferences[0].Name)
}

func TestEnsureEditRoleBinding_CorrectsDriftOnExisting(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:      boolPtr(false),
		CreateEditRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// Pre-create the RoleBinding with the correct RoleRef but missing both the
	// owner reference and the pipeline SA subject (as if manually edited).
	_, err := kubeClient.RbacV1().RoleBindings("my-ns").Create(context.Background(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: PipelineRoleBinding, Namespace: "my-ns"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: editClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	rb, err := kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), PipelineRoleBinding, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(rb.OwnerReferences))
	assert.Equal(t, v1alpha1.ConfigResourceName, rb.OwnerReferences[0].Name)
	assert.Equal(t, 1, len(rb.Subjects))
	assert.Equal(t, pipelineSA, rb.Subjects[0].Name)
}

func TestEnsureEditRoleBinding_IdempotentWhenPresent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:      boolPtr(false),
		CreateEditRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.RbacV1().ClusterRoles().Create(context.Background(), &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: editClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.RbacV1().RoleBindings("my-ns").Create(context.Background(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: PipelineRoleBinding, Namespace: "my-ns"},
		RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", Name: editClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	// Second reconcile — must not attempt to create again.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
}

func TestRemoveEditRoleBinding_DeletesWhenPresent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:      boolPtr(false),
		CreateEditRoleBinding: boolPtr(false),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// pre-create the RoleBinding — reconcile must delete it.
	_, err := kubeClient.RbacV1().RoleBindings("my-ns").Create(context.Background(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: PipelineRoleBinding, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), PipelineRoleBinding, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

func TestRemoveEditRoleBinding_NoopWhenAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:      boolPtr(false),
		CreateEditRoleBinding: boolPtr(false),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, _ := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// No RoleBinding pre-exists — should not error.
	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
}

// ---------------------------------------------------------------------------
// ensureSecretBindings
// ---------------------------------------------------------------------------

func TestEnsureSecretBindings_ByName_BindsWhenSecretExists(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "quay-robot", Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, "quay-robot", sa.ImagePullSecrets[0].Name)
	assert.Equal(t, 1, len(sa.Secrets))
	assert.Equal(t, "quay-robot", sa.Secrets[0].Name)
}

func TestEnsureSecretBindings_ByName_SkipsWhenSecretAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// pipeline SA exists, but the named secret does not
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	// SA must have no bindings — no infinite loop / error.
	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 0, len(sa.ImagePullSecrets))
	assert.Equal(t, 0, len(sa.Secrets))
}

func TestEnsureSecretBindings_RetriesOnConflictPreservesConcurrentSecrets(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "quay-robot", Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	updateAttempts := 0
	kubeClient.PrependReactor("update", "serviceaccounts", func(action k8stesting.Action) (bool, runtime.Object, error) {
		updateAction, ok := action.(k8stesting.UpdateAction)
		if !ok {
			return false, nil, nil
		}
		sa := updateAction.GetObject().(*corev1.ServiceAccount)
		updateAttempts++
		if updateAttempts != 1 {
			return false, nil, nil
		}

		// Simulate OpenShift's registry controller (or oc secrets link) winning
		// the race: its dockercfg binding is persisted even though our update
		// fails with a conflict.
		gvr := corev1.SchemeGroupVersion.WithResource("serviceaccounts")
		obj, getErr := kubeClient.Tracker().Get(gvr, sa.Namespace, sa.Name)
		if getErr != nil {
			return true, nil, getErr
		}
		concurrent := obj.(*corev1.ServiceAccount).DeepCopy()
		concurrent.ImagePullSecrets = append(concurrent.ImagePullSecrets, corev1.LocalObjectReference{Name: "pipeline-dockercfg-abcde"})
		concurrent.Secrets = append(concurrent.Secrets, corev1.ObjectReference{Name: "pipeline-dockercfg-abcde"})
		concurrent.ResourceVersion = "2"
		if updateErr := kubeClient.Tracker().Update(gvr, concurrent, sa.Namespace); updateErr != nil {
			return true, nil, updateErr
		}
		return true, nil, errors.NewConflict(corev1.Resource("serviceaccounts"), sa.Name, fmt.Errorf("simulated concurrent update"))
	})

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
	assert.Equal(t, 2, updateAttempts)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.DeepEqual(t, []string{"pipeline-dockercfg-abcde", "quay-robot"}, sortedSecretRefNames(sa.ImagePullSecrets))
	assert.DeepEqual(t, []string{"pipeline-dockercfg-abcde", "quay-robot"}, sortedObjectRefNames(sa.Secrets))
}

func sortedSecretRefNames(refs []corev1.LocalObjectReference) []string {
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.Name)
	}
	sort.Strings(names)
	return names
}

func sortedObjectRefNames(refs []corev1.ObjectReference) []string {
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.Name)
	}
	sort.Strings(names)
	return names
}

func TestEnsureSecretBindings_Idempotent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// SA already has the binding.
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta:       metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "quay-robot"}},
		Secrets:          []corev1.ObjectReference{{Name: "quay-robot"}},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "quay-robot", Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	// must not have doubled up
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, 1, len(sa.Secrets))
}

func TestEnsureSecretBindings_ByLabel(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings: []v1alpha1.SecretBinding{{
			LabelSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"quay.io/robot-token": "true"},
			},
		}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "quay-robot-token",
			Namespace: "my-ns",
			Labels:    map[string]string{"quay.io/robot-token": "true"},
		},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, "quay-robot-token", sa.ImagePullSecrets[0].Name)
}

func TestEnsureSecretBindings_SkipsWhenSAAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false), // SA won't be created by this reconcile
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, _ := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// pipeline SA does not exist — ensureSecretBindings should be a no-op.
	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
}

// ---------------------------------------------------------------------------
// bindSecretToSA unit tests
// ---------------------------------------------------------------------------

func TestBindSecretToSA_AddsToEmptySA(t *testing.T) {
	sa := &corev1.ServiceAccount{}
	changed := bindSecretToSA(sa, "my-secret")
	assert.Equal(t, true, changed)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, "my-secret", sa.ImagePullSecrets[0].Name)
	assert.Equal(t, 1, len(sa.Secrets))
	assert.Equal(t, "my-secret", sa.Secrets[0].Name)
}

func TestBindSecretToSA_Idempotent(t *testing.T) {
	sa := &corev1.ServiceAccount{
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "my-secret"}},
		Secrets:          []corev1.ObjectReference{{Name: "my-secret"}},
	}
	changed := bindSecretToSA(sa, "my-secret")
	assert.Equal(t, false, changed)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, 1, len(sa.Secrets))
}

func TestBindSecretToSA_AddsOnlyImagePullWhenMountPresent(t *testing.T) {
	sa := &corev1.ServiceAccount{
		Secrets: []corev1.ObjectReference{{Name: "my-secret"}},
	}
	changed := bindSecretToSA(sa, "my-secret")
	assert.Equal(t, true, changed) // imagePullSecret was missing
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, 1, len(sa.Secrets))
}

// ---------------------------------------------------------------------------
// ensureCABundles
// ---------------------------------------------------------------------------

func TestEnsureCABundles_CreatesWhenAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		CreateCABundles:  boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.CoreV1().ConfigMaps("my-ns").Get(context.Background(), trustedCABundleConfigMap, metav1.GetOptions{})
	assert.NilError(t, err)

	_, err = kubeClient.CoreV1().ConfigMaps("my-ns").Get(context.Background(), serviceCABundleConfigMap, metav1.GetOptions{})
	assert.NilError(t, err)
}

func TestEnsureCABundles_StripsOwnerRefFromExisting(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		CreateCABundles:  boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// Pre-create CMs with an owner reference.
	for _, name := range []string{trustedCABundleConfigMap, serviceCABundleConfigMap} {
		_, err := kubeClient.CoreV1().ConfigMaps("my-ns").Create(context.Background(), &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "my-ns",
				OwnerReferences: []metav1.OwnerReference{
					{Name: "some-owner", APIVersion: "v1", Kind: "Thing"},
				},
			},
		}, metav1.CreateOptions{})
		assert.NilError(t, err)
	}

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	cm, err := kubeClient.CoreV1().ConfigMaps("my-ns").Get(context.Background(), trustedCABundleConfigMap, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 0, len(cm.OwnerReferences))
}

func TestEnsureCABundles_Idempotent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		CreateCABundles:  boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	_, err := kubeClient.CoreV1().ConfigMaps("my-ns").Get(context.Background(), trustedCABundleConfigMap, metav1.GetOptions{})
	assert.NilError(t, err)
}

// ---------------------------------------------------------------------------
// ensureSCCRoleBinding
// ---------------------------------------------------------------------------

func TestEnsureSCCRoleBinding_SkipsWhenSAAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
	// No security client needed — SA is absent so we return early.
	r.securityClientSet = nil

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), pipelinesSCCRoleBinding, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

func TestEnsureSCCRoleBinding_CreatesWithClusterRoleWhenNoAnnotation(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
	r.securityClientSet = nil // no SCC annotation → security client not needed

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	rb, err := kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), pipelinesSCCRoleBinding, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, "ClusterRole", rb.RoleRef.Kind)
	assert.Equal(t, pipelinesSCCClusterRole, rb.RoleRef.Name)
	assert.Equal(t, pipelineSA, rb.Subjects[0].Name)
}

func TestEnsureSCCRoleBinding_Idempotent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
	r.securityClientSet = nil

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	// Exactly one RoleBinding.
	rbs, err := kubeClient.RbacV1().RoleBindings("my-ns").List(context.Background(), metav1.ListOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(rbs.Items))
}

func TestEnsureSCCRoleBinding_DeletesLeftoverRoleWhenNoAnnotation(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(true),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
	r.securityClientSet = nil

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	// Pre-create a leftover namespace-scoped role (from a previous annotation).
	_, err = kubeClient.RbacV1().Roles("my-ns").Create(context.Background(), &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: pipelinesSCCRole, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	// Role must be deleted.
	_, err = kubeClient.RbacV1().Roles("my-ns").Get(context.Background(), pipelinesSCCRole, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

func TestRemoveSCCRoleBinding_DeletesWhenPresent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(false),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.RbacV1().RoleBindings("my-ns").Create(context.Background(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: pipelinesSCCRoleBinding, Namespace: "my-ns"},
		RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", Name: pipelinesSCCClusterRole},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.RbacV1().Roles("my-ns").Create(context.Background(), &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: pipelinesSCCRole, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	_, err = kubeClient.RbacV1().RoleBindings("my-ns").Get(context.Background(), pipelinesSCCRoleBinding, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
	_, err = kubeClient.RbacV1().Roles("my-ns").Get(context.Background(), pipelinesSCCRole, metav1.GetOptions{})
	assert.ErrorContains(t, err, "not found")
}

func TestRemoveSCCRoleBinding_NoopWhenAbsent(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA:     boolPtr(false),
		CreateSCCRoleBinding: boolPtr(false),
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, _ := newTestReconciler(t, tc, []corev1.Namespace{ns})

	err := r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)
}

// ---------------------------------------------------------------------------
// Stale secret removal
// ---------------------------------------------------------------------------

func TestEnsureSecretBindings_RemovesStaleNamedBinding(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// SA already bound to a secret that no longer exists.
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta:       metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "quay-robot"}},
		Secrets:          []corev1.ObjectReference{{Name: "quay-robot"}},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	// Secret does NOT exist → should be removed from SA.

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 0, len(sa.ImagePullSecrets))
	assert.Equal(t, 0, len(sa.Secrets))
}

// TestEnsureSecretBindings_RemovesBindingRemovedFromSpec verifies that a
// secret binding is cleaned up after its rule is removed from
// spec.platforms.openshift.namespaceSync.secretBindings entirely — not just
// when the Secret itself is deleted. This relies on
// managedSecretBindingsAnnotation to recover, on the next reconcile, which
// secrets this controller previously bound.
func TestEnsureSecretBindings_RemovesBindingRemovedFromSpec(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})

	kubeClient := kubefake.NewSimpleClientset()
	operatorClient := operatorfake.NewSimpleClientset(tc)
	kubeInformers := kubeinformers.NewSharedInformerFactory(kubeClient, 0)
	operatorInfs := operatorinformers.NewSharedInformerFactory(operatorClient, 0)
	tcInformer := operatorInfs.Operator().V1alpha1().TektonConfigs()
	nsInformer := kubeInformers.Core().V1().Namespaces()

	assert.NilError(t, tcInformer.Informer().GetStore().Add(tc))
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	assert.NilError(t, nsInformer.Informer().GetStore().Add(ns))

	r := &Reconciler{
		kubeClient:         kubeClient,
		operatorClient:     operatorClient,
		nsLister:           nsInformer.Lister(),
		saLister:           kubeInformers.Core().V1().ServiceAccounts().Lister().ServiceAccounts(""),
		tektonConfigLister: tcInformer.Lister(),
	}

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "quay-robot", Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	// First reconcile binds quay-robot and records it in the annotation.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))

	// Now clear secretBindings from spec entirely (as if the user removed it)
	// and reconcile again — the binding rule is gone, but the secret must
	// still be removed because it was tracked as managed.
	tc2 := minimalTC(&v1alpha1.NamespaceSyncConfig{CreatePipelineSA: boolPtr(false)})
	assert.NilError(t, tcInformer.Informer().GetStore().Update(tc2))

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	sa, err = kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 0, len(sa.ImagePullSecrets))
	assert.Equal(t, 0, len(sa.Secrets))
}

// TestEnsureSecretBindings_LabelBased_RemovesSecretThatStopsMatching verifies
// that a label-based binding is cleaned up symmetrically with named bindings:
// once a secret that used to match the labelSelector stops matching it
// (deleted here; relabeling behaves the same way since ensureSecretBindings
// re-runs the List() query fresh every reconcile), the stale reference is
// removed on the next reconcile even though the labelSelector rule itself
// never changed in spec. This relies on managedSecretBindingsAnnotation to
// remember, across reconciles, which secrets previously matched.
func TestEnsureSecretBindings_LabelBased_RemovesSecretThatStopsMatching(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings: []v1alpha1.SecretBinding{{
			LabelSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"quay.io/robot-token": "true"},
			},
		}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "secret-a",
			Namespace: "my-ns",
			Labels:    map[string]string{"quay.io/robot-token": "true"},
		},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)
	_, err = kubeClient.CoreV1().Secrets("my-ns").Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "secret-b",
			Namespace: "my-ns",
			Labels:    map[string]string{"quay.io/robot-token": "true"},
		},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	// First reconcile: both secrets match, both get bound and recorded.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 2, len(sa.ImagePullSecrets))

	// secret-b stops matching the selector (deleted here; losing the label
	// would have the identical effect since the List() call is re-evaluated
	// fresh on every reconcile).
	err = kubeClient.CoreV1().Secrets("my-ns").Delete(context.Background(), "secret-b", metav1.DeleteOptions{})
	assert.NilError(t, err)

	// Second reconcile: the labelSelector rule in spec is unchanged, but the
	// stale reference to secret-b must still be removed.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	sa, err = kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, "secret-a", sa.ImagePullSecrets[0].Name)
}

func TestEnsureSecretBindings_KeepsUnmanagedSecrets(t *testing.T) {
	tc := minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
		SecretBindings:   []v1alpha1.SecretBinding{{SecretName: "quay-robot"}},
	})
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})

	// SA has a user-added secret that is NOT in any binding.
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta:       metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "user-added-secret"}},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	err = r.Reconcile(context.Background(), "my-ns")
	assert.NilError(t, err)

	sa, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Get(context.Background(), pipelineSA, metav1.GetOptions{})
	assert.NilError(t, err)
	// user-added-secret must be preserved — we do not own it.
	assert.Equal(t, 1, len(sa.ImagePullSecrets))
	assert.Equal(t, "user-added-secret", sa.ImagePullSecrets[0].Name)
}

// ---------------------------------------------------------------------------
// ClusterInterceptors ClusterRoleBinding tests
// ---------------------------------------------------------------------------

func TestClusterInterceptors_CreatesCRBWhenSAExists(t *testing.T) {
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, minimalTC(&v1alpha1.NamespaceSyncConfig{}), []corev1.Namespace{ns})

	// Pipeline SA exists — reconcile should add it to the ClusterRoleBinding.
	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	crb, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(crb.Subjects))
	assert.Equal(t, "my-ns", crb.Subjects[0].Namespace)
	assert.Equal(t, pipelineSA, crb.Subjects[0].Name)
}

func TestClusterInterceptors_NoCRBWhenSAAbsent(t *testing.T) {
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, minimalTC(&v1alpha1.NamespaceSyncConfig{
		CreatePipelineSA: boolPtr(false),
	}), []corev1.Namespace{ns})

	// No SA — ClusterRoleBinding must not be created.
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	_, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.Assert(t, errors.IsNotFound(err), "expected ClusterRoleBinding to be absent, got: %v", err)
}

func TestClusterInterceptors_Idempotent(t *testing.T) {
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "my-ns"}}
	r, kubeClient := newTestReconciler(t, minimalTC(&v1alpha1.NamespaceSyncConfig{}), []corev1.Namespace{ns})

	_, err := kubeClient.CoreV1().ServiceAccounts("my-ns").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "my-ns"},
	}, metav1.CreateOptions{})
	assert.NilError(t, err)

	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))
	assert.NilError(t, r.Reconcile(context.Background(), "my-ns"))

	crb, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	// Must not have duplicate subjects.
	count := 0
	for _, s := range crb.Subjects {
		if s.Namespace == "my-ns" && s.Name == pipelineSA {
			count++
		}
	}
	assert.Equal(t, 1, count)
}

func TestClusterInterceptors_AddsMultipleNamespaces(t *testing.T) {
	nsA := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-a"}}
	nsB := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-b"}}
	r, kubeClient := newTestReconciler(t, minimalTC(&v1alpha1.NamespaceSyncConfig{}), []corev1.Namespace{nsA, nsB})

	for _, nsName := range []string{"ns-a", "ns-b"} {
		_, err := kubeClient.CoreV1().ServiceAccounts(nsName).Create(context.Background(), &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: nsName},
		}, metav1.CreateOptions{})
		assert.NilError(t, err)
		assert.NilError(t, r.Reconcile(context.Background(), nsName))
	}

	crb, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 2, len(crb.Subjects))
}

func TestClusterInterceptors_RemovesSubjectWhenSADeleted(t *testing.T) {
	nsA := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-a"}}
	nsB := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-b"}}
	r, kubeClient := newTestReconciler(t, minimalTC(&v1alpha1.NamespaceSyncConfig{}), []corev1.Namespace{nsA, nsB})

	// Create SAs in both namespaces and reconcile.
	for _, nsName := range []string{"ns-a", "ns-b"} {
		_, err := kubeClient.CoreV1().ServiceAccounts(nsName).Create(context.Background(), &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: nsName},
		}, metav1.CreateOptions{})
		assert.NilError(t, err)
		assert.NilError(t, r.Reconcile(context.Background(), nsName))
	}

	// Delete ns-a's pipeline SA then reconcile ns-a — its subject must be removed.
	assert.NilError(t, kubeClient.CoreV1().ServiceAccounts("ns-a").Delete(context.Background(), pipelineSA, metav1.DeleteOptions{}))
	assert.NilError(t, r.Reconcile(context.Background(), "ns-a"))

	crb, err := kubeClient.RbacV1().ClusterRoleBindings().Get(context.Background(), clusterInterceptorsClusterRole, metav1.GetOptions{})
	assert.NilError(t, err)
	assert.Equal(t, 1, len(crb.Subjects))
	assert.Equal(t, "ns-b", crb.Subjects[0].Namespace)
}

// ---------------------------------------------------------------------------
// SCC escalation-prevention (empty maxAllowed security fix)
// ---------------------------------------------------------------------------

// TestSCCAnnotation_EmptyMaxAllowedBlocksEscalation verifies the security fix:
// when maxAllowed is empty, the effective ceiling is the default SCC, so a
// namespace cannot escalate its privileges by requesting a less-restrictive SCC
// via annotation.
func TestSCCAnnotation_EmptyMaxAllowedBlocksEscalation(t *testing.T) {
	t.Setenv("PLATFORM", "openshift")
	// Build SCCs with distinct policy fields so ByRestrictions sort is deterministic.
	// Resulting order (most → least restrictive, ascending point-score):
	//   restricted (0 pts)  <  pipelines-scc (30k pts)  <  anyuid (40k pts)  <  privileged (1.6M pts)
	sccs := []securityv1.SecurityContextConstraints{
		{ObjectMeta: metav1.ObjectMeta{Name: "restricted"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "pipelines-scc"}, RunAsUser: securityv1.RunAsUserStrategyOptions{Type: securityv1.RunAsUserStrategyMustRunAsNonRoot}},
		{ObjectMeta: metav1.ObjectMeta{Name: "anyuid"}, RunAsUser: securityv1.RunAsUserStrategyOptions{Type: securityv1.RunAsUserStrategyRunAsAny}},
		{ObjectMeta: metav1.ObjectMeta{Name: "privileged"}, AllowPrivilegedContainer: true},
	}

	tests := []struct {
		name            string
		annotationSCC   string // SCC requested by namespace annotation
		defaultSCC      string // TektonConfig.SCC.Default
		maxAllowedSCC   string // TektonConfig.SCC.MaxAllowed ("" = empty)
		wantErr         bool
		wantErrContains string
	}{
		{
			name:            "empty maxAllowed blocks privileged escalation",
			annotationSCC:   "privileged",
			defaultSCC:      "pipelines-scc",
			maxAllowedSCC:   "",
			wantErr:         true,
			wantErrContains: "less restrictive than the effective maxAllowed SCC",
		},
		{
			name:          "empty maxAllowed allows requesting the default SCC itself",
			annotationSCC: "pipelines-scc",
			defaultSCC:    "pipelines-scc",
			maxAllowedSCC: "",
			wantErr:       false,
		},
		{
			name:          "empty maxAllowed allows a MORE restrictive SCC",
			annotationSCC: "restricted",
			defaultSCC:    "pipelines-scc",
			maxAllowedSCC: "",
			wantErr:       false,
		},
		{
			name:          "explicit maxAllowed=privileged allows anyuid",
			annotationSCC: "anyuid",
			defaultSCC:    "pipelines-scc",
			maxAllowedSCC: "privileged",
			wantErr:       false,
		},
		{
			name:            "explicit maxAllowed still blocks over-limit SCC",
			annotationSCC:   "privileged",
			defaultSCC:      "pipelines-scc",
			maxAllowedSCC:   "anyuid",
			wantErr:         true,
			wantErrContains: "less restrictive than the effective maxAllowed SCC",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ns := corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-ns",
					Annotations: map[string]string{
						"operator.tekton.dev/scc": tt.annotationSCC,
					},
				},
			}

			tc := &v1alpha1.TektonConfig{
				ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigResourceName},
				Spec: v1alpha1.TektonConfigSpec{
					Platforms: v1alpha1.Platforms{
						OpenShift: &v1alpha1.OpenShift{
							SCC: &v1alpha1.SCC{
								Default:    tt.defaultSCC,
								MaxAllowed: tt.maxAllowedSCC,
							},
							NamespaceSync: &v1alpha1.NamespaceSyncConfig{
								CreatePipelineSA:      boolPtr(false),
								CreateCABundles:       boolPtr(false),
								CreateEditRoleBinding: boolPtr(false),
								CreateSCCRoleBinding:  boolPtr(true),
							},
						},
					},
				},
			}

			secClient := fakesecurity.NewSimpleClientset()
			for i := range sccs {
				_, err := secClient.SecurityV1().SecurityContextConstraints().Create(
					context.Background(), &sccs[i], metav1.CreateOptions{})
				assert.NilError(t, err)
			}

			r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
			r.securityClientSet = secClient

			// Create the pipeline SA so SCC role-binding code is reached.
			_, err := kubeClient.CoreV1().ServiceAccounts("test-ns").Create(
				context.Background(),
				&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "test-ns"}},
				metav1.CreateOptions{},
			)
			assert.NilError(t, err)

			err = r.Reconcile(context.Background(), "test-ns")
			if tt.wantErr {
				assert.ErrorContains(t, err, tt.wantErrContains)
			} else {
				assert.NilError(t, err)
			}
		})
	}
}

// TestSCCAnnotation_NilSCCBlocksEscalation verifies that a nil TektonConfig SCC
// block no longer skips maxAllowed enforcement: missing SCC is treated as
// ceiling = pipelines-scc.
func TestSCCAnnotation_NilSCCBlocksEscalation(t *testing.T) {
	t.Setenv("PLATFORM", "openshift")
	sccs := []securityv1.SecurityContextConstraints{
		{ObjectMeta: metav1.ObjectMeta{Name: "restricted"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "pipelines-scc"}, RunAsUser: securityv1.RunAsUserStrategyOptions{Type: securityv1.RunAsUserStrategyMustRunAsNonRoot}},
		{ObjectMeta: metav1.ObjectMeta{Name: "anyuid"}, RunAsUser: securityv1.RunAsUserStrategyOptions{Type: securityv1.RunAsUserStrategyRunAsAny}},
		{ObjectMeta: metav1.ObjectMeta{Name: "privileged"}, AllowPrivilegedContainer: true},
	}

	tests := []struct {
		name            string
		annotationSCC   string
		wantErr         bool
		wantErrContains string
	}{
		{
			name:            "nil SCC blocks privileged escalation",
			annotationSCC:   "privileged",
			wantErr:         true,
			wantErrContains: "less restrictive than the effective maxAllowed SCC",
		},
		{
			name:            "nil SCC blocks anyuid escalation",
			annotationSCC:   "anyuid",
			wantErr:         true,
			wantErrContains: "less restrictive than the effective maxAllowed SCC",
		},
		{
			name:          "nil SCC allows default pipelines-scc",
			annotationSCC: "pipelines-scc",
			wantErr:       false,
		},
		{
			name:          "nil SCC allows a more restrictive SCC",
			annotationSCC: "restricted",
			wantErr:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ns := corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-ns",
					Annotations: map[string]string{
						"operator.tekton.dev/scc": tt.annotationSCC,
					},
				},
			}

			tc := &v1alpha1.TektonConfig{
				ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigResourceName},
				Spec: v1alpha1.TektonConfigSpec{
					Platforms: v1alpha1.Platforms{
						OpenShift: &v1alpha1.OpenShift{
							// SCC intentionally nil
							NamespaceSync: &v1alpha1.NamespaceSyncConfig{
								CreatePipelineSA:      boolPtr(false),
								CreateCABundles:       boolPtr(false),
								CreateEditRoleBinding: boolPtr(false),
								CreateSCCRoleBinding:  boolPtr(true),
							},
						},
					},
				},
			}

			secClient := fakesecurity.NewSimpleClientset()
			for i := range sccs {
				_, err := secClient.SecurityV1().SecurityContextConstraints().Create(
					context.Background(), &sccs[i], metav1.CreateOptions{})
				assert.NilError(t, err)
			}

			r, kubeClient := newTestReconciler(t, tc, []corev1.Namespace{ns})
			r.securityClientSet = secClient

			_, err := kubeClient.CoreV1().ServiceAccounts("test-ns").Create(
				context.Background(),
				&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pipelineSA, Namespace: "test-ns"}},
				metav1.CreateOptions{},
			)
			assert.NilError(t, err)

			err = r.Reconcile(context.Background(), "test-ns")
			if tt.wantErr {
				assert.ErrorContains(t, err, tt.wantErrContains)
				_, getErr := kubeClient.RbacV1().Roles("test-ns").Get(context.Background(), pipelinesSCCRole, metav1.GetOptions{})
				assert.Assert(t, errors.IsNotFound(getErr), "privileged SCC Role must not be minted on nil-SCC bypass")
			} else {
				assert.NilError(t, err)
			}
		})
	}
}
