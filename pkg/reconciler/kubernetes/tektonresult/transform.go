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
	"crypto/sha256"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"

	mf "github.com/manifestival/manifestival"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"knative.dev/pkg/ptr"
)

const (
	// Results ConfigMap
	configAPI                         = "tekton-results-api-config"
	deploymentAPI                     = "tekton-results-api"
	configINFO                        = "tekton-results-info"
	configMetrics                     = "tekton-results-config-observability"
	configPostgresDB                  = "tekton-results-postgres"
	pvcLoggingVolume                  = "tekton-logs"
	apiContainerName                  = "api"
	retentionPolicyAgentContainerName = "retention-policy-agent"
	watcherContainerName              = "watcher"
	googleAPPCredsEnvName             = "GOOGLE_APPLICATION_CREDENTIALS"
	googleCredsVolName                = "google-creds"
	googleCredsPath                   = "/creds/google"

	loggingProxyPath              = "LOGGING_PLUGIN_PROXY_PATH"
	loggingAPIURL                 = "LOGGING_PLUGIN_API_URL"
	loggingTokenPath              = "LOGGING_PLUGIN_TOKEN_PATH"
	loggingNamespaceKey           = "LOGGING_PLUGIN_NAMESPACE_KEY"
	loggingStaticLabels           = "LOGGING_PLUGIN_STATIC_LABELS"
	loggingForwarderDelayDuration = "LOGGING_PLUGIN_FORWARDER_DELAY_DURATION"
	logsAPIKey                    = "LOGS_API"
	logsTypeKey                   = "LOGS_TYPE"

	resultAPIDeployment                          = "tekton-results-api"
	resultWatcherDeployment                      = "tekton-results-watcher"
	resultWatcherContainer                       = "watcher"
	tektonResultWatcherName                      = "tekton-results-watcher"
	tektonResultWatcherServiceName               = "tekton-results-watcher"
	tektonResultWatcherStatefulServiceName       = "STATEFUL_SERVICE_NAME"
	tektonResultWatcherStatefulControllerOrdinal = "STATEFUL_CONTROLLER_ORDINAL"
	tektonResultleaderElectionConfig             = "tekton-results-config-leader-election"
)

var (
	resultDeployementNames = []string{resultAPIDeployment, resultWatcherDeployment}
	// allowed property secret keys
	allowedPropertySecretKeys = []string{
		"S3_BUCKET_NAME",
		"S3_ENDPOINT",
		"S3_HOSTNAME_IMMUTABLE",
		"S3_REGION",
		"S3_ACCESS_KEY_ID",
		"S3_SECRET_ACCESS_KEY",
		"S3_MULTI_PART_SIZE",
	}
	DB_USER     = "DB_USER"
	DB_PASSWORD = "DB_PASSWORD"
	// maps container env key with db secret key
	ContainerEnvKeys = map[string]string{
		DB_USER:     "POSTGRES_USER",
		DB_PASSWORD: "POSTGRES_PASSWORD",
	}
)

