/*
Copyright 2020 The Tekton Authors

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
	"fmt"
	"os"
	"path/filepath"

	mf "github.com/manifestival/manifestival"
	security "github.com/openshift/client-go/security/clientset/versioned"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	"github.com/tektoncd/operator/pkg/client/clientset/versioned"
	operatorclient "github.com/tektoncd/operator/pkg/client/injection/client"
	tektonConfiginformer "github.com/tektoncd/operator/pkg/client/injection/informers/operator/v1alpha1/tektonconfig"
	pkgCommon "github.com/tektoncd/operator/pkg/common"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	occommon "github.com/tektoncd/operator/pkg/reconciler/openshift/common"
	"github.com/tektoncd/operator/pkg/reconciler/openshift/tektonconfig/extension"
	"github.com/tektoncd/operator/pkg/reconciler/shared/hash"
	pac "github.com/tektoncd/operator/pkg/reconciler/shared/tektonconfig/pipelinesascode"
	"github.com/tektoncd/operator/pkg/reconciler/shared/tektonconfig/sharedresource"
	"github.com/tektoncd/operator/pkg/reconciler/shared/tektonconfig/shipwrightbuild"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	nsV1 "k8s.io/client-go/informers/core/v1"
	rbacV1 "k8s.io/client-go/informers/rbac/v1"
	"k8s.io/client-go/kubernetes"
	kubeclient "knative.dev/pkg/client/injection/kube/client"
	namespaceinformer "knative.dev/pkg/client/injection/kube/informers/core/v1/namespace"
	rbacInformer "knative.dev/pkg/client/injection/kube/informers/rbac/v1/clusterrolebinding"
	"knative.dev/pkg/logging"
)

const (
	versionKey = "VERSION"
)

func OpenShiftExtension(ctx context.Context) common.Extension {
	logger := logging.FromContext(ctx)
	operatorVer, err := common.OperatorVersion(ctx)
	if err != nil {
		logger.Fatal(err)
	}

	ext := openshiftExtension{
		operatorClientSet:  operatorclient.Get(ctx),
		kubeClientSet:      kubeclient.Get(ctx),
		rbacInformer:       rbacInformer.Get(ctx),
		nsInformer:         namespaceinformer.Get(ctx),
		securityClientSet:  pkgCommon.GetSecurityClient(ctx),
		tektonConfigLister: tektonConfiginformer.Get(ctx).Lister(),
		operatorVersion:    operatorVer,
	}

	ext.consolePluginReconciler = &consolePluginReconciler{
		resourcesYamlDirectory: filepath.Join(common.ComponentBaseDir(), consolePluginReconcileYamlDirectory),
		logger:                 logger,
		operatorClientSet:      ext.operatorClientSet,
		operatorVersion:        operatorVer,
	}

	return ext
}

type openshiftExtension struct {
	operatorClientSet       versioned.Interface
	kubeClientSet           kubernetes.Interface
	rbacInformer            rbacV1.ClusterRoleBindingInformer
	nsInformer              nsV1.NamespaceInformer
	consolePluginReconciler *consolePluginReconciler

	// OpenShift clientsets are a bit... special, we need to get each
	// clientset separately
	securityClientSet  security.Interface
	tektonConfigLister occommon.TektonConfigLister

	operatorVersion string
}

func (oe openshiftExtension) Transformers(comp v1alpha1.TektonComponent) []mf.Transformer {
	return []mf.Transformer{
		// update namespace in pruner RBAC
		common.ReplaceNamespaceInServiceAccount(comp.GetSpec().GetTargetNamespace()),
		common.ReplaceNamespaceInClusterRoleBinding(comp.GetSpec().GetTargetNamespace()),
	}
}

func (oe openshiftExtension) PreReconcile(ctx context.Context, tc v1alpha1.TektonComponent) error {
	config := tc.(*v1alpha1.TektonConfig)
	r := rbac{
		kubeClientSet:     oe.kubeClientSet,
		operatorClientSet: oe.operatorClientSet,
		securityClientSet: oe.securityClientSet,
		rbacInformer:      oe.rbacInformer,
		nsInformer:        oe.nsInformer,
		version:           os.Getenv(versionKey),
		tektonConfig:      config,
	}

	// set openshift specific defaults
	r.setDefault()

	// below code helps to retain state of pre-existing SA at the time of upgrade
	if existingSAWithOwnerRef(r.tektonConfig) {
		logger := logging.FromContext(ctx)
		logger.Infof("Found pre-existing ServiceAccount. Changing owner reference during upgrade.")

		if err := changeOwnerRefOfPreExistingSA(ctx, r.kubeClientSet, *config); err != nil {
			logger.Errorf("Failed to change owner reference for pre-existing SA: %v", err)
			return err
		}

		// Get current labels to retain any existing labels
		tcLabels := config.GetLabels()
		if tcLabels == nil {
			tcLabels = map[string]string{}
		}

		// Add or update the serviceAccountCreationLabel without removing other labels
		tcLabels[serviceAccountCreationLabel] = "true"

		// Prepare the patch to update only the labels, keeping the existing ones
		jsonLabels, err := common.SerializeLabelsToJSON(tcLabels)
		if err != nil {
			logger.Error(err)
			return err
		}
		patchData := []byte(fmt.Sprintf(`{"metadata":{"labels":%s}}`, jsonLabels))

		// Apply the patch to the TektonConfig
		if _, err := oe.operatorClientSet.OperatorV1alpha1().TektonConfigs().Patch(ctx, config.Name, types.MergePatchType, patchData, metav1.PatchOptions{}); err != nil {
			logger.Errorf("Failed to patch TektonConfig with new label: %v", err)
			return err
		}

		logger.Infof("Successfully patched TektonConfig with serviceAccountCreationLabel set to true")
	}

	for _, v := range config.Spec.Params {
		// check for param name and if its matches to createRbacResource
		// then disable auto creation of RBAC resources by deleting installerSet
		if v.Name == rbacParamName && v.Value == "false" {
			if err := deleteInstallerSet(ctx, r.operatorClientSet, r.tektonConfig, componentNameRBAC); err != nil {
				return err
			}
			// remove openshift-pipelines.tekton.dev/namespace-reconcile-version label from namespaces while deleting RBAC resources.
			if err := r.cleanUp(ctx); err != nil {
				return err
			}
		}
	}

	// TODO: Remove this after v0.55.0 release, by following a depreciation notice
	// --------------------
	if err := r.cleanUpRBACNameChange(ctx); err != nil {
		return err
	}
	// --------------------

	// Resolve the central TLS profile once per reconcile cycle and cache it in the
	// console plugin reconciler. PostReconcile consumes the cached value without
	// re-reading the APIServer. The APIServer watch in controller.go ensures that
	// a TLS profile change triggers a new reconcile, so the cache is always fresh.
	if config.Spec.Platforms.OpenShift != nil &&
		config.Spec.Platforms.OpenShift.EnableCentralTLSConfig != nil &&
		*config.Spec.Platforms.OpenShift.EnableCentralTLSConfig {
		tlsConfig, err := occommon.ResolveCentralTLSToEnvVars(ctx, oe.tektonConfigLister)
		if err != nil {
			logging.FromContext(ctx).Warnf("failed to resolve central TLS config for console plugin: %v", err)
		} else {
			oe.consolePluginReconciler.SetTLSConfig(tlsConfig)
		}
	} else {
		oe.consolePluginReconciler.SetTLSConfig(nil)
	}

	if occommon.IsMetricsMTLSEnabled(oe.tektonConfigLister) {
		if err := occommon.EnsureMetricsClientCA(ctx, oe.kubeClientSet, tc.GetSpec().GetTargetNamespace()); err != nil {
			return err
		}
	}

	return r.createResources(ctx)
}

func (oe openshiftExtension) PostReconcile(ctx context.Context, comp v1alpha1.TektonComponent) error {
	configInstance := comp.(*v1alpha1.TektonConfig)

	// Propagate platform-data-hash to any existing ManualApprovalGate CR.
	// ManualApprovalGate is a standalone CR (not created by TektonConfig — see
	// https://github.com/tektoncd/operator/issues/3656), so it never receives
	// platform-data-hash through the normal child-CR path.
	//
	oe.propagateMAGPlatformData(ctx)

	if configInstance.Spec.Profile == v1alpha1.ProfileAll {
		if _, err := extension.EnsureTektonAddonExists(ctx, oe.operatorClientSet.OperatorV1alpha1().TektonAddons(), configInstance, oe.operatorVersion); err != nil {
			configInstance.Status.MarkComponentNotReady(fmt.Sprintf("TektonAddon: %s", err.Error()))
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	}
	if configInstance.Spec.Profile == v1alpha1.ProfileLite || configInstance.Spec.Profile == v1alpha1.ProfileBasic {
		if err := extension.EnsureTektonAddonCRNotExists(ctx, oe.operatorClientSet.OperatorV1alpha1().TektonAddons()); err != nil {
			return err
		}
	}

	pacSpec := configInstance.Spec.PipelinesAsCodeForCurrentPlatform()
	if pacSpec != nil && pacSpec.Enable != nil && *pacSpec.Enable {
		if _, err := pac.EnsureOpenShiftPipelinesAsCodeExists(ctx, oe.operatorClientSet.OperatorV1alpha1().OpenShiftPipelinesAsCodes(), configInstance, oe.operatorVersion, oe.GetPlatformData()); err != nil {
			configInstance.Status.MarkComponentNotReady(fmt.Sprintf("OpenShiftPipelinesAsCode: %s", err.Error()))
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	} else {
		if err := pac.EnsureOpenShiftPipelinesAsCodeCRNotExists(ctx, oe.operatorClientSet.OperatorV1alpha1().OpenShiftPipelinesAsCodes()); err != nil {
			return err
		}
	}

	// Reconcile the ShipwrightBuild CR from TektonConfig: create/update it when the
	// component is enabled, otherwise remove it so TektonConfig stays the single
	// source of truth for which openshift-builds components are installed.
	if shipwrightbuild.IsEnabled(configInstance) {
		if _, err := shipwrightbuild.CreateOrUpdate(ctx, oe.operatorClientSet.OperatorV1alpha1().ShipwrightBuilds(), configInstance, oe.operatorVersion, oe.GetPlatformData()); err != nil {
			message := fmt.Sprintf("ShipwrightBuild: %s", err.Error())
			configInstance.Status.MarkComponentNotReady(message)
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	} else {
		if err := shipwrightbuild.DeleteIfExists(ctx, oe.operatorClientSet.OperatorV1alpha1().ShipwrightBuilds()); err != nil {
			message := fmt.Sprintf("ShipwrightBuild: %s", err.Error())
			configInstance.Status.MarkComponentNotReady(message)
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	}

	// Reconcile the SharedResource CR from TektonConfig, mirroring the enable/disable
	// handling above.
	if sharedresource.IsEnabled(configInstance) {
		if _, err := sharedresource.CreateOrUpdate(ctx, oe.operatorClientSet.OperatorV1alpha1().SharedResources(), configInstance, configInstance.Status.Version, oe.GetPlatformData()); err != nil {
			message := fmt.Sprintf("SharedResource: %s", err.Error())
			configInstance.Status.MarkComponentNotReady(message)
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	} else {
		if err := sharedresource.DeleteIfExists(ctx, oe.operatorClientSet.OperatorV1alpha1().SharedResources()); err != nil {
			message := fmt.Sprintf("SharedResource: %s", err.Error())
			configInstance.Status.MarkComponentNotReady(message)
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
	}

	// execute console plugin reconciler
	// TLS config was already resolved and cached in PreReconcile via SetTLSConfig.
	return oe.consolePluginReconciler.reconcile(ctx, configInstance)
}

// propagateMAGPlatformData writes the current TLS profile hash into the
// platform-data-hash annotation of every existing ManualApprovalGate CR.
// It is a best-effort operation — failures are logged but do not block the
// TektonConfig reconciliation.
func (oe openshiftExtension) propagateMAGPlatformData(ctx context.Context) {
	platformData := oe.GetPlatformData()
	if platformData == "" {
		return
	}
	logger := logging.FromContext(ctx)
	magList, err := oe.operatorClientSet.OperatorV1alpha1().ManualApprovalGates().List(ctx, metav1.ListOptions{})
	if err != nil {
		logger.Warnf("failed to list ManualApprovalGate CRs for platform-data-hash propagation: %v", err)
		return
	}
	for i := range magList.Items {
		mag := &magList.Items[i]
		if mag.Annotations[v1alpha1.PlatformDataHashKey] == platformData {
			continue
		}
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}}}`, v1alpha1.PlatformDataHashKey, platformData)
		if _, patchErr := oe.operatorClientSet.OperatorV1alpha1().ManualApprovalGates().Patch(
			ctx, mag.Name, types.MergePatchType, []byte(patch), metav1.PatchOptions{},
		); patchErr != nil {
			logger.Warnf("failed to patch platform-data-hash on ManualApprovalGate %s: %v", mag.Name, patchErr)
		}
	}
}

func (oe openshiftExtension) GetPlatformData() string {
	// Use a direct API call (not the lister) so that changes to enableMetricsMTLS
	// are reflected immediately. The lister can lag behind after the user patches
	// TektonConfig, causing GetPlatformData to return a stale hash and leaving
	// component CRs with an incorrect platform-data-hash annotation.
	ctx := context.Background()
	tc, err := oe.operatorClientSet.OperatorV1alpha1().TektonConfigs().Get(ctx, v1alpha1.ConfigResourceName, metav1.GetOptions{})
	if err != nil {
		return ""
	}

	// Collect the TLS profile only when central TLS config is not explicitly disabled.
	var tlsProfile interface{}
	tlsDisabled := tc.Spec.Platforms.OpenShift != nil &&
		tc.Spec.Platforms.OpenShift.EnableCentralTLSConfig != nil &&
		!*tc.Spec.Platforms.OpenShift.EnableCentralTLSConfig
	if !tlsDisabled {
		if profile, err := occommon.GetTLSProfileFromAPIServer(ctx); err == nil {
			tlsProfile = profile
		}
	}

	// Read the synced CA bundle so that when TektonConfig creates/rotates
	// metrics-client-ca the hash changes and all component CRs get their
	// annotation bumped, immediately triggering their reconcilers.
	var metricsCABundle string
	if tc.Spec.Platforms.OpenShift != nil &&
		tc.Spec.Platforms.OpenShift.EnableMetricsMTLS != nil && *tc.Spec.Platforms.OpenShift.EnableMetricsMTLS {
		if cm, err := oe.kubeClientSet.CoreV1().ConfigMaps(tc.GetSpec().GetTargetNamespace()).Get(
			ctx, occommon.MetricsClientCAConfigMap, metav1.GetOptions{}); err == nil {
			metricsCABundle = cm.Data[occommon.MetricsClientCAKey]
		}
	}

	// Return "" when all OpenShift platform settings are at their defaults so
	// that components without a platform-data-hash annotation are not
	// unnecessarily re-reconciled on upgrade.
	if tlsProfile == nil && metricsCABundle == "" {
		return ""
	}

	h, err := hash.Compute(struct {
		TLSProfile      interface{}
		MetricsCABundle string
	}{
		TLSProfile:      tlsProfile,
		MetricsCABundle: metricsCABundle,
	})
	if err != nil {
		return ""
	}
	return h
}

func (oe openshiftExtension) Finalize(ctx context.Context, comp v1alpha1.TektonComponent) error {
	configInstance := comp.(*v1alpha1.TektonConfig)
	if configInstance.Spec.Profile == v1alpha1.ProfileAll {
		if err := extension.EnsureTektonAddonCRNotExists(ctx, oe.operatorClientSet.OperatorV1alpha1().TektonAddons()); err != nil {
			return err
		}
	}
	pacSpec := configInstance.Spec.PipelinesAsCodeForCurrentPlatform()
	if pacSpec != nil && pacSpec.Enable != nil && *pacSpec.Enable {
		if err := pac.EnsureOpenShiftPipelinesAsCodeCRNotExists(ctx, oe.operatorClientSet.OperatorV1alpha1().OpenShiftPipelinesAsCodes()); err != nil {
			return err
		}
	}

	// On TektonConfig teardown, remove the shipwright-build CRs it owns.
	if shipwrightbuild.IsEnabled(configInstance) {
		if err := shipwrightbuild.DeleteIfExists(ctx, oe.operatorClientSet.OperatorV1alpha1().ShipwrightBuilds()); err != nil {
			return err
		}
	}

	// On TektonConfig teardown, remove the shared-resource CRs it owns.
	if sharedresource.IsEnabled(configInstance) {
		if err := sharedresource.DeleteIfExists(ctx, oe.operatorClientSet.OperatorV1alpha1().SharedResources()); err != nil {
			return err
		}
	}

	if err := removeOperatorAdmissionWebhooks(ctx, oe.kubeClientSet); err != nil {
		return err
	}

	r := rbac{
		kubeClientSet: oe.kubeClientSet,
		version:       os.Getenv(versionKey),
	}
	return r.cleanUp(ctx)
}

// configOwnerRef returns owner reference pointing to passed instance
func configOwnerRef(tc v1alpha1.TektonInstallerSet) metav1.OwnerReference {
	return *metav1.NewControllerRef(&tc, tc.GetGroupVersionKind())
}

// tektonConfigOwnerRef returns owner reference of tektonConfig
func tektonConfigOwnerRef(tc v1alpha1.TektonConfig) metav1.OwnerReference {
	return *metav1.NewControllerRef(&tc, tc.GetGroupVersionKind())
}

func changeOwnerRefOfPreExistingSA(ctx context.Context, kc kubernetes.Interface, tc v1alpha1.TektonConfig) error {
	allSAs, err := kc.CoreV1().ServiceAccounts("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, sa := range allSAs.Items {
		if sa.Name == "pipeline" && !nsRegex.MatchString(sa.Namespace) {
			// set tektonconfig ownerRef
			tcOwnerRef := tektonConfigOwnerRef(tc)
			sa.SetOwnerReferences([]metav1.OwnerReference{tcOwnerRef})
			if _, err := kc.CoreV1().ServiceAccounts(sa.Namespace).Update(ctx, &sa, metav1.UpdateOptions{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// existingSAWithOwnerRef checks if openshift-pipelines.tekton.dev/sa-created label is present on tektonconfig
// we add this label from pipelines 1.8, and do not add tektoninstaller set as owner of serviceaccount created
// if label not present it means SA was created earlier and we need to remove ownerRef before we do the update
// this helps us to keep pre-existing SA as it is.
func existingSAWithOwnerRef(tc *v1alpha1.TektonConfig) bool {
	labels := tc.GetLabels()
	if labels == nil {
		return false
	}
	return labels[serviceAccountCreationLabel] != "true"
}
