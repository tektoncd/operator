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

package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	securityv1 "github.com/openshift/api/security/v1"
	dynamicclient "github.com/tektoncd/operator/pkg/client/injection/dynamic"
	"gotest.tools/v3/assert"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/informers"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kubeclient "knative.dev/pkg/client/injection/kube/client"
	mwhinformer "knative.dev/pkg/client/injection/kube/informers/admissionregistration/v1/mutatingwebhookconfiguration"
	vwhinformer "knative.dev/pkg/client/injection/kube/informers/admissionregistration/v1/validatingwebhookconfiguration"
	"knative.dev/pkg/injection"
	secretinformer "knative.dev/pkg/injection/clients/namespacedkube/informers/core/v1/secret"
	kwebhook "knative.dev/pkg/webhook"
)

func TestDefaultingAdmissionDetectsStandaloneBuilds(t *testing.T) {
	testDefaultingAdmission(t, "Enabled", "Enabled")
}

func TestDefaultingAdmissionDetectsStandaloneCSIWithoutShipwright(t *testing.T) {
	testDefaultingAdmission(t, "Disabled", "Enabled")
}

func TestDefaultingAdmissionDetectsDisabledStandaloneBuilds(t *testing.T) {
	testDefaultingAdmission(t, "Disabled", "Disabled")
}

func testDefaultingAdmission(t *testing.T, shipwrightState, sharedResourceState string) {
	t.Helper()
	t.Setenv("PLATFORM", "openshift")
	t.Setenv("SYSTEM_NAMESPACE", "openshift-operators")
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/apis/operator.openshift.io/v1alpha1/openshiftbuilds/cluster" {
			t.Errorf("unexpected detection request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		lookups.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"apiVersion": "operator.openshift.io/v1alpha1",
			"kind":       "OpenShiftBuild",
			"metadata":   map[string]interface{}{"name": "cluster"},
			"spec": map[string]interface{}{
				"shipwright":     map[string]interface{}{"build": map[string]interface{}{"state": shipwrightState}},
				"sharedResource": map[string]interface{}{"state": sharedResourceState},
			},
		})
	}))
	t.Cleanup(server.Close)

	client, err := dynamic.NewForConfig(&rest.Config{Host: server.URL})
	assert.NilError(t, err)
	factory := informers.NewSharedInformerFactory(kubefake.NewSimpleClientset(), 0)
	startupCtx := dynamicclient.WithClient(context.Background(), client)
	startupCtx = context.WithValue(startupCtx, kubeclient.Key{}, kubefake.NewSimpleClientset())
	startupCtx = context.WithValue(startupCtx, mwhinformer.Key{}, factory.Admissionregistration().V1().MutatingWebhookConfigurations())
	startupCtx = context.WithValue(startupCtx, secretinformer.Key{}, factory.Core().V1().Secrets())
	startupCtx = kwebhook.WithOptions(startupCtx, kwebhook.Options{SecretName: "webhook-certs"})
	controller := NewDefaultingAdmissionController(startupCtx, nil)
	t.Cleanup(controller.WorkQueue().ShutDown)
	admission, ok := controller.Reconciler.(kwebhook.AdmissionController)
	assert.Assert(t, ok)

	// Real HTTP admission requests do not inherit the injected startup context.
	requestCtx := context.Background()
	assert.Assert(t, dynamicclient.Get(requestCtx) == nil)
	raw := []byte(`{"apiVersion":"operator.tekton.dev/v1alpha1","kind":"TektonConfig","metadata":{"name":"config"},"spec":{"targetNamespace":"openshift-pipelines","platforms":{"openshift":{}}}}`)
	response := admission.Admit(requestCtx, &admissionv1.AdmissionRequest{
		Operation: admissionv1.Update,
		Kind:      metav1.GroupVersionKind{Group: "operator.tekton.dev", Version: "v1alpha1", Kind: "TektonConfig"},
		Resource:  metav1.GroupVersionResource{Group: "operator.tekton.dev", Version: "v1alpha1", Resource: "tektonconfigs"},
		Object:    runtime.RawExtension{Raw: raw},
		OldObject: runtime.RawExtension{Raw: raw},
	})
	assert.Assert(t, response.Allowed, "admission failed: %+v", response.Result)

	var patches []struct {
		Path  string
		Value json.RawMessage
	}
	assert.NilError(t, json.Unmarshal(response.Patch, &patches))
	for _, component := range []string{"shipwrightBuild", "sharedResource"} {
		found := false
		for _, patch := range patches {
			if patch.Path == "/spec/platforms/openshift/"+component {
				var value struct{ Enabled bool }
				assert.NilError(t, json.Unmarshal(patch.Value, &value))
				assert.Equal(t, value.Enabled, false, "%s must default disabled when OpenShiftBuild/cluster exists", component)
				found = true
			}
		}
		assert.Assert(t, found, "missing defaulting patch for %s", component)
	}
	assert.Assert(t, lookups.Load() > 0, "admission never queried OpenShiftBuild/cluster")
}