// transform mutates the passed manifest to one with common, component
// and platform transformations applied
func (r *Reconciler) transform(ctx context.Context, manifest *mf.Manifest, comp v1alpha1.TektonComponent) error {
	instance := comp.(*v1alpha1.TektonResult)
	resultImgs := common.ToLowerCaseKeys(common.ImagesFromEnv(common.ResultsImagePrefix))

	targetNs := comp.GetSpec().GetTargetNamespace()
	filterExternalDB(instance, manifest)
	extra := []mf.Transformer{
		common.InjectOperandNameLabelOverwriteExisting(v1alpha1.OperandTektoncdResults),
		common.ApplyProxySettings,
		common.ReplaceNamespaceInDeploymentArgs([]string{resultWatcherDeployment}, targetNs),
		common.ReplaceNamespaceInDeploymentEnv(resultDeployementNames, targetNs),
		updateApiConfig(instance.Spec),
		updateApiEnv(instance.Spec),
		applyResultAPIPerformance(instance.Spec.Performance),
		enablePVCLogging(instance.Spec.ResultsAPIProperties),
		updateEnvWithSecretName(instance.Spec.ResultsAPIProperties),
		updateEnvWithDBSecretName(instance.Spec.ResultsAPIProperties),
		populateGoogleCreds(instance.Spec.ResultsAPIProperties),
		common.AddDeploymentRestrictedPSA(),
		common.AddConfiguration(instance.Spec.Config),
		common.AddStatefulSetRestrictedPSA(),
		common.DeploymentImages(resultImgs),
		stripJobTTL,
		common.JobImages(resultImgs),
		common.AddJobRestrictedPSA(),
		common.DeploymentEnvVarKubernetesMinVersion(),
		common.StatefulSetImages(resultImgs),
		common.AddConfigMapValues(tektonResultleaderElectionConfig, instance.Spec.Performance.PerformanceLeaderElectionConfig),
		// The shared helper names flags from the CRD json tags. The Results
		// watcher accepts -qps and -burst, and exits if it sees -kube-api-qps
		// or -kube-api-burst. Those two values are applied below.
		common.UpdatePerformanceFlagsInDeploymentAndLeaderConfigMap(performanceWithoutClientFlags(instance.Spec.Performance), tektonResultleaderElectionConfig, resultWatcherDeployment, resultWatcherContainer),
		updateWatcherFlagsInDeployment(&instance.Spec.Watcher, resultWatcherDeployment, resultWatcherContainer),
		// Note: PostgreSQL upgrade transformer is NOT needed for Kubernetes
	}

	if instance.Spec.Performance.StatefulsetOrdinals != nil && *instance.Spec.Performance.StatefulsetOrdinals {
		extra = append(extra,
			common.ConvertDeploymentToStatefulSet(tektonResultWatcherName, tektonResultWatcherServiceName),
			common.AddStatefulEnvVars(tektonResultWatcherName, tektonResultWatcherServiceName, tektonResultWatcherStatefulServiceName, tektonResultWatcherStatefulControllerOrdinal),
		)
	}

	extra = append(extra, r.extension.Transformers(instance)...)
	err := common.Transform(ctx, manifest, instance, extra...)
	if err != nil {
		return err
	}

	// additional options transformer
	// always execute as last transformer, so that the values in options will be final update values on the manifests
	if err := common.ExecuteAdditionalOptionsTransformer(ctx, manifest, instance.Spec.GetTargetNamespace(), instance.Spec.Options); err != nil {
		return err
	}
	// spec.options can add the DB CA volume to the API Deployment.
	// There is no jobs entry in AdditionalOptions, so copy that volume onto Jobs here.
	return copyDBCAToJobs(manifest, instance.Spec.ResultsAPIProperties)
}

func enablePVCLogging(p v1alpha1.ResultsAPIProperties) mf.Transformer {
	return func(u *unstructured.Unstructured) error {
		if p.LogsAPI == nil || !*p.LogsAPI || p.LoggingPVCName == "" || p.LogsPath == "" || u.GetKind() != "Deployment" || u.GetName() != deploymentAPI {
			return nil
		}

		d := &appsv1.Deployment{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, d)
		if err != nil {
			return err
		}

		updatePVC := true
		for i := 0; i < len(d.Spec.Template.Spec.Containers[0].VolumeMounts); i++ {
			if d.Spec.Template.Spec.Containers[0].VolumeMounts[i].Name == pvcLoggingVolume {
				d.Spec.Template.Spec.Containers[0].VolumeMounts[i] = corev1.VolumeMount{
					Name:      pvcLoggingVolume,
					MountPath: p.LogsPath,
				}
				updatePVC = false
			}
		}
		if updatePVC {
			d.Spec.Template.Spec.Containers[0].VolumeMounts = append(
				d.Spec.Template.Spec.Containers[0].VolumeMounts,
				corev1.VolumeMount{Name: pvcLoggingVolume,
					MountPath: p.LogsPath,
				})
		}

		updatePVC = true
		vol := corev1.Volume{
			Name: pvcLoggingVolume,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: p.LoggingPVCName,
				},
			},
		}
		for i := 0; i < len(d.Spec.Template.Spec.Volumes); i++ {
			if d.Spec.Template.Spec.Volumes[i].Name == pvcLoggingVolume {
				d.Spec.Template.Spec.Volumes[i] = vol
				updatePVC = false
			}
		}
		if updatePVC {
			d.Spec.Template.Spec.Volumes = append(d.Spec.Template.Spec.Volumes, vol)
		}

		unstrObj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(d)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(unstrObj)

		return nil
	}
}

