/*
Copyright 2025 The Tekton Authors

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
	"context"
	"testing"

	mf "github.com/manifestival/manifestival"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"knative.dev/pkg/ptr"
)

func TestUpdateStatefulSetOrdinalsForChains(t *testing.T) {
	desiredReplicas := int32(3)
	cr := &v1alpha1.TektonChain{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "chains",
			Namespace: "tekton-pipelines",
		},
		Spec: v1alpha1.TektonChainSpec{
			CommonSpec: v1alpha1.CommonSpec{
				TargetNamespace: "tekton-chains",
			},
			Chain: v1alpha1.Chain{
				ChainProperties: v1alpha1.ChainProperties{
					Performance: v1alpha1.PerformanceProperties{
						PerformanceStatefulsetOrdinalsConfig: v1alpha1.PerformanceStatefulsetOrdinalsConfig{
							StatefulsetOrdinals: ptr.Bool(true),
						},
					},
				},
			},
		},
	}

	ctx := context.Background()
	manifest, err := common.Fetch("../../common/testdata/test-convert-chain-deployment-to-statefulset.yaml")
	if err != nil {
		t.Fatalf("Failed to fetch test data: %v", err)
	}

	extension := common.NoExtension(ctx)
	transformers := filterAndTransform(extension)
	result, err := transformers(ctx, &manifest, cr)
	if err != nil {
		t.Fatalf("Error applying transformers: %v", err)
	}

	foundStatefulSet := false
	for _, resource := range result.Resources() {
		if resource.GetKind() == "StatefulSet" && resource.GetName() == tektonChainsControllerName {
			foundStatefulSet = true

			sts := &appsv1.StatefulSet{}
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, sts); err != nil {
				t.Fatalf("Failed to convert resource to StatefulSet: %v", err)
			}

			if sts.Spec.Replicas == nil || *sts.Spec.Replicas != desiredReplicas {
				t.Errorf("Expected StatefulSet replicas to be %d, got %v", desiredReplicas, sts.Spec.Replicas)
			}

			if sts.Spec.ServiceName != tektonChainsServiceName {
				t.Errorf("Expected StatefulSet serviceName to be %s, got %s", tektonChainsServiceName, sts.Spec.ServiceName)
			}

			foundOrdinalEnv := false
			foundServiceEnv := false
			foundReplicaCountEnv := false
			if len(sts.Spec.Template.Spec.Containers) > 0 {
				for _, env := range sts.Spec.Template.Spec.Containers[0].Env {
					if env.Name == tektonChainsControllerStatefulControllerOrdinal {
						foundOrdinalEnv = true
					}
					if env.Name == tektonChainsControllerStatefulServiceName {
						foundServiceEnv = true
					}
					if env.Name == "STATEFUL_REPLICA_COUNT" {
						foundReplicaCountEnv = true
						if env.Value != "3" {
							t.Errorf("Expected STATEFUL_REPLICA_COUNT to be %q, got %q", "3", env.Value)
						}
					}
				}
			}

			if !foundOrdinalEnv {
				t.Errorf("Expected to find environment variable %s", tektonChainsControllerStatefulControllerOrdinal)
			}

			if !foundServiceEnv {
				t.Errorf("Expected to find environment variable %s", tektonChainsControllerStatefulServiceName)
			}

			if !foundReplicaCountEnv {
				t.Errorf("Expected to find environment variable STATEFUL_REPLICA_COUNT")
			}

			break
		}
	}

	if !foundStatefulSet {
		t.Error("Expected to find a StatefulSet in the transformed manifest, but none was found")
	}

	for _, resource := range result.Resources() {
		if resource.GetKind() == "Deployment" && resource.GetName() == tektonChainsControllerName {
			t.Error("Expected Deployment to be removed from manifest")
			break
		}
	}
}

func TestUpdateLeaderElectionConfigMapForChains(t *testing.T) {
	desiredBuckets := uint(5)
	cr := &v1alpha1.TektonChain{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "chains",
			Namespace: "tekton-pipelines",
		},
		Spec: v1alpha1.TektonChainSpec{
			CommonSpec: v1alpha1.CommonSpec{
				TargetNamespace: "tekton-chains",
			},
			Chain: v1alpha1.Chain{
				ChainProperties: v1alpha1.ChainProperties{
					Performance: v1alpha1.PerformanceProperties{
						PerformanceLeaderElectionConfig: v1alpha1.PerformanceLeaderElectionConfig{
							Buckets: &desiredBuckets,
						},
					},
				},
			},
		},
	}

	ctx := context.Background()
	manifest, err := common.Fetch("../../common/testdata/test-chain-leader-election-configmap.yaml")
	if err != nil {
		t.Fatalf("Failed to fetch test data: %v", err)
	}

	extension := common.NoExtension(ctx)
	transformers := filterAndTransform(extension)
	result, err := transformers(ctx, &manifest, cr)
	if err != nil {
		t.Fatalf("Error applying transformers: %v", err)
	}

	foundConfigMap := false
	for _, resource := range result.Resources() {
		if resource.GetKind() == "ConfigMap" && resource.GetName() == leaderElectionChainConfig {
			foundConfigMap = true

			cm := &corev1.ConfigMap{}
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, cm); err != nil {
				t.Fatalf("Failed to convert resource to ConfigMap: %v", err)
			}

			expectedBuckets := "5"
			if cm.Data["buckets"] != expectedBuckets {
				t.Errorf("Expected ConfigMap %s data[buckets] to be %q, got %q", leaderElectionChainConfig, expectedBuckets, cm.Data["buckets"])
			}
			break
		}
	}

	if !foundConfigMap {
		t.Errorf("Expected to find ConfigMap %s in the transformed manifest, but none was found", leaderElectionChainConfig)
	}
}

func TestKMSAuthOIDCTokenPathInChainsConfig(t *testing.T) {
	const (
		oidcPathKey      = "signers.kms.auth.oidc.path"
		oidcRoleKey      = "signers.kms.auth.oidc.role"
		oidcTokenPathKey = "signers.kms.auth.oidc.token-path"
	)

	// want lists the OIDC keys expected in chains-config; a key that is
	// missing from want must also be missing from the ConfigMap.
	tests := []struct {
		name      string
		tokenPath string
		want      map[string]string
	}{
		{
			name:      "token path set by the user is written to chains-config",
			tokenPath: "/var/run/secrets/tokens/vault-token",
			want: map[string]string{
				oidcPathKey:      "jwt",
				oidcRoleKey:      "chains",
				oidcTokenPathKey: "/var/run/secrets/tokens/vault-token",
			},
		},
		{
			name:      "unset token path is left out so that Chains uses its own default",
			tokenPath: "",
			want: map[string]string{
				oidcPathKey: "jwt",
				oidcRoleKey: "chains",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cr := &v1alpha1.TektonChain{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "chains",
					Namespace: "tekton-pipelines",
				},
				Spec: v1alpha1.TektonChainSpec{
					CommonSpec: v1alpha1.CommonSpec{
						TargetNamespace: "tekton-chains",
					},
					Chain: v1alpha1.Chain{
						ChainProperties: v1alpha1.ChainProperties{
							KMSAuthOIDCPath:      "jwt",
							KMSAuthOIDCRole:      "chains",
							KMSAuthOIDCTokenPath: tt.tokenPath,
						},
					},
				},
			}

			chainsConfig := unstructured.Unstructured{}
			chainsConfig.SetAPIVersion("v1")
			chainsConfig.SetKind("ConfigMap")
			chainsConfig.SetName(ChainsConfig)
			chainsConfig.SetNamespace("tekton-chains")

			manifest, err := mf.ManifestFrom(mf.Slice{chainsConfig})
			if err != nil {
				t.Fatalf("Failed to build test manifest: %v", err)
			}

			ctx := context.Background()
			extension := common.NoExtension(ctx)
			transformers := filterAndTransform(extension)
			result, err := transformers(ctx, &manifest, cr)
			if err != nil {
				t.Fatalf("Error applying transformers: %v", err)
			}

			foundConfigMap := false
			for _, resource := range result.Resources() {
				if resource.GetKind() == "ConfigMap" && resource.GetName() == ChainsConfig {
					foundConfigMap = true

					cm := &corev1.ConfigMap{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, cm); err != nil {
						t.Fatalf("Failed to convert resource to ConfigMap: %v", err)
					}

					for _, key := range []string{oidcPathKey, oidcRoleKey, oidcTokenPathKey} {
						got, found := cm.Data[key]
						want, wantFound := tt.want[key]
						if found != wantFound || got != want {
							t.Errorf("ConfigMap %s data[%q] = %q (present: %t), want %q (present: %t)", ChainsConfig, key, got, found, want, wantFound)
						}
					}
					break
				}
			}

			if !foundConfigMap {
				t.Errorf("Expected to find ConfigMap %s in the transformed manifest, but none was found", ChainsConfig)
			}
		})
	}
}
