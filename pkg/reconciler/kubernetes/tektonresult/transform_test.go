/*
Copyright 2023 The Tekton Authors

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

package tektonresult

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"testing"
	"time"

	mf "github.com/manifestival/manifestival"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	"gotest.tools/v3/assert"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"knative.dev/pkg/ptr"
)

func Test_enablePVCLogging(t *testing.T) {
	testData := path.Join("testdata", "api-deployment.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	deployment := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)
	logsAPI := true
	prop := v1alpha1.ResultsAPIProperties{
		LogsAPI:        &logsAPI,
		LogsType:       "File",
		LogsPath:       "logs",
		LoggingPVCName: "tekton-logs",
	}

	manifest, err = manifest.Transform(enablePVCLogging(prop))
	assert.NilError(t, err)

	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	assert.Equal(t, deployment.Spec.Template.Spec.Volumes[2].Name, "tekton-logs")
	assert.Equal(t, deployment.Spec.Template.Spec.Containers[0].VolumeMounts[2].Name, "tekton-logs")
}

func Test_updateApiConfig(t *testing.T) {
	testData := path.Join("testdata", "api-config.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	boolVal := true
	intVal := int64(12345)
	limit := uint(100)
	cm := &corev1.ConfigMap{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, cm)
	assert.NilError(t, err)
	bufferDuration := uint(20)
	spec := v1alpha1.TektonResultSpec{
		Result: v1alpha1.Result{

			LokiStackProperties: v1alpha1.LokiStackProperties{
				LokiStackName:      "foo",
				LokiStackNamespace: "bar",
			},
			ResultsAPIProperties: v1alpha1.ResultsAPIProperties{
				DBHost:                              "localhost",
				DBName:                              "test",
				ServerPort:                          &intVal,
				DBSSLMode:                           "enable",
				DBSSLRootCert:                       "/etc/tls/db/ca.crt",
				DBEnableAutoMigration:               &boolVal,
				TLSHostnameOverride:                 "localhostTest",
				AuthDisable:                         &boolVal,
				AuthImpersonate:                     &boolVal,
				PrometheusPort:                      &intVal,
				PrometheusHistogram:                 &boolVal,
				LogLevel:                            "warn",
				LogsAPI:                             &boolVal,
				LogsPath:                            "/logs/test",
				LogsType:                            "s3",
				LogsBufferSize:                      &intVal,
				StorageEmulatorHost:                 "http://localhost:9004",
				LoggingPluginForwarderDelayDuration: &bufferDuration,
				LoggingPluginQueryLimit:             &limit,
				LoggingPluginQueryParams:            "direction=asc&skip=0",
				LoggingPluginMultipartRegex:         `-%s`,
			},
		},
	}

	manifest, err = manifest.Transform(updateApiConfig(spec))
	assert.NilError(t, err)

	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, cm)
	assert.NilError(t, err)

	assert.Equal(t, cm.Data["config"], `DB_HOST=localhost
DB_PORT=5432
SERVER_PORT=12345
PROMETHEUS_PORT=12345
PROMETHEUS_HISTOGRAM=true
DB_NAME=test
DB_SSLMODE=enable
DB_SSLROOTCERT=/etc/tls/db/ca.crt
DB_ENABLE_AUTO_MIGRATION=true
TLS_HOSTNAME_OVERRIDE=localhostTest
TLS_PATH=/etc/tls
AUTH_DISABLE=true
AUTH_IMPERSONATE=true
LOG_LEVEL=warn
LOGGING_PLUGIN_API_URL=https://foo-gateway-http.bar.svc.cluster.local:8080
LOGGING_PLUGIN_FORWARDER_DELAY_DURATION=20
LOGGING_PLUGIN_NAMESPACE_KEY=kubernetes_namespace_name
LOGGING_PLUGIN_PROXY_PATH=/api/logs/v1/application
LOGGING_PLUGIN_STATIC_LABELS=log_type=application
LOGGING_PLUGIN_TLS_VERIFICATION_DISABLE=false
LOGGING_PLUGIN_TOKEN_PATH=/var/run/secrets/kubernetes.io/serviceaccount/token
LOGS_API=true
LOGS_TYPE=s3
LOGS_BUFFER_SIZE=12345
LOGS_PATH=/logs/test
LOGGING_PLUGIN_QUERY_LIMIT=100
LOGGING_PLUGIN_QUERY_PARAMS=direction=asc&skip=0
LOGGING_PLUGIN_MULTIPART_REGEX=-%s
STORAGE_EMULATOR_HOST=http://localhost:9004`)
}

func Test_GoogleCred(t *testing.T) {
	testData := []string{path.Join("testdata", "api-deployment-gcs.yaml"), path.Join("testdata", "api-deployment.yaml")}
	logsAPI := true
	for i := range testData {
		manifest, err := mf.ManifestFrom(mf.Recursive(testData[i]))
		assert.NilError(t, err)

		deployment := &appsv1.Deployment{}
		err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
		assert.NilError(t, err)
		prop := v1alpha1.ResultsAPIProperties{
			LogsAPI:            &logsAPI,
			LogsType:           "GCS",
			GCSCredsSecretName: "foo-test",
			GCSCredsSecretKey:  "bar-test",
		}

		manifest, err = manifest.Transform(populateGoogleCreds(prop))
		assert.NilError(t, err)

		err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
		assert.NilError(t, err)

		path := googleCredsPath + "/" + prop.GCSCredsSecretKey
		newEnv := corev1.EnvVar{
			Name:  googleAPPCredsEnvName,
			Value: path,
		}

		var i int
		for i = range deployment.Spec.Template.Spec.Containers {
			if deployment.Spec.Template.Spec.Containers[i].Name != apiContainerName {
				continue
			}
		}

		assert.Equal(t, deployment.Spec.Template.Spec.Volumes[2].Name, googleCredsVolName)
		assert.Equal(t, deployment.Spec.Template.Spec.Containers[i].VolumeMounts[2].Name, googleCredsVolName)
		assert.Equal(t, deployment.Spec.Template.Spec.Containers[i].Env[5], newEnv)
	}
}

func TestUpdateEnvWithSecretName(t *testing.T) {
	testData := path.Join("testdata", "api-deployment.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	secretName := "my_custom_secret"

	deployment := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)
	prop := v1alpha1.ResultsAPIProperties{
		SecretName: secretName,
	}

	manifest, err = manifest.Transform(updateEnvWithSecretName(prop))
	assert.NilError(t, err)

	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	containerFound := false
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name != apiContainerName {
			continue
		}
		containerFound = true

		// verify properties are present in env slice
		for _, propertyKey := range allowedPropertySecretKeys {
			envFound := false
			for _, _env := range container.Env {
				if _env.Name == propertyKey {
					envFound = true
					assert.Equal(t, propertyKey, _env.ValueFrom.SecretKeyRef.Key)
					assert.Equal(t, secretName, _env.ValueFrom.SecretKeyRef.Name)
					assert.Equal(t, true, *_env.ValueFrom.SecretKeyRef.Optional)
				}
			}
			assert.Equal(t, true, envFound, fmt.Sprintf("property not found in env:%s", propertyKey))
		}
	}
	assert.Equal(t, true, containerFound, "container not found")
}

func TestUpdateAPIEnv(t *testing.T) {
	testData := path.Join("testdata", "api-deployment-env.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	deployment := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	boolVal := true
	intVal := int64(12345)
	spec := v1alpha1.TektonResultSpec{
		Result: v1alpha1.Result{

			ResultsAPIProperties: v1alpha1.ResultsAPIProperties{
				DBHost:                "localhost",
				DBName:                "test",
				ServerPort:            &intVal,
				DBEnableAutoMigration: &boolVal,
				TLSHostnameOverride:   "localhostTest",
				AuthDisable:           &boolVal,
				LogLevel:              "warn",
				LogsAPI:               &boolVal,
				LogsPath:              "/logs/test",
				LogsType:              "S3",
				LogsBufferSize:        &intVal,
			},
		},
	}

	manifest, err = manifest.Transform(updateApiEnv(spec))
	assert.NilError(t, err)

	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	containerFound := false
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name != apiContainerName {
			continue
		}
		containerFound = true
		envFound := false
		for _, env := range container.Env {
			switch env.Name {
			case "LOGS_PATH":
				envFound = true
				assert.Equal(t, env.Value, "/logs/test")
			case "LOGS_TYPE":
				envFound = true
				assert.Equal(t, env.Value, "S3")
			case "SERVER_PORT":
				envFound = true
				assert.Equal(t, env.Value, "12345")
			case "AUTH_DISABLE":
				envFound = true
				assert.Equal(t, env.Value, "true")
			}
		}
		assert.Equal(t, true, envFound, "env not found")

	}
	assert.Equal(t, true, containerFound, "container not found")
}

func TestUpdateApiEnvDeterministicOrder(t *testing.T) {
	testData := path.Join("testdata", "api-deployment.yaml")
	boolVal := true
	intVal := int64(12345)
	spec := v1alpha1.TektonResultSpec{
		Result: v1alpha1.Result{
			ResultsAPIProperties: v1alpha1.ResultsAPIProperties{
				DBHost:                "localhost",
				DBName:                "test",
				ServerPort:            &intVal,
				DBEnableAutoMigration: &boolVal,
				AuthDisable:           &boolVal,
				LogLevel:              "warn",
				LogsAPI:               &boolVal,
				LogsPath:              "/logs/test",
				LogsType:              "S3",
				LogsBufferSize:        &intVal,
			},
		},
	}

	envNames := func() []string {
		manifest, err := mf.ManifestFrom(mf.Recursive(testData))
		assert.NilError(t, err)
		manifest, err = manifest.Transform(updateApiEnv(spec))
		assert.NilError(t, err)
		deployment := &appsv1.Deployment{}
		err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
		assert.NilError(t, err)
		for _, container := range deployment.Spec.Template.Spec.Containers {
			if container.Name != apiContainerName {
				continue
			}
			names := make([]string, 0, len(container.Env))
			for _, env := range container.Env {
				names = append(names, env.Name)
			}
			return names
		}
		t.Fatal("api container not found")
		return nil
	}

	first := envNames()
	for i := 0; i < 10; i++ {
		got := envNames()
		assert.DeepEqual(t, first, got)
	}
}

func TestUpdateEnvWithDBSecretName(t *testing.T) {
	testData := path.Join("testdata", "api-deployment.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	dbSecretName := "my_custom_secret"

	deployment := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)
	prop := v1alpha1.ResultsAPIProperties{
		DBSecretName:        dbSecretName,
		DBSecretUserKey:     "user1",
		DBSecretPasswordKey: "random-password",
	}

	manifest, err = manifest.Transform(updateEnvWithDBSecretName(prop))
	assert.NilError(t, err)

	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	containerFound := false
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name != apiContainerName {
			continue
		}
		containerFound = true
		// verify api container env reference custom db secret key and name
		for envKeyName := range ContainerEnvKeys {
			envFound := false
			for _, _env := range container.Env {
				if _env.Name == envKeyName {
					envFound = true
					assert.Equal(t, dbSecretName, _env.ValueFrom.SecretKeyRef.LocalObjectReference.Name)
				}
				if _env.Name == DB_USER {
					assert.Equal(t, "user1", _env.ValueFrom.SecretKeyRef.Key)
				}
				if _env.Name == DB_PASSWORD {
					assert.Equal(t, "random-password", _env.ValueFrom.SecretKeyRef.Key)
				}

			}
			assert.Equal(t, true, envFound, fmt.Sprintf("secret name %s not found in env:%s", dbSecretName, envKeyName))
		}

	}
	assert.Equal(t, true, containerFound, "container not found")
}

func Test_AddConfiguration(t *testing.T) {
	testData := path.Join("testdata", "api-deployment.yaml")
	manifest, err := mf.ManifestFrom(mf.Recursive(testData))
	assert.NilError(t, err)

	deployment := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	prop := v1alpha1.TektonResultSpec{
		Config: v1alpha1.Config{
			NodeSelector: map[string]string{
				"kubernetes.io/os": "linux",
				"node-type":        "compute",
			},
			Tolerations: []corev1.Toleration{
				{
					Key:      "node.kubernetes.io/not-ready",
					Operator: corev1.TolerationOpExists,
					Effect:   corev1.TaintEffectNoExecute,
				},
			},
			PriorityClassName: "system-cluster-critical",
		},
	}

	// Apply the AddConfiguration transformer
	manifest, err = manifest.Transform(common.AddConfiguration(prop.Config))
	assert.NilError(t, err)

	// Convert back to deployment to verify changes
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(manifest.Resources()[0].Object, deployment)
	assert.NilError(t, err)

	// Verify NodeSelector was applied
	assert.Equal(t, len(deployment.Spec.Template.Spec.NodeSelector), 2)
	assert.Equal(t, deployment.Spec.Template.Spec.NodeSelector["kubernetes.io/os"], "linux")
	assert.Equal(t, deployment.Spec.Template.Spec.NodeSelector["node-type"], "compute")

	// Verify Tolerations were applied
	assert.Equal(t, len(deployment.Spec.Template.Spec.Tolerations), 1)
	assert.Equal(t, deployment.Spec.Template.Spec.Tolerations[0].Key, "node.kubernetes.io/not-ready")
	assert.Equal(t, deployment.Spec.Template.Spec.Tolerations[0].Operator, corev1.TolerationOpExists)
	assert.Equal(t, deployment.Spec.Template.Spec.Tolerations[0].Effect, corev1.TaintEffectNoExecute)

	// Verify PriorityClassName was applied
	assert.Equal(t, deployment.Spec.Template.Spec.PriorityClassName, "system-cluster-critical")
}

func TestUpdateWatcherFlagsInDeployment(t *testing.T) {
	gracePeriod := metav1.Duration{Duration: 24 * time.Hour}
	checkOwner := false
	disableIncomplete := true
	storeDeadline := metav1.Duration{Duration: 10 * time.Minute}
	summaryLabels := "tekton.dev/pipeline"
	labelSelector := "app=foo,env=prod"

	watcher := &v1alpha1.ResultsWatcherProperties{
		CompletedRunGracePeriod:      &gracePeriod,
		CheckOwner:                   &checkOwner,
		DisableStoringIncompleteRuns: &disableIncomplete,
		StoreDeadline:                &storeDeadline,
		SummaryLabels:                &summaryLabels,
		LabelSelector:                &labelSelector,
	}

	depInput := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			Kind: "Deployment",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: resultWatcherDeployment,
		},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "tekton-results-watcher"},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: resultWatcherContainer,
							Args: []string{
								"-api_addr", "localhost:8080",
								"-check_owner=true",
								"-summary_labels", "old-value",
							},
						},
					},
				},
			},
		},
	}

	jsonBytes, err := json.Marshal(depInput)
	assert.NilError(t, err)
	ud := &unstructured.Unstructured{}
	err = json.Unmarshal(jsonBytes, ud)
	assert.NilError(t, err)

	transformer := updateWatcherFlagsInDeployment(watcher, resultWatcherDeployment, resultWatcherContainer)
	err = transformer(ud)
	assert.NilError(t, err)

	outDep := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep)
	assert.NilError(t, err)

	args := outDep.Spec.Template.Spec.Containers[0].Args
	assert.Equal(t, args[0], "-api_addr")
	assert.Equal(t, args[1], "localhost:8080")
	assert.Assert(t, containsArg(args, "-check_owner=false"))
	assert.Assert(t, containsArg(args, "-completed_run_grace_period=24h0m0s"))
	assert.Assert(t, containsArg(args, "-disable_storing_incomplete_runs=true"))
	assert.Assert(t, containsArg(args, "-store_deadline=10m0s"))
	assert.Assert(t, containsArg(args, "-summary_labels=tekton.dev/pipeline"))
	assert.Assert(t, containsArg(args, "-label_selector=app=foo,env=prod"))
	// Two-element form must not leave a stray value behind.
	assert.Assert(t, !containsArg(args, "old-value"))
	assert.Assert(t, !containsArg(args, "-summary_labels"))

	// Free-text values must be hashed into labels (not written raw).
	summaryLabelKey := resultWatcherDeployment + ".data.summary_labels"
	selectorLabelKey := resultWatcherDeployment + ".data.label_selector"
	assert.Assert(t, outDep.Spec.Template.Labels[summaryLabelKey] != "tekton.dev/pipeline")
	assert.Assert(t, outDep.Spec.Template.Labels[selectorLabelKey] != "app=foo,env=prod")
	assert.Equal(t, len(outDep.Spec.Template.Labels[summaryLabelKey]), 32)
	assert.Equal(t, len(outDep.Spec.Template.Labels[selectorLabelKey]), 32)
	assert.Equal(t, len(outDep.Spec.Template.Labels[resultWatcherDeployment+".data.check_owner"]), 32)

	// Changing a value must change the hash (forces pod restart).
	updatedSummary := "tekton.dev/task"
	watcher.SummaryLabels = &updatedSummary
	ud2 := &unstructured.Unstructured{}
	err = json.Unmarshal(jsonBytes, ud2)
	assert.NilError(t, err)
	err = updateWatcherFlagsInDeployment(watcher, resultWatcherDeployment, resultWatcherContainer)(ud2)
	assert.NilError(t, err)
	outDep2 := &appsv1.Deployment{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(ud2.Object, outDep2)
	assert.NilError(t, err)
	assert.Assert(t, outDep.Spec.Template.Labels[summaryLabelKey] != outDep2.Spec.Template.Labels[summaryLabelKey])
}

func TestUpdateWatcherFlagsInDeployment_NegativeDurationTwoElementForm(t *testing.T) {
	gracePeriod := metav1.Duration{Duration: 24 * time.Hour}
	watcher := &v1alpha1.ResultsWatcherProperties{
		CompletedRunGracePeriod: &gracePeriod,
	}

	depInput := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: resultWatcherDeployment},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "tekton-results-watcher"}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: resultWatcherContainer,
						Args: []string{
							"-completed_run_grace_period", "-1h",
							"-api_addr", "localhost:8080",
						},
					}},
				},
			},
		},
	}

	jsonBytes, err := json.Marshal(depInput)
	assert.NilError(t, err)
	ud := &unstructured.Unstructured{}
	assert.NilError(t, json.Unmarshal(jsonBytes, ud))
	assert.NilError(t, updateWatcherFlagsInDeployment(watcher, resultWatcherDeployment, resultWatcherContainer)(ud))

	outDep := &appsv1.Deployment{}
	assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
	args := outDep.Spec.Template.Spec.Containers[0].Args
	assert.Assert(t, containsArg(args, "-completed_run_grace_period=24h0m0s"))
	assert.Assert(t, containsArg(args, "-api_addr"))
	assert.Assert(t, containsArg(args, "localhost:8080"))
	assert.Assert(t, !containsArg(args, "-1h"))
	assert.Assert(t, !containsArg(args, "-completed_run_grace_period"))
}

func TestUpdateWatcherFlagsInDeployment_EmptySummaryLabelsClearsDefault(t *testing.T) {
	empty := ""
	watcher := &v1alpha1.ResultsWatcherProperties{
		SummaryLabels: &empty,
	}

	depInput := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: resultWatcherDeployment},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "tekton-results-watcher"}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: resultWatcherContainer,
						Args: []string{"-api_addr", "localhost:8080"},
					}},
				},
			},
		},
	}

	jsonBytes, err := json.Marshal(depInput)
	assert.NilError(t, err)
	ud := &unstructured.Unstructured{}
	assert.NilError(t, json.Unmarshal(jsonBytes, ud))
	assert.NilError(t, updateWatcherFlagsInDeployment(watcher, resultWatcherDeployment, resultWatcherContainer)(ud))

	outDep := &appsv1.Deployment{}
	assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
	assert.Assert(t, containsArg(outDep.Spec.Template.Spec.Containers[0].Args, "-summary_labels="))
}

func TestUpdateWatcherFlagsInDeployment_NoOp(t *testing.T) {
	depInput := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{
			Name: resultWatcherDeployment,
		},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "tekton-results-watcher"},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{Name: resultWatcherContainer, Args: []string{"-api_addr", "localhost:8080"}},
					},
				},
			},
		},
	}
	jsonBytes, err := json.Marshal(depInput)
	assert.NilError(t, err)

	t.Run("nil watcher", func(t *testing.T) {
		ud := &unstructured.Unstructured{}
		assert.NilError(t, json.Unmarshal(jsonBytes, ud))
		assert.NilError(t, updateWatcherFlagsInDeployment(nil, resultWatcherDeployment, resultWatcherContainer)(ud))
		outDep := &appsv1.Deployment{}
		assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
		assert.DeepEqual(t, outDep.Spec.Template.Spec.Containers[0].Args, []string{"-api_addr", "localhost:8080"})
	})

	t.Run("empty watcher", func(t *testing.T) {
		ud := &unstructured.Unstructured{}
		assert.NilError(t, json.Unmarshal(jsonBytes, ud))
		assert.NilError(t, updateWatcherFlagsInDeployment(&v1alpha1.ResultsWatcherProperties{}, resultWatcherDeployment, resultWatcherContainer)(ud))
		outDep := &appsv1.Deployment{}
		assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
		assert.DeepEqual(t, outDep.Spec.Template.Spec.Containers[0].Args, []string{"-api_addr", "localhost:8080"})
	})

	t.Run("wrong deployment name", func(t *testing.T) {
		ud := &unstructured.Unstructured{}
		assert.NilError(t, json.Unmarshal(jsonBytes, ud))
		checkOwner := true
		assert.NilError(t, updateWatcherFlagsInDeployment(&v1alpha1.ResultsWatcherProperties{CheckOwner: &checkOwner}, "other-deployment", resultWatcherContainer)(ud))
		outDep := &appsv1.Deployment{}
		assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
		assert.DeepEqual(t, outDep.Spec.Template.Spec.Containers[0].Args, []string{"-api_addr", "localhost:8080"})
	})

	t.Run("wrong container name", func(t *testing.T) {
		ud := &unstructured.Unstructured{}
		assert.NilError(t, json.Unmarshal(jsonBytes, ud))
		checkOwner := true
		assert.NilError(t, updateWatcherFlagsInDeployment(&v1alpha1.ResultsWatcherProperties{CheckOwner: &checkOwner}, resultWatcherDeployment, "other-container")(ud))
		outDep := &appsv1.Deployment{}
		assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(ud.Object, outDep))
		assert.DeepEqual(t, outDep.Spec.Template.Spec.Containers[0].Args, []string{"-api_addr", "localhost:8080"})
	})
}

func TestIsFlagValueToken(t *testing.T) {
	tests := []struct {
		name  string
		token string
		want  bool
	}{
		{name: "empty", token: "", want: true},
		{name: "plain value", token: "localhost:8080", want: true},
		{name: "negative duration", token: "-1h", want: true},
		{name: "negative number", token: "-42", want: true},
		{name: "single dash", token: "-", want: true},
		{name: "flag name", token: "-api_addr", want: false},
		{name: "long flag", token: "--foo", want: false},
		{name: "uppercase flag", token: "-API", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, isFlagValueToken(tt.token), tt.want)
		})
	}
}

func TestHashLabelValue(t *testing.T) {
	v1 := hashLabelValue("tekton.dev/pipeline")
	v2 := hashLabelValue("tekton.dev/task")
	assert.Equal(t, len(v1), 32)
	assert.Equal(t, len(v2), 32)
	assert.Equal(t, hashLabelValue("tekton.dev/pipeline"), v1)
	assert.Assert(t, v1 != v2)
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestUpdateStatefulSetOrdinalsForResults(t *testing.T) {
	fixtureReplicas := int32(3)
	cr := &v1alpha1.TektonResult{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "result",
			Namespace: "tekton-pipelines",
		},
		Spec: v1alpha1.TektonResultSpec{
			CommonSpec: v1alpha1.CommonSpec{
				TargetNamespace: "tekton-pipelines",
			},
			Result: v1alpha1.Result{
				Performance: v1alpha1.PerformanceProperties{
					PerformanceStatefulsetOrdinalsConfig: v1alpha1.PerformanceStatefulsetOrdinalsConfig{
						StatefulsetOrdinals: ptr.Bool(true),
					},
				},
			},
		},
	}

	ctx := context.Background()
	manifest, err := common.Fetch("../../common/testdata/test-convert-result-deployment-to-statefulset.yaml")
	if err != nil {
		t.Fatalf("Failed to fetch test data: %v", err)
	}

	r := &Reconciler{extension: common.NoExtension(ctx)}
	err = r.transform(ctx, &manifest, cr)
	if err != nil {
		t.Fatalf("Error applying transformers: %v", err)
	}

	foundStatefulSet := false
	for _, resource := range manifest.Resources() {
		if resource.GetKind() == "StatefulSet" && resource.GetName() == tektonResultWatcherName {
			foundStatefulSet = true

			sts := &appsv1.StatefulSet{}
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, sts); err != nil {
				t.Fatalf("Failed to convert resource to StatefulSet: %v", err)
			}

			if sts.Spec.Replicas == nil || *sts.Spec.Replicas != fixtureReplicas {
				t.Errorf("Expected StatefulSet replicas to be %d, got %v", fixtureReplicas, sts.Spec.Replicas)
			}

			if sts.Spec.ServiceName != tektonResultWatcherServiceName {
				t.Errorf("Expected StatefulSet serviceName to be %s, got %s", tektonResultWatcherServiceName, sts.Spec.ServiceName)
			}

			foundOrdinalEnv := false
			foundServiceEnv := false
			for _, container := range sts.Spec.Template.Spec.Containers {
				for _, env := range container.Env {
					if env.Name == tektonResultWatcherStatefulControllerOrdinal {
						foundOrdinalEnv = true
						if env.ValueFrom == nil || env.ValueFrom.FieldRef == nil || env.ValueFrom.FieldRef.FieldPath != "metadata.name" {
							t.Errorf("Expected %s to use fieldRef metadata.name", tektonResultWatcherStatefulControllerOrdinal)
						}
					}
					if env.Name == tektonResultWatcherStatefulServiceName {
						foundServiceEnv = true
						if env.Value != tektonResultWatcherServiceName {
							t.Errorf("Expected %s value to be %s, got %s", tektonResultWatcherStatefulServiceName, tektonResultWatcherServiceName, env.Value)
						}
					}
				}
			}

			if !foundOrdinalEnv {
				t.Errorf("Expected to find environment variable %s", tektonResultWatcherStatefulControllerOrdinal)
			}

			if !foundServiceEnv {
				t.Errorf("Expected to find environment variable %s", tektonResultWatcherStatefulServiceName)
			}

			break
		}
	}

	if !foundStatefulSet {
		t.Error("Expected to find a StatefulSet in the transformed manifest, but none was found")
	}

	for _, resource := range manifest.Resources() {
		if resource.GetKind() == "Deployment" && resource.GetName() == tektonResultWatcherName {
			t.Error("Expected Deployment to be removed from manifest")
			break
		}
	}
}

func TestUpdateApiConfigNewFields(t *testing.T) {
	idle := int64(4)
	workers := int64(8)
	limit := int64(25)
	port := int64(6061)
	timestamps := true
	profiling := true
	converter := true
	spec := v1alpha1.TektonResultSpec{
		Result: v1alpha1.Result{
			ResultsAPIProperties: v1alpha1.ResultsAPIProperties{
				DBMaxIdleConnections:      &idle,
				SQLLogLevel:               "info",
				TLSMinVersion:             "1.2",
				TLSCipherSuites:           "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
				TLSCurvePreferences:       "X25519,P256",
				FeatureGates:              "PartialResponse=true",
				GRPCWorkerPool:            &workers,
				LogsTimestamps:            &timestamps,
				Profiling:                 &profiling,
				ProfilingPort:             &port,
				ConverterEnable:           &converter,
				ConverterDBLimit:          &limit,
				LoggingPluginContainerKey: "kubernetes.container_name",
			},
		},
	}

	// DB_MAX_OPEN_CONNECTIONS is intentionally unset and must keep its default.
	input := strings.Join([]string{
		"DB_MAX_IDLE_CONNECTIONS=10",
		"DB_MAX_OPEN_CONNECTIONS=10",
		"SQL_LOG_LEVEL=warn",
		"TLS_PATH=/etc/tls",
		"TLS_MIN_VERSION=",
		"TLS_CIPHER_SUITES=",
		"TLS_CURVE_PREFERENCES=",
		"FEATURE_GATES=",
		"GRPC_WORKER_POOL=2",
		"LOGS_TIMESTAMPS=false",
		"PROFILING=false",
		"PROFILING_PORT=6060",
		"CONVERTER_ENABLE=false",
		"CONVERTER_DB_LIMIT=50",
		"LOGGING_PLUGIN_CONTAINER_KEY=",
		"K8S_QPS=5",
	}, "\n")
	cm := configMapWith(t, input)
	assert.NilError(t, updateApiConfig(spec)(cm))

	got := configText(t, cm)
	assert.Equal(t, got, strings.Join([]string{
		"DB_MAX_IDLE_CONNECTIONS=4",
		"DB_MAX_OPEN_CONNECTIONS=10",
		"SQL_LOG_LEVEL=info",
		"TLS_PATH=/etc/tls",
		"TLS_MIN_VERSION=1.2",
		"TLS_CIPHER_SUITES=TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
		"TLS_CURVE_PREFERENCES=X25519,P256",
		"FEATURE_GATES=PartialResponse=true",
		"GRPC_WORKER_POOL=8",
		"LOGS_TIMESTAMPS=true",
		"PROFILING=true",
		"PROFILING_PORT=6061",
		"CONVERTER_ENABLE=true",
		"CONVERTER_DB_LIMIT=25",
		"LOGGING_PLUGIN_CONTAINER_KEY=kubernetes.container_name",
		"K8S_QPS=5",
	}, "\n"))
}

func TestUpdateApiEnvNewFields(t *testing.T) {
	idle := int64(4)
	open := int64(16)
	workers := int64(8)
	limit := int64(25)
	port := int64(6061)
	timestamps := false
	profiling := true
	converter := false
	spec := v1alpha1.TektonResultSpec{
		Result: v1alpha1.Result{
			ResultsAPIProperties: v1alpha1.ResultsAPIProperties{
				// Keep the existing DB_HOST env. An internal DB would overwrite it.
				IsExternalDB:              true,
				DBMaxIdleConnections:      &idle,
				DBMaxOpenConnections:      &open,
				SQLLogLevel:               "error",
				TLSMinVersion:             "1.3",
				FeatureGates:              "PartialResponse=true",
				GRPCWorkerPool:            &workers,
				LogsTimestamps:            &timestamps,
				Profiling:                 &profiling,
				ProfilingPort:             &port,
				ConverterEnable:           &converter,
				ConverterDBLimit:          &limit,
				LoggingPluginContainerKey: "kubernetes.container_name",
			},
		},
	}

	dep := deploymentWith(t, deploymentAPI, []corev1.Container{
		{Name: "sidecar", Env: []corev1.EnvVar{{Name: "UNRELATED", Value: "keep"}}},
		{Name: apiContainerName, Env: []corev1.EnvVar{{Name: "DB_HOST", Value: "postgres"}}},
	})
	assert.NilError(t, updateApiEnv(spec)(dep))

	containers := deploymentContainers(t, dep)
	assert.Equal(t, containers[0].Env[0].Name, "UNRELATED")
	assert.Equal(t, containers[0].Env[0].Value, "keep")
	assert.Equal(t, len(containers[0].Env), 1)

	got := envMap(containers[1].Env)
	assert.Equal(t, got["DB_HOST"], "postgres")
	assert.Equal(t, got["DB_MAX_IDLE_CONNECTIONS"], "4")
	assert.Equal(t, got["DB_MAX_OPEN_CONNECTIONS"], "16")
	assert.Equal(t, got["SQL_LOG_LEVEL"], "error")
	assert.Equal(t, got["TLS_MIN_VERSION"], "1.3")
	assert.Equal(t, got["FEATURE_GATES"], "PartialResponse=true")
	assert.Equal(t, got["GRPC_WORKER_POOL"], "8")
	assert.Equal(t, got["LOGS_TIMESTAMPS"], "false")
	assert.Equal(t, got["PROFILING"], "true")
	assert.Equal(t, got["PROFILING_PORT"], "6061")
	assert.Equal(t, got["CONVERTER_ENABLE"], "false")
	assert.Equal(t, got["CONVERTER_DB_LIMIT"], "25")
	assert.Equal(t, got["LOGGING_PLUGIN_CONTAINER_KEY"], "kubernetes.container_name")

	// A second pass must not append the same names again.
	before := len(deploymentContainers(t, dep)[1].Env)
	assert.NilError(t, updateApiEnv(spec)(dep))
	assert.Equal(t, len(deploymentContainers(t, dep)[1].Env), before)
}

func TestUpdateApiEnvOmitsUnsetFields(t *testing.T) {
	spec := v1alpha1.TektonResultSpec{}
	dep := deploymentWith(t, deploymentAPI, []corev1.Container{{
		Name: apiContainerName,
		Env:  []corev1.EnvVar{{Name: "DB_HOST", Value: "postgres"}},
	}})
	assert.NilError(t, updateApiEnv(spec)(dep))
	got := envMap(deploymentContainers(t, dep)[0].Env)
	for _, name := range []string{
		"DB_MAX_IDLE_CONNECTIONS",
		"DB_MAX_OPEN_CONNECTIONS",
		"SQL_LOG_LEVEL",
		"TLS_PATH",
		"TLS_MIN_VERSION",
		"TLS_CIPHER_SUITES",
		"TLS_CURVE_PREFERENCES",
		"FEATURE_GATES",
		"GRPC_WORKER_POOL",
		"LOGS_TIMESTAMPS",
		"PROFILING",
		"PROFILING_PORT",
		"CONVERTER_ENABLE",
		"CONVERTER_DB_LIMIT",
		"LOGGING_PLUGIN_JSON_MAP",
		"LOGGING_PLUGIN_LINE_FORMAT",
		"K8S_QPS",
		"K8S_BURST",
	} {
		_, ok := got[name]
		assert.Equal(t, ok, false, name)
	}
}

func TestApplyResultAPIPerformance(t *testing.T) {
	qps := float32(40.9)
	burst := 80
	perf := v1alpha1.PerformanceProperties{}
	perf.KubeApiQPS = &qps
	perf.KubeApiBurst = &burst

	dep := deploymentWith(t, deploymentAPI, []corev1.Container{
		{Name: resultWatcherContainer, Env: []corev1.EnvVar{{Name: "K8S_QPS", Value: "1"}}},
		{Name: apiContainerName, Env: []corev1.EnvVar{{Name: "K8S_QPS", Value: "5"}, {Name: "DB_HOST", Value: "postgres"}}},
	})
	assert.NilError(t, applyResultAPIPerformance(perf)(dep))
	containers := deploymentContainers(t, dep)
	assert.Equal(t, containers[0].Env[0].Value, "1")
	apiEnv := envMap(containers[1].Env)
	assert.Equal(t, apiEnv["K8S_QPS"], "40")
	assert.Equal(t, apiEnv["K8S_BURST"], "80")
	assert.Equal(t, apiEnv["DB_HOST"], "postgres")
	assert.Equal(t, countEnv(containers[1].Env, "K8S_QPS"), 1)
	assert.Equal(t, countEnv(containers[1].Env, "K8S_BURST"), 1)

	cm := configMapWith(t, strings.Join([]string{"K8S_QPS=5", "K8S_BURST=10", "LOG_LEVEL=info"}, "\n"))
	assert.NilError(t, applyResultAPIPerformance(perf)(cm))
	assert.Equal(t, configText(t, cm), strings.Join([]string{"K8S_QPS=40", "K8S_BURST=80", "LOG_LEVEL=info"}, "\n"))

	// The watcher deployment gets -qps and -burst, not the Pipeline flag names.
	watcher := deploymentWith(t, resultWatcherDeployment, []corev1.Container{{
		Name: resultWatcherContainer,
		Args: []string{"-api_addr=localhost:8080", "-qps=5"},
	}})
	assert.NilError(t, applyResultAPIPerformance(perf)(watcher))
	watcherContainers := deploymentContainers(t, watcher)
	assert.Equal(t, len(watcherContainers[0].Env), 0)
	assert.Equal(t, strings.Join(watcherContainers[0].Args, " "), "-api_addr=localhost:8080 -qps=40.9 -burst=80")

	// A different deployment and configmap are left alone.
	other := deploymentWith(t, "something-else", []corev1.Container{{
		Name: resultWatcherContainer,
		Args: []string{"-qps=5"},
	}})
	assert.NilError(t, applyResultAPIPerformance(perf)(other))
	assert.Equal(t, strings.Join(deploymentContainers(t, other)[0].Args, " "), "-qps=5")

	otherCM := &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: "something-else"},
		Data:       map[string]string{"config": "K8S_QPS=5"},
	}
	u := toUnstructured(t, otherCM)
	assert.NilError(t, applyResultAPIPerformance(perf)(u))
	assert.Equal(t, configText(t, u), "K8S_QPS=5")
}

func TestApplyResultAPIPerformancePartialAndEmpty(t *testing.T) {
	qps := float32(25)
	onlyQPS := v1alpha1.PerformanceProperties{}
	onlyQPS.KubeApiQPS = &qps
	dep := deploymentWith(t, deploymentAPI, []corev1.Container{{Name: apiContainerName}})
	assert.NilError(t, applyResultAPIPerformance(onlyQPS)(dep))
	got := envMap(deploymentContainers(t, dep)[0].Env)
	assert.Equal(t, got["K8S_QPS"], "25")
	_, hasBurst := got["K8S_BURST"]
	assert.Equal(t, hasBurst, false)

	burst := 15
	onlyBurst := v1alpha1.PerformanceProperties{}
	onlyBurst.KubeApiBurst = &burst
	cm := configMapWith(t, strings.Join([]string{"LOG_LEVEL=info", "K8S_BURST=10"}, "\n"))
	assert.NilError(t, applyResultAPIPerformance(onlyBurst)(cm))
	assert.Equal(t, configText(t, cm), strings.Join([]string{"LOG_LEVEL=info", "K8S_BURST=15"}, "\n"))

	empty := deploymentWith(t, deploymentAPI, []corev1.Container{{
		Name: apiContainerName,
		Env:  []corev1.EnvVar{{Name: "K8S_QPS", Value: "5"}},
	}})
	assert.NilError(t, applyResultAPIPerformance(v1alpha1.PerformanceProperties{})(empty))
	assert.Equal(t, deploymentContainers(t, empty)[0].Env[0].Value, "5")
	assert.Equal(t, len(deploymentContainers(t, empty)[0].Env), 1)
}

func toUnstructured(t *testing.T, obj interface{}) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	assert.NilError(t, err)
	return &unstructured.Unstructured{Object: m}
}

func configMapWith(t *testing.T, config string) *unstructured.Unstructured {
	t.Helper()
	u := toUnstructured(t, &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: configAPI},
		Data:       map[string]string{"config": config},
	})
	u.SetAPIVersion("v1")
	u.SetKind("ConfigMap")
	u.SetName(configAPI)
	return u
}

func deploymentWith(t *testing.T, name string, containers []corev1.Container) *unstructured.Unstructured {
	t.Helper()
	u := toUnstructured(t, &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{Containers: containers},
			},
		},
	})
	u.SetAPIVersion("apps/v1")
	u.SetKind("Deployment")
	u.SetName(name)
	return u
}

func configText(t *testing.T, u *unstructured.Unstructured) string {
	t.Helper()
	cm := &corev1.ConfigMap{}
	assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, cm))
	return cm.Data["config"]
}

func deploymentContainers(t *testing.T, u *unstructured.Unstructured) []corev1.Container {
	t.Helper()
	dep := &appsv1.Deployment{}
	assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep))
	return dep.Spec.Template.Spec.Containers
}

func envMap(envs []corev1.EnvVar) map[string]string {
	out := make(map[string]string, len(envs))
	for _, env := range envs {
		out[env.Name] = env.Value
	}
	return out
}

func countEnv(envs []corev1.EnvVar, name string) int {
	n := 0
	for _, env := range envs {
		if env.Name == name {
			n++
		}
	}
	return n
}

func TestUpdateEnvWithDBSecretNameOnJob(t *testing.T) {
	watcher := deploymentWith(t, resultWatcherDeployment, []corev1.Container{{
		Name: "watcher",
		Env:  []corev1.EnvVar{{Name: DB_USER, Value: "keep"}},
	}})
	manifest, err := mf.ManifestFrom(mf.Slice([]unstructured.Unstructured{
		*toUnstructured(t, dbMigrateJob()),
		*watcher,
	}))
	assert.NilError(t, err)

	updated, err := manifest.Transform(updateEnvWithDBSecretName(v1alpha1.ResultsAPIProperties{
		DBSecretName:        "my_custom_secret",
		DBSecretUserKey:     "user1",
		DBSecretPasswordKey: "random-password",
	}))
	assert.NilError(t, err)

	job := jobFrom(t, updated, "tekton-results-db-migrate")
	env := job.Spec.Template.Spec.Containers[0].Env
	assert.Equal(t, "my_custom_secret", env[0].ValueFrom.SecretKeyRef.Name)
	assert.Equal(t, "user1", env[0].ValueFrom.SecretKeyRef.Key)
	assert.Equal(t, "random-password", env[1].ValueFrom.SecretKeyRef.Key)
	assert.Equal(t, "POSTGRES_USER", ContainerEnvKeys[DB_USER])
	assert.Equal(t, "POSTGRES_PASSWORD", ContainerEnvKeys[DB_PASSWORD])
	assert.Equal(t, "keep", deploymentContainers(t, &updated.Resources()[1])[0].Env[0].Value)
}

func TestStripJobTTL(t *testing.T) {
	job := toUnstructured(t, dbMigrateJob())
	assert.NilError(t, unstructured.SetNestedField(job.Object, int64(21600), "spec", "ttlSecondsAfterFinished"))
	dep := deploymentWith(t, deploymentAPI, nil)
	assert.NilError(t, unstructured.SetNestedField(dep.Object, int64(21600), "spec", "ttlSecondsAfterFinished"))

	manifest, err := mf.ManifestFrom(mf.Slice([]unstructured.Unstructured{*job, *dep}))
	assert.NilError(t, err)
	updated, err := manifest.Transform(stripJobTTL)
	assert.NilError(t, err)

	_, found, err := unstructured.NestedFieldNoCopy(updated.Resources()[0].Object, "spec", "ttlSecondsAfterFinished")
	assert.NilError(t, err)
	assert.Equal(t, false, found)
	kept, _, err := unstructured.NestedInt64(updated.Resources()[1].Object, "spec", "ttlSecondsAfterFinished")
	assert.NilError(t, err)
	assert.Equal(t, int64(21600), kept)
}

func TestCopyDBCAToJobs(t *testing.T) {
	props := v1alpha1.ResultsAPIProperties{DBSSLMode: "verify-full", DBSSLRootCert: "/etc/tls/db/ca.crt"}
	updated := copyCA(t, props)
	job := jobFrom(t, updated, "tekton-results-db-migrate")
	assert.Equal(t, "config", job.Spec.Template.Spec.Volumes[0].Name)
	assert.Equal(t, "db-ca", job.Spec.Template.Spec.Volumes[1].Name)
	assert.Equal(t, "/etc/tls/db", job.Spec.Template.Spec.Containers[0].VolumeMounts[1].MountPath)

	err := copyDBCAToJobs(&updated, props)
	assert.NilError(t, err)
	job = jobFrom(t, updated, "tekton-results-db-migrate")
	assert.Equal(t, 2, len(job.Spec.Template.Spec.Volumes))

	for _, mode := range []string{"require", "verify-ca"} {
		job = jobFrom(t, copyCA(t, v1alpha1.ResultsAPIProperties{DBSSLMode: mode, DBSSLRootCert: props.DBSSLRootCert}), "tekton-results-db-migrate")
		assert.Equal(t, "db-ca", job.Spec.Template.Spec.Volumes[1].Name)
	}
	job = jobFrom(t, copyCA(t, v1alpha1.ResultsAPIProperties{DBSSLMode: "disable", DBSSLRootCert: props.DBSSLRootCert}), "tekton-results-db-migrate")
	assert.Equal(t, 1, len(job.Spec.Template.Spec.Volumes))

	bad := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]interface{}{"name": deploymentAPI},
		"spec":       "not-an-object",
	}}
	manifest, err := mf.ManifestFrom(mf.Slice([]unstructured.Unstructured{bad, *toUnstructured(t, dbMigrateJob())}))
	assert.NilError(t, err)
	assert.Assert(t, copyDBCAToJobs(&manifest, props) != nil)
}

func copyCA(t *testing.T, props v1alpha1.ResultsAPIProperties) mf.Manifest {
	t.Helper()
	job := dbMigrateJob()
	job.Spec.Template.Spec.Volumes = []corev1.Volume{{
		Name:         "config",
		VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
	}}
	job.Spec.Template.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{
		Name: "config", MountPath: "/etc/tekton/results",
	}}
	api := toUnstructured(t, &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: deploymentAPI},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: apiContainerName,
				VolumeMounts: []corev1.VolumeMount{
					{Name: "tls", MountPath: "/etc/tls", ReadOnly: true},
					{Name: "db-ca", MountPath: "/etc/tls/db", ReadOnly: true},
				},
			}},
			Volumes: []corev1.Volume{
				{Name: "tls", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "tekton-results-tls"}}},
				{Name: "db-ca", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "db-ca"}}},
			},
		}}},
	})
	manifest, err := mf.ManifestFrom(mf.Slice([]unstructured.Unstructured{*api, *toUnstructured(t, job)}))
	assert.NilError(t, err)
	assert.NilError(t, copyDBCAToJobs(&manifest, props))
	return manifest
}

func dbMigrateJob() *batchv1.Job {
	return &batchv1.Job{
		TypeMeta:   metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{Name: "tekton-results-db-migrate"},
		Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name: "db-migrate",
				Env: []corev1.EnvVar{
					{Name: DB_USER, ValueFrom: secretEnv("tekton-results-postgres", "POSTGRES_USER")},
					{Name: DB_PASSWORD, ValueFrom: secretEnv("tekton-results-postgres", "POSTGRES_PASSWORD")},
				},
			}},
		}}},
	}
}

func secretEnv(name, key string) *corev1.EnvVarSource {
	return &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: name},
		Key:                  key,
	}}
}

func jobFrom(t *testing.T, manifest mf.Manifest, name string) *batchv1.Job {
	t.Helper()
	for _, resource := range manifest.Resources() {
		if resource.GetName() != name {
			continue
		}
		job := &batchv1.Job{}
		assert.NilError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, job))
		return job
	}
	t.Fatalf("job %s not found", name)
	return nil
}