func updateApiConfig(s v1alpha1.TektonResultSpec) mf.Transformer {
	p := s.ResultsAPIProperties

	return func(u *unstructured.Unstructured) error {

		kind := strings.ToLower(u.GetKind())
		if kind != "configmap" {
			return nil
		}

		if u.GetName() != configAPI {
			return nil
		}

		cm := &corev1.ConfigMap{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, cm)
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}

		values := reflect.ValueOf(p)
		types := values.Type()
		prop := make(map[string]string)

		applyLokiStackConfig(prop, s.LokiStackProperties)

		if !s.IsExternalDB {
			prop["DB_HOST"] = "tekton-results-postgres-service." + s.TargetNamespace + ".svc.cluster.local"
		}

		for i := 0; i < values.NumField(); i++ {
			key := strings.Split(types.Field(i).Tag.Get("json"), ",")[0]
			if key == "" {
				continue
			}
			ukey := strings.ToUpper(key)

			if values.Field(i).Kind() == reflect.Bool {
				prop[ukey] = strconv.FormatBool(values.Field(i).Bool())
				continue
			}

			if values.Field(i).Kind() == reflect.Int64 {
				prop[ukey] = strconv.FormatInt(values.Field(i).Int(), 10)
				continue
			}

			if values.Field(i).Kind() == reflect.Uint64 {
				prop[ukey] = strconv.FormatUint(values.Field(i).Uint(), 10)
				continue
			}

			if values.Field(i).Kind() == reflect.Ptr {
				innerElem := values.Field(i).Elem()

				if !innerElem.IsValid() {
					continue
				}
				switch innerElem.Kind() {
				case reflect.Bool:
					prop[ukey] = strconv.FormatBool(innerElem.Bool())
					continue

				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					prop[ukey] = strconv.FormatInt(innerElem.Int(), 10)
					continue

				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					prop[ukey] = strconv.FormatUint(innerElem.Uint(), 10)
					continue
				}
			}

			if value := values.Field(i).String(); value != "" {
				prop[ukey] = value
			}
		}

		config := cm.Data["config"]
		cl := strings.Split(config, "\n")
		for i := range cl {
			key := strings.Split(cl[i], "=")
			val, ok := prop[key[0]]
			if ok {
				cl[i] = fmt.Sprintf("%s=%s", key[0], val)
			}
		}

		config = strings.Join(cl, "\n")

		cm.Data["config"] = config
		unstrObj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(cm)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(unstrObj)
		return nil
	}
}

// update the api container envs with result api properties
// as result api server configuration depends on the envs
func updateApiEnv(s v1alpha1.TektonResultSpec) mf.Transformer {
	p := s.ResultsAPIProperties
	return func(u *unstructured.Unstructured) error {

		if u.GetKind() != "Deployment" || u.GetName() != deploymentAPI {
			return nil
		}

		values := reflect.ValueOf(p)
		types := reflect.TypeOf(p)
		prop := make(map[string]string)

		applyLokiStackConfig(prop, s.LokiStackProperties)

		if !s.IsExternalDB {
			prop["DB_HOST"] = "tekton-results-postgres-service." + s.TargetNamespace + ".svc.cluster.local"
		}

		dep := &appsv1.Deployment{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep)
		if err != nil {
			return err
		}
		for i := 0; i < values.NumField(); i++ {
			key := strings.Split(types.Field(i).Tag.Get("json"), ",")[0]
			if key == "" {
				continue
			}
			ukey := strings.ToUpper(key)

			if values.Field(i).Kind() == reflect.Bool {
				prop[ukey] = strconv.FormatBool(values.Field(i).Bool())
				continue
			}

			if values.Field(i).Kind() == reflect.Int64 {
				prop[ukey] = strconv.FormatInt(values.Field(i).Int(), 10)
				continue
			}

			if values.Field(i).Kind() == reflect.Uint64 {
				prop[ukey] = strconv.FormatUint(values.Field(i).Uint(), 10)
				continue
			}

			if values.Field(i).Kind() == reflect.Ptr {
				innerElem := values.Field(i).Elem()

				if !innerElem.IsValid() {
					continue
				}
				switch innerElem.Kind() {
				case reflect.Bool:
					prop[ukey] = strconv.FormatBool(innerElem.Bool())
					continue

				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					prop[ukey] = strconv.FormatInt(innerElem.Int(), 10)
					continue

				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					prop[ukey] = strconv.FormatUint(innerElem.Uint(), 10)
					continue
				}
			}

			if value := values.Field(i).String(); value != "" {
				prop[ukey] = value
			}
		}

		// finds api container and update the matched env and adds other result properties as env
		for containerIndex, container := range dep.Spec.Template.Spec.Containers {
			if container.Name != apiContainerName {
				continue
			}

			existingContainerEnv := container.Env
			if existingContainerEnv == nil {
				existingContainerEnv = make([]corev1.EnvVar, 0)
			}

			replaceEnv(existingContainerEnv, prop)
			// Sort keys so env order is stable across transforms. Unordered map
			// iteration would change Deployment Spec hashes and roll pods.
			keys := make([]string, 0, len(prop))
			for k := range prop {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				existingContainerEnv = append(existingContainerEnv, corev1.EnvVar{
					Name:  k,
					Value: prop[k],
				})
			}
			dep.Spec.Template.Spec.Containers[containerIndex].Env = existingContainerEnv
			break
		}

		unstrObj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(unstrObj)
		return nil
	}
}

