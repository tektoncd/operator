/*
Copyright 2021 The Tekton Authors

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

package v1alpha1

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	dynamicclient "github.com/tektoncd/operator/pkg/client/injection/dynamic"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"knative.dev/pkg/logging"
	"knative.dev/pkg/ptr"
)

// isOpenShiftBuildsInstalled detects standalone Builds using OpenShiftBuild/cluster.
// Detection is best-effort so an unavailable legacy API does not prevent
// If detection fails, assume OpenShiftBuilds Operator is installed.
// TektonConfig admission.
func isOpenShiftBuildsInstalled(ctx context.Context) (bool, error) {
	client := dynamicclient.Get(ctx)
	if client == nil {
		return false, fmt.Errorf("unable to get dynamic client")
	}

	// Fetch the OpenShiftBuild cluster resource
	gvr := schema.GroupVersionResource{
		Group:    "operator.openshift.io",
		Version:  "v1alpha1",
		Resource: "openshiftbuilds",
	}

	if _, err := client.Resource(gvr).Get(ctx, "cluster", metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

// MigrateScheduler copies the deprecated scheduler configuration to kueue.
// An explicitly configured kueue field takes precedence.
func (spec *TektonConfigSpec) MigrateScheduler() bool {
	if reflect.DeepEqual(spec.Scheduler, Scheduler{}) {
		return false
	}
	// CRD defaulting can populate the fleet manager before legacy migration.
	kueue := spec.Kueue
	if kueue.FleetManager == FleetManagerManual {
		kueue.FleetManager = ""
	}
	if reflect.DeepEqual(kueue, Kueue{}) {
		spec.Kueue = spec.Scheduler.ToKueue()
	}
	spec.Scheduler = Scheduler{}
	return true
}

func (tc *TektonConfig) SetDefaults(ctx context.Context) {
	logger := logging.FromContext(ctx)
	if tc.Spec.Profile == "" {
		tc.Spec.Profile = ProfileBasic
	}
	tc.Spec.Pipeline.setDefaults()
	tc.Spec.Trigger.setDefaults()
	tc.Spec.Chain.setDefaults()
	tc.Spec.Result.setDefaults()
	tc.Spec.TektonPruner.SetDefaults()
	tc.Spec.MigrateScheduler()
	tc.Spec.Kueue.SetDefaults()
	tc.Spec.ManualApproval.setDefaults()

	if IsOpenShiftPlatform() {
		if tc.Spec.Platforms.OpenShift == nil {
			tc.Spec.Platforms.OpenShift = &OpenShift{}
		}

		// PAC may appear under spec.platforms.kubernetes if the mutating webhook ran without
		// PLATFORM=openshift (e.g. wrong image/order) or from older releases. Move it to
		// spec.platforms.openshift so the stored TektonConfig matches the OpenShift operator.
		if tc.Spec.Platforms.Kubernetes != nil && tc.Spec.Platforms.Kubernetes.PipelinesAsCode != nil {
			if tc.Spec.Platforms.OpenShift.PipelinesAsCode == nil {
				p := *tc.Spec.Platforms.Kubernetes.PipelinesAsCode
				tc.Spec.Platforms.OpenShift.PipelinesAsCode = &p
			}
		}
		tc.Spec.Platforms.Kubernetes = nil

		if tc.Spec.Platforms.OpenShift.PipelinesAsCode != nil {
			tc.Spec.Addon.EnablePAC = nil
		} else {
			tc.Spec.Platforms.OpenShift.PipelinesAsCode = &PipelinesAsCode{
				Enable: ptr.Bool(true),
				PACSettings: PACSettings{
					Settings: map[string]string{},
				},
			}
		}

		// check if PAC is disabled through addon before enabling through OpenShift PipelinesAsCode
		if tc.Spec.Addon.EnablePAC != nil && !*tc.Spec.Addon.EnablePAC {
			if tc.Spec.Platforms.OpenShift.PipelinesAsCode != nil {
				tc.Spec.Platforms.OpenShift.PipelinesAsCode.Enable = ptr.Bool(false)
				tc.Spec.Platforms.OpenShift.PipelinesAsCode.PACSettings.Settings = nil
			}
		}

		if p := tc.Spec.Platforms.OpenShift.PipelinesAsCode; p != nil && p.Enable != nil && *p.Enable {
			logger := logging.FromContext(ctx)
			p.PACSettings.setPACDefaults(logger)
		}

		// Central TLS is enabled by default on OpenShift; users may set
		// enableCentralTLSConfig: false in the CR to opt out.
		if tc.Spec.Platforms.OpenShift.EnableCentralTLSConfig == nil {
			tc.Spec.Platforms.OpenShift.EnableCentralTLSConfig = ptr.Bool(true)
		}

		// SCC defaulting
		if tc.Spec.Platforms.OpenShift.SCC == nil {
			tc.Spec.Platforms.OpenShift.SCC = &SCC{}
		}
		if tc.Spec.Platforms.OpenShift.SCC.Default == "" {
			tc.Spec.Platforms.OpenShift.SCC.Default = PipelinesSCC
		}
		//Security: Default maxAllowed to match default SCC to prevent privilege escalation
		// via namespace annotations. Empty maxAllowed previously allowed ANY SCC.
		if tc.Spec.Platforms.OpenShift.SCC.MaxAllowed == "" {
			tc.Spec.Platforms.OpenShift.SCC.MaxAllowed = tc.Spec.Platforms.OpenShift.SCC.Default
		}

		// Leave both Builds components to the standalone operator when its CR
		// exists, regardless of its component states. Explicit user settings win.
		// TODO: Remove this check after OpenShift Builds Operator is decommissioned
		enableComponent := true
		if tc.Spec.Platforms.OpenShift.ShipwrightBuild == nil || tc.Spec.Platforms.OpenShift.SharedResource == nil {
			if installed, err := isOpenShiftBuildsInstalled(ctx); err != nil {
				logger.Error("Error detecting OpenShift Builds installation, Shipwright and Shared Resource will be disabled", err)
				enableComponent = false
			} else {
				enableComponent = !installed
			}
		}
		if tc.Spec.Platforms.OpenShift.ShipwrightBuild == nil {
			tc.Spec.Platforms.OpenShift.ShipwrightBuild = &ShipwrightBuildConfig{Enabled: enableComponent}
		}

		if tc.Spec.Platforms.OpenShift.SharedResource == nil {
			tc.Spec.Platforms.OpenShift.SharedResource = &SharedResourceConfig{Enabled: enableComponent}
		}

		setAddonDefaults(&tc.Spec.Addon)
	} else {
		// Kubernetes Platform
		if tc.Spec.Platforms.Kubernetes == nil {
			tc.Spec.Platforms.Kubernetes = &Kubernetes{}
		}
		tc.Spec.Platforms.OpenShift = nil

		if tc.Spec.Platforms.Kubernetes.PipelinesAsCode == nil {
			tc.Spec.Platforms.Kubernetes.PipelinesAsCode = &PipelinesAsCode{
				Enable: ptr.Bool(true),
				PACSettings: PACSettings{
					Settings: map[string]string{},
				},
			}
		} else {
			tc.Spec.Addon.EnablePAC = nil
		}

		if tc.Spec.Addon.EnablePAC != nil && !*tc.Spec.Addon.EnablePAC {
			tc.Spec.Platforms.Kubernetes.PipelinesAsCode.Enable = ptr.Bool(false)
			tc.Spec.Platforms.Kubernetes.PipelinesAsCode.PACSettings.Settings = nil
		}

		if *tc.Spec.Platforms.Kubernetes.PipelinesAsCode.Enable {
			logger := logging.FromContext(ctx)
			tc.Spec.Platforms.Kubernetes.PipelinesAsCode.PACSettings.setPACDefaults(logger)
		}

		// ShipwrightBuild is disabled by default on Kubernetes. Only default when the
		// block is absent so an explicit user block (incl. enabled: true) is kept.
		if tc.Spec.Platforms.Kubernetes.ShipwrightBuild == nil {
			tc.Spec.Platforms.Kubernetes.ShipwrightBuild = &ShipwrightBuildConfig{Enabled: false}
		}

		setAddonDefaults(&tc.Spec.Addon)
	}

	// earlier pruner was disabled with empty schedule or empty resources
	// now empty schedule, disables only the global cron job,
	// if a namespace has prune schedule annotation, a cron job will be created for that
	// to disable the pruner feature, "disabled" should be set as "true"
	if !tc.Spec.Pruner.Disabled {
		// if keep and keep-since is nil, update default keep value
		if tc.Spec.Pruner.Keep == nil && tc.Spec.Pruner.KeepSince == nil {
			keep := PrunerDefaultKeep
			tc.Spec.Pruner.Keep = &keep
		}

		// if empty resources, update default resources
		if len(tc.Spec.Pruner.Resources) == 0 {
			tc.Spec.Pruner.Resources = PruningDefaultResources
		}

		// trim space and to lower case resource names
		for index := range tc.Spec.Pruner.Resources {
			value := tc.Spec.Pruner.Resources[index]
			value = strings.TrimSpace(value)
			value = strings.ToLower(value)
			tc.Spec.Pruner.Resources[index] = value
		}
	}
}