func TestValidationAdmissionUsesInjectedRESTConfigForSCC(t *testing.T) {
	t.Setenv("PLATFORM", "openshift")
	t.Setenv("SYSTEM_NAMESPACE", "openshift-operators")

	restrictedSCC := &securityv1.SecurityContextConstraints{
		TypeMeta: metav1.TypeMeta{
			APIVersion: securityv1.SchemeGroupVersion.String(),
			Kind:       "SecurityContextConstraints",
		},
		ObjectMeta: metav1.ObjectMeta{Name: "restricted-v2"},
		RunAsUser: securityv1.RunAsUserStrategyOptions{
			Type: securityv1.RunAsUserStrategyMustRunAsNonRoot,
		},
		SELinuxContext: securityv1.SELinuxContextStrategyOptions{
			Type: securityv1.SELinuxStrategyMustRunAs,
		},
	}
	privilegedSCC := restrictedSCC.DeepCopy()
	privilegedSCC.Name = "privileged"
	privilegedSCC.AllowPrivilegedContainer = true

	var sccRequests atomic.Int32
	encode := func(w http.ResponseWriter, value interface{}) {
		if err := json.NewEncoder(w).Encode(value); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/apis/security.openshift.io/v1/securitycontextconstraints") {
			t.Errorf("unexpected SCC request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		sccRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/apis/security.openshift.io/v1/securitycontextconstraints":
			encode(w, &securityv1.SecurityContextConstraintsList{
				TypeMeta: metav1.TypeMeta{
					APIVersion: securityv1.SchemeGroupVersion.String(),
					Kind:       "SecurityContextConstraintsList",
				},
				Items: []securityv1.SecurityContextConstraints{*restrictedSCC, *privilegedSCC},
			})
		case "/apis/security.openshift.io/v1/securitycontextconstraints/restricted-v2",
			"/apis/security.openshift.io/v1/securitycontextconstraints/privileged":
			scc := restrictedSCC
			if strings.HasSuffix(r.URL.Path, "/privileged") {
				scc = privilegedSCC
			}
			encode(w, scc)
		default:
			t.Errorf("unexpected SCC request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	factory := informers.NewSharedInformerFactory(kubefake.NewSimpleClientset(), 0)
	startupCtx := injection.WithConfig(context.Background(), &rest.Config{Host: server.URL})
	startupCtx = context.WithValue(startupCtx, kubeclient.Key{}, kubefake.NewSimpleClientset())
	startupCtx = context.WithValue(startupCtx, vwhinformer.Key{}, factory.Admissionregistration().V1().ValidatingWebhookConfigurations())
	startupCtx = context.WithValue(startupCtx, secretinformer.Key{}, factory.Core().V1().Secrets())
	startupCtx = kwebhook.WithOptions(startupCtx, kwebhook.Options{SecretName: "webhook-certs"})
	controller := NewValidationAdmissionController(startupCtx, nil)
	t.Cleanup(controller.WorkQueue().ShutDown)
	admission, ok := controller.Reconciler.(kwebhook.AdmissionController)
	assert.Assert(t, ok)

	// The HTTP admission context does not inherit the startup injection context.
	requestCtx := context.Background()
	raw := []byte(`{"apiVersion":"operator.tekton.dev/v1alpha1","kind":"TektonConfig","metadata":{"name":"config"},"spec":{"targetNamespace":"openshift-pipelines","pruner":{"disabled":true},"platforms":{"openshift":{"scc":{"default":"restricted-v2","maxAllowed":"privileged"}}}}}`)
	response := admission.Admit(requestCtx, &admissionv1.AdmissionRequest{
		Operation: admissionv1.Update,
		Kind:      metav1.GroupVersionKind{Group: "operator.tekton.dev", Version: "v1alpha1", Kind: "TektonConfig"},
		Resource:  metav1.GroupVersionResource{Group: "operator.tekton.dev", Version: "v1alpha1", Resource: "tektonconfigs"},
		Object:    runtime.RawExtension{Raw: raw},
		OldObject: runtime.RawExtension{Raw: raw},
	})
	assert.Assert(t, response.Allowed, "admission failed: %+v", response.Result)
	assert.Assert(t, sccRequests.Load() > 0, "admission never queried SCCs")
}