func applyLokiStackConfig(prop map[string]string, lokiProp v1alpha1.LokiStackProperties) {
	if lokiProp.LokiStackName == "" || lokiProp.LokiStackNamespace == "" {
		return
	}
	lokiURL := "https://" + lokiProp.LokiStackName + "-gateway-http" + "." + lokiProp.LokiStackNamespace + ".svc.cluster.local:8080"
	if prop == nil {
		prop = map[string]string{}
	}

	prop[logsAPIKey] = "true"
	prop[logsTypeKey] = "loki"
	prop[loggingProxyPath] = "/api/logs/v1/application"
	prop[loggingAPIURL] = lokiURL
	prop[loggingTokenPath] = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	prop[loggingNamespaceKey] = "kubernetes_namespace_name"
	prop[loggingStaticLabels] = "log_type=application"
	prop[loggingForwarderDelayDuration] = "10"
}

func populateGoogleCreds(props v1alpha1.ResultsAPIProperties) mf.Transformer {
	return func(u *unstructured.Unstructured) error {
		if props.LogsType != "GCS" || props.GCSCredsSecretName == "" ||
			props.GCSCredsSecretKey == "" || props.LogsAPI == nil ||
			!*props.LogsAPI || u.GetKind() != "Deployment" ||
			u.GetName() != deploymentAPI {
			return nil
		}

		d := &appsv1.Deployment{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, d)
		if err != nil {
			return err
		}

		// find the matching container and add env and secret name object
		for i, container := range d.Spec.Template.Spec.Containers {
			if container.Name != apiContainerName {
				continue
			}
			add := true
			vol := corev1.Volume{
				Name: googleCredsVolName,
				VolumeSource: corev1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{
						SecretName: props.GCSCredsSecretName,
						Items: []corev1.KeyToPath{{
							Key:  props.GCSCredsSecretKey,
							Path: props.GCSCredsSecretKey,
						}},
					},
				},
			}
			for k := 0; k < len(d.Spec.Template.Spec.Volumes); k++ {
				if d.Spec.Template.Spec.Volumes[k].Name == googleCredsVolName {
					d.Spec.Template.Spec.Volumes[k] = vol
					add = false
				}
			}
			if add {
				d.Spec.Template.Spec.Volumes = append(d.Spec.Template.Spec.Volumes, vol)
			}

			volMount := corev1.VolumeMount{
				Name:      googleCredsVolName,
				MountPath: googleCredsPath,
			}

			add = true
			for k := 0; k < len(d.Spec.Template.Spec.Containers[i].VolumeMounts); k++ {
				if d.Spec.Template.Spec.Containers[i].VolumeMounts[k].Name == googleCredsVolName {
					d.Spec.Template.Spec.Containers[i].VolumeMounts[k] = volMount
					add = false
				}
			}
			if add {
				d.Spec.Template.Spec.Containers[i].VolumeMounts = append(
					d.Spec.Template.Spec.Containers[i].VolumeMounts, volMount)
			}

			path := googleCredsPath + "/" + props.GCSCredsSecretKey
			newEnv := corev1.EnvVar{
				Name:  googleAPPCredsEnvName,
				Value: path,
			}
			add = true
			for k, env := range d.Spec.Template.Spec.Containers[i].Env {
				if env.Name == googleAPPCredsEnvName {
					d.Spec.Template.Spec.Containers[i].Env[k] = newEnv
					add = false
					break
				}
			}
			if add {
				d.Spec.Template.Spec.Containers[i].Env = append(
					d.Spec.Template.Spec.Containers[i].Env, newEnv)
			}

			break
		}

		uObj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(d)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(uObj)
		return nil
	}
}

// updates env keys with the secret name into "tekton-results-api" deployment in "api" container
func updateEnvWithSecretName(props v1alpha1.ResultsAPIProperties) mf.Transformer {
	return func(u *unstructured.Unstructured) error {
		if props.SecretName == "" || u.GetKind() != "Deployment" || u.GetName() != deploymentAPI {
			return nil
		}

		dep := &appsv1.Deployment{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep)
		if err != nil {
			return err
		}

		// find the matching container and add env and secret name object
		for containerIndex, container := range dep.Spec.Template.Spec.Containers {
			if container.Name != apiContainerName {
				continue
			}

			// get existing env from the container
			existingEnv := container.Env
			if existingEnv == nil {
				existingEnv = make([]corev1.EnvVar, 0)
			}

			// update only allowed properties
			for _, propertyKey := range allowedPropertySecretKeys {
				newEnv := corev1.EnvVar{
					Name: propertyKey,
					ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: props.SecretName,
							},
							Key:      propertyKey,
							Optional: ptr.Bool(true),
						},
					},
				}
				// if existing entry found, replace that
				appendNewEnv := true
				for existingIndex, _env := range existingEnv {
					if _env.Name == propertyKey {
						existingEnv[existingIndex] = newEnv
						appendNewEnv = false
						break
					}
				}
				if appendNewEnv {
					existingEnv = append(existingEnv, newEnv)
				}
			}

			// update the changes into the actual container
			dep.Spec.Template.Spec.Containers[containerIndex].Env = existingEnv
			break
		}

		uObj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(uObj)
		return nil
	}

}

// applyResultAPIPerformance copies kube-api-qps and kube-api-burst onto the
// Results API and the watcher. The API stores them as K8S_QPS and K8S_BURST.
// The watcher stores them as -qps and -burst.
func applyResultAPIPerformance(perf v1alpha1.PerformanceProperties) mf.Transformer {
	env := map[string]string{}
	args := map[string]string{}
	if perf.KubeApiQPS != nil {
		// The API field is an integer. A fractional QPS is truncated.
		env["K8S_QPS"] = strconv.Itoa(int(*perf.KubeApiQPS))
		// The watcher flag is a float, so the fractional value is kept.
		args["qps"] = strconv.FormatFloat(float64(*perf.KubeApiQPS), 'f', -1, 32)
	}
	if perf.KubeApiBurst != nil {
		env["K8S_BURST"] = strconv.Itoa(*perf.KubeApiBurst)
		args["burst"] = strconv.Itoa(*perf.KubeApiBurst)
	}
	return func(u *unstructured.Unstructured) error {
		if len(env) == 0 {
			return nil
		}
		switch u.GetKind() {
		case "Deployment":
			switch u.GetName() {
			case deploymentAPI:
				return setContainerEnv(u, apiContainerName, env)
			case resultWatcherDeployment:
				return setContainerArgs(u, resultWatcherContainer, args)
			default:
				return nil
			}
		case "ConfigMap":
			if u.GetName() != configAPI {
				return nil
			}
			return setConfigMapKeys(u, env)
		default:
			return nil
		}
	}
}

// performanceWithoutClientFlags returns a copy of perf without kube-api-qps and
// kube-api-burst, so the shared watcher helper does not pass those flag names.
func performanceWithoutClientFlags(perf v1alpha1.PerformanceProperties) *v1alpha1.PerformanceProperties {
	perf.KubeApiQPS = nil
	perf.KubeApiBurst = nil
	return &perf
}

func setContainerEnv(u *unstructured.Unstructured, containerName string, env map[string]string) error {
	dep := &appsv1.Deployment{}
	if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep); err != nil {
		return err
	}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, container := range dep.Spec.Template.Spec.Containers {
		if container.Name != containerName {
			continue
		}
		for _, name := range names {
			value := env[name]
			updated := false
			for j := range container.Env {
				if container.Env[j].Name != name {
					continue
				}
				container.Env[j].Value = value
				container.Env[j].ValueFrom = nil
				updated = true
				break
			}
			if !updated {
				container.Env = append(container.Env, corev1.EnvVar{Name: name, Value: value})
			}
		}
		dep.Spec.Template.Spec.Containers[i].Env = container.Env
		break
	}
	obj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
	if err != nil {
		return err
	}
	u.SetUnstructuredContent(obj)
	return nil
}

func setContainerArgs(u *unstructured.Unstructured, containerName string, args map[string]string) error {
	dep := &appsv1.Deployment{}
	if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep); err != nil {
		return err
	}
	names := make([]string, 0, len(args))
	for name := range args {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, container := range dep.Spec.Template.Spec.Containers {
		if container.Name != containerName {
			continue
		}
		for _, name := range names {
			container.Args = replaceOrAppendContainerArg(container.Args, name, args[name])
		}
		dep.Spec.Template.Spec.Containers[i].Args = container.Args
		break
	}
	obj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
	if err != nil {
		return err
	}
	u.SetUnstructuredContent(obj)
	return nil
}

func setConfigMapKeys(u *unstructured.Unstructured, env map[string]string) error {
	cm := &corev1.ConfigMap{}
	if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, cm); err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	lines := strings.Split(cm.Data["config"], "\n")
	for i := range lines {
		name := strings.SplitN(lines[i], "=", 2)[0]
		if val, ok := env[name]; ok {
			lines[i] = fmt.Sprintf("%s=%s", name, val)
		}
	}
	cm.Data["config"] = strings.Join(lines, "\n")
	obj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(cm)
	if err != nil {
		return err
	}
	u.SetUnstructuredContent(obj)
	return nil
}

func replaceEnv(envs []corev1.EnvVar, prop map[string]string) {
	for i, env := range envs {
		_, ok := prop[env.Name]
		if ok {
			envs[i].Name = prop[env.Name]
			delete(prop, env.Name)
		}
	}
}

// update api and retention-policy-agent and every Results Job env secret reference with db secret key and name
func updateEnvWithDBSecretName(props v1alpha1.ResultsAPIProperties) mf.Transformer {
	return func(u *unstructured.Unstructured) error {
		if props.DBSecretName == "" || (u.GetKind() != "Deployment" && u.GetKind() != "Job") ||
			u.GetName() == resultWatcherDeployment {
			return nil
		}

		var dep *appsv1.Deployment
		var job *batchv1.Job
		var containers []corev1.Container
		switch u.GetKind() {
		case "Deployment":
			dep = &appsv1.Deployment{}
			if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep); err != nil {
				return err
			}
			containers = dep.Spec.Template.Spec.Containers
		case "Job":
			job = &batchv1.Job{}
			if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, job); err != nil {
				return err
			}
			containers = job.Spec.Template.Spec.Containers
		}

		// find the matching container and add env and secret name object
		for containerIndex, container := range containers {

			// get existing env from the container
			existingEnv := container.Env
			if existingEnv == nil {
				existingEnv = make([]corev1.EnvVar, 0)
			}

			secretKeys := map[string]string{
				DB_USER:     ContainerEnvKeys[DB_USER],
				DB_PASSWORD: ContainerEnvKeys[DB_PASSWORD],
			}

			// update the value of container keys with provided db secret key
			if props.DBSecretUserKey != "" {
				secretKeys[DB_USER] = props.DBSecretUserKey
			}
			if props.DBSecretPasswordKey != "" {
				secretKeys[DB_PASSWORD] = props.DBSecretPasswordKey
			}
			for envKey, secretKey := range secretKeys {
				var newEnv corev1.EnvVar
				if envKey == DB_USER {
					newEnv = corev1.EnvVar{
						Name: envKey,
						ValueFrom: &corev1.EnvVarSource{
							SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{
									Name: props.DBSecretName,
								},
								Key: secretKey,
							},
						},
					}
				} else {
					newEnv = corev1.EnvVar{
						Name: envKey,
						ValueFrom: &corev1.EnvVarSource{
							SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{
									Name: props.DBSecretName,
								},
								Key: secretKey,
							},
						},
					}
				}
				// if existing entry found, replace that
				appendNewEnv := true
				for existingIndex, _env := range existingEnv {
					if _env.Name == envKey {
						existingEnv[existingIndex] = newEnv
						appendNewEnv = false
						break
					}
				}
				if appendNewEnv {
					existingEnv = append(existingEnv, newEnv)
				}
			}
			// update the changes into the actual container
			containers[containerIndex].Env = existingEnv
			break
		}

		var uObj map[string]interface{}
		var err error
		if dep != nil {
			uObj, err = k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
		} else {
			uObj, err = k8sruntime.DefaultUnstructuredConverter.ToUnstructured(job)
		}
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(uObj)
		return nil
	}
}

// updateWatcherFlagsInDeployment injects Tekton Results Watcher configuration
// as command-line flags on the watcher deployment container.
func updateWatcherFlagsInDeployment(watcher *v1alpha1.ResultsWatcherProperties, deploymentName, containerName string) mf.Transformer {
	return func(u *unstructured.Unstructured) error {
		if watcher == nil {
			return nil
		}
		if u.GetKind() != "Deployment" || u.GetName() != deploymentName {
			return nil
		}

		flags := map[string]interface{}{}
		if err := common.StructToMap(watcher, &flags); err != nil {
			return err
		}
		if len(flags) == 0 {
			return nil
		}

		dep := &appsv1.Deployment{}
		err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep)
		if err != nil {
			return err
		}

		podLabels := dep.Spec.Template.Labels
		if podLabels == nil {
			podLabels = map[string]string{}
		}
		// Hash label values so free-text settings (summary_labels, label_selector, etc.)
		// always produce valid Kubernetes label values. Labels only force a pod restart
		// when config changes; they do not need to be human-readable.
		flagKeys := sortedFlagKeys(flags)
		for _, key := range flagKeys {
			labelKey := fmt.Sprintf("%s.data.%s", deploymentName, key)
			podLabels[labelKey] = hashLabelValue(fmt.Sprintf("%v", flags[key]))
		}
		dep.Spec.Template.Labels = podLabels

		for containerIndex, container := range dep.Spec.Template.Spec.Containers {
			if container.Name != containerName {
				continue
			}
			for _, flagKey := range flagKeys {
				argStringValue := fmt.Sprintf("%v", flags[flagKey])
				container.Args = replaceOrAppendContainerArg(container.Args, flagKey, argStringValue)
			}
			dep.Spec.Template.Spec.Containers[containerIndex] = container
		}

		obj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(dep)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(obj)

		return nil
	}
}

// hashLabelValue returns a short SHA-256 hex digest that is always a valid
// Kubernetes label value (letters/digits only, within the 63-char limit).
func hashLabelValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	// Full SHA-256 hex is 64 chars; Kubernetes label values max out at 63.
	const hashLabelLen = 32
	return fmt.Sprintf("%x", sum)[:hashLabelLen]
}

// replaceOrAppendContainerArg updates container args for flagKey.
// It handles both "-flag=value" and two-element ("-flag", "value") forms by
// removing any existing match (and its separate value, if present) before
// appending the combined "-flag=value" form.
func replaceOrAppendContainerArg(args []string, flagKey, value string) []string {
	expectedArg := fmt.Sprintf("-%s", flagKey)
	newArg := fmt.Sprintf("%s=%s", expectedArg, value)

	out := make([]string, 0, len(args))
	replaced := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == expectedArg || strings.HasPrefix(arg, expectedArg+"=") {
			// Skip a separate value entry from the two-element form, including
			// negative durations like "-1h" that also start with '-'.
			if arg == expectedArg && i+1 < len(args) && isFlagValueToken(args[i+1]) {
				i++
			}
			if !replaced {
				out = append(out, newArg)
				replaced = true
			}
			continue
		}
		out = append(out, arg)
	}
	if !replaced {
		out = append(out, newArg)
	}
	return out
}

// isFlagValueToken reports whether s is a value for a bare "-flag" form.
// Flag names start with a letter after the dash (e.g. -api_addr). Values may
// start with '-' when they are negative numbers/durations (e.g. -1h).
func isFlagValueToken(s string) bool {
	if s == "" {
		return true
	}
	if strings.HasPrefix(s, "--") {
		return false
	}
	if strings.HasPrefix(s, "-") && len(s) > 1 {
		c := s[1]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func sortedFlagKeys(flags map[string]interface{}) []string {
	keys := make([]string, 0, len(flags))
	for key := range flags {
		keys = append(keys, key)
	}
	// Keep deterministic order for installerset hashing / stable manifests.
	sort.Strings(keys)
	return keys
}

// copyDBCAToJobs adds the API's DB CA volume to Results Jobs when the DB
// connection verifies TLS. Other SSL modes keep the Job spec unchanged.
func copyDBCAToJobs(manifest *mf.Manifest, props v1alpha1.ResultsAPIProperties) error {
	switch strings.ToLower(props.DBSSLMode) {
	case "require", "verify-ca", "verify-full":
	default:
		return nil
	}
	if props.DBSSLRootCert == "" {
		return nil
	}
	mount, volume, ok, err := dbCAMount(manifest, props.DBSSLRootCert)
	if err != nil || !ok {
		return err
	}
	updated, err := manifest.Transform(func(u *unstructured.Unstructured) error {
		if u.GetKind() != "Job" {
			return nil
		}
		job := &batchv1.Job{}
		if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, job); err != nil {
			return err
		}
		pod := &job.Spec.Template.Spec
		added := false
		for i := range pod.Containers {
			if containerCoversCert(&pod.Containers[i], props.DBSSLRootCert) {
				continue
			}
			pod.Containers[i].VolumeMounts = append(pod.Containers[i].VolumeMounts, mount)
			added = true
		}
		if !added {
			return nil
		}
		if !podHasVolume(pod, volume.Name) {
			pod.Volumes = append(pod.Volumes, volume)
		}
		obj, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(job)
		if err != nil {
			return err
		}
		u.SetUnstructuredContent(obj)
		return nil
	})
	if err != nil {
		return err
	}
	*manifest = updated
	return nil
}

// dbCAMount finds the API volume whose mount path covers certPath.
// The longest match wins, so a user mount at /etc/tls/db is chosen over the
// shipped mount at /etc/tls. ok is false when the API Deployment or that volume
// is absent. err is set when the API Deployment object cannot be decoded.
func dbCAMount(manifest *mf.Manifest, certPath string) (corev1.VolumeMount, corev1.Volume, bool, error) {
	var dep *appsv1.Deployment
	for _, u := range manifest.Resources() {
		if u.GetKind() != "Deployment" || u.GetName() != deploymentAPI {
			continue
		}
		dep = &appsv1.Deployment{}
		if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dep); err != nil {
			return corev1.VolumeMount{}, corev1.Volume{}, false, err
		}
		break
	}
	if dep == nil {
		return corev1.VolumeMount{}, corev1.Volume{}, false, nil
	}
	var api *corev1.Container
	for i := range dep.Spec.Template.Spec.Containers {
		if dep.Spec.Template.Spec.Containers[i].Name == apiContainerName {
			api = &dep.Spec.Template.Spec.Containers[i]
			break
		}
	}
	if api == nil {
		return corev1.VolumeMount{}, corev1.Volume{}, false, nil
	}
	best := -1
	for i, candidate := range api.VolumeMounts {
		if !mountCovers(candidate.MountPath, certPath) {
			continue
		}
		if best < 0 || len(strings.TrimRight(candidate.MountPath, "/")) > len(strings.TrimRight(api.VolumeMounts[best].MountPath, "/")) {
			best = i
		}
	}
	if best < 0 {
		return corev1.VolumeMount{}, corev1.Volume{}, false, nil
	}
	mount := api.VolumeMounts[best]
	for _, volume := range dep.Spec.Template.Spec.Volumes {
		if volume.Name == mount.Name {
			return mount, volume, true, nil
		}
	}
	return corev1.VolumeMount{}, corev1.Volume{}, false, nil
}

func mountCovers(mountPath, certPath string) bool {
	mountPath = strings.TrimRight(mountPath, "/")
	certPath = strings.TrimRight(certPath, "/")
	if mountPath == "" || certPath == "" {
		return false
	}
	return certPath == mountPath || strings.HasPrefix(certPath, mountPath+"/")
}

func containerCoversCert(container *corev1.Container, certPath string) bool {
	for _, mount := range container.VolumeMounts {
		if mountCovers(mount.MountPath, certPath) {
			return true
		}
	}
	return false
}

func podHasVolume(pod *corev1.PodSpec, name string) bool {
	for _, volume := range pod.Volumes {
		if volume.Name == name {
			return true
		}
	}
	return false
}

func stripJobTTL(u *unstructured.Unstructured) error {
	if u.GetKind() != "Job" {
		return nil
	}
	unstructured.RemoveNestedField(u.Object, "spec", "ttlSecondsAfterFinished")
	return nil
}
