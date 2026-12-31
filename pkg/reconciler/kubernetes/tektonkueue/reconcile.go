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

package tektonkueue

import (
	"context"
	"errors"
	"fmt"

	mf "github.com/manifestival/manifestival"
	"github.com/tektoncd/operator/pkg/apis/operator/v1alpha1"
	operatorclient "github.com/tektoncd/operator/pkg/client/clientset/versioned"
	pipelineinformer "github.com/tektoncd/operator/pkg/client/informers/externalversions/operator/v1alpha1"
	TektonKueuereconciler "github.com/tektoncd/operator/pkg/client/injection/reconciler/operator/v1alpha1/tektonkueue"
	"github.com/tektoncd/operator/pkg/reconciler/common"
	"github.com/tektoncd/operator/pkg/reconciler/common/networkpolicy"
	"github.com/tektoncd/operator/pkg/reconciler/kubernetes/tektoninstallerset/client"
	"k8s.io/client-go/kubernetes"
	"knative.dev/pkg/logging"
	pkgreconciler "knative.dev/pkg/reconciler"
)

// Reconciler implements controller.Reconciler for TektonKueue resources.
type Reconciler struct {
	// operator client to interact with operator resources
	operatorClientSet operatorclient.Interface
	// kube client to interact with core k8s resources
	kubeClientSet kubernetes.Interface
	// installer Set client to do CRUD operations for components
	installerSetClient *client.InstallerSetClient
	// pipelineInformer to query for TektonPipeline
	pipelineInformer pipelineinformer.TektonPipelineInformer
	// manifest has the source manifest of Tekton kueues for a
	// particular version
	manifest mf.Manifest
	// Platform-specific behavior to affect the transform
	extension common.Extension
	// platformParams holds platform-specific values for building NetworkPolicy rules
	platformParams networkpolicy.PlatformParams
	// version of kueue which we are installing
	tektonKueueVersion string
	operatorVersion    string
}

// Check that our Reconciler implements controller.Reconciler
var _ TektonKueuereconciler.Interface = (*Reconciler)(nil)

// ReconcileKind compares the actual state with the desired, and attempts to
// converge the two.
func (r *Reconciler) ReconcileKind(ctx context.Context, TektonKueue *v1alpha1.TektonKueue) pkgreconciler.Event {
	logger := logging.FromContext(ctx).With("name", TektonKueue.GetName())
	TektonKueue.Status.InitializeConditions()
	TektonKueue.Status.SetVersion(r.tektonKueueVersion)

	if TektonKueue.GetName() != v1alpha1.TektonKueueResourceName {
		msg := fmt.Sprintf(
			"Resource ignored, Expected Name: %s, Got Name: %s",
			v1alpha1.TektonKueueResourceName,
			TektonKueue.GetName(),
		)
		logger.Error(msg)
		TektonKueue.Status.MarkNotReady(msg)
		return nil
	}

	// Run the platform hook before the dependency checks. Removing a deselected
	// ACM plugin then works even when an API needed by the previous installation
	// is no longer available, and a selected plugin can install the dependencies.
	if err := r.extension.PreReconcile(ctx, TektonKueue); err != nil {
		msg := fmt.Sprintf("PreReconciliation failed: %s", err.Error())
		logger.Error(msg)
		if err == v1alpha1.REQUEUE_EVENT_AFTER {
			return err
		}
		if errors.Is(err, v1alpha1.REQUEUE_EVENT_AFTER) {
			// A wrapped requeue says why it waits. Report the reason and retry.
			TektonKueue.Status.MarkPreReconcilerFailed(err.Error())
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
		TektonKueue.Status.MarkPreReconcilerFailed(msg)
		return nil
	}

	// Mark PreReconcile Complete
	TektonKueue.Status.MarkPreReconcilerComplete()

	// reconcile target namespace
	if err := common.ReconcileTargetNamespace(ctx, nil, nil, TektonKueue, r.kubeClientSet); err != nil {
		return err
	}
	// Make sure TektonPipeline is installed before proceeding with
	err := r.ensureDependenciesInstalled(TektonKueue)
	if err != nil {
		return v1alpha1.REQUEUE_EVENT_AFTER
	}

	TektonKueue.Status.MarkDependenciesInstalled()

	if err := r.installerSetClient.RemoveObsoleteSets(ctx); err != nil {
		logger.Error("failed to remove obsolete installer sets: %v", err)
		return err
	}

	//  Create/Update Required TektonInstallerSets
	if err := r.ensureInstallerSets(ctx, TektonKueue); err != nil {
		return err
	}

	if err := r.reconcileNetworkPolicies(ctx, TektonKueue); err != nil {
		if err == v1alpha1.REQUEUE_EVENT_AFTER {
			return err
		}
		msg := fmt.Sprintf("NetworkPolicy reconciliation failed: %s", err.Error())
		logger.Errorw("NetworkPolicy reconciliation failed", "error", err)
		TektonKueue.Status.MarkInstallerSetNotReady(msg)
		return nil
	}

	if err := r.extension.PostReconcile(ctx, TektonKueue); err != nil {
		msg := fmt.Sprintf("PostReconciliation failed: %s", err.Error())
		logger.Error(msg)
		if err == v1alpha1.REQUEUE_EVENT_AFTER {
			return err
		}
		TektonKueue.Status.MarkPostReconcilerFailed(msg)
		return nil
	}

	// Mark PostReconcile Complete
	TektonKueue.Status.MarkPostReconcilerComplete()
	return nil
}

func (r *Reconciler) ensureDependenciesInstalled(TektonKueue *v1alpha1.TektonKueue) error {
	if _, err := common.PipelineReady(r.pipelineInformer); err != nil {
		if err.Error() == common.PipelineNotReady || errors.Is(err, v1alpha1.DEPENDENCY_UPGRADE_PENDING_ERR) {
			TektonKueue.Status.MarkDependencyInstalling("tekton-pipelines is still installing")
			// wait for pipeline status to change
			return v1alpha1.REQUEUE_EVENT_AFTER
		}
		// (tektonpipeline.operator.tekton.dev instance not available yet)
		TektonKueue.Status.MarkDependencyMissing("tekton-pipelines does not exist")
		return err
	}

	// Tekton Kueue's webhook gets its certificates from cert-manager, so nothing
	// is installed until cert-manager and Kueue are both there. The Kueue version
	// is the one that Tekton Kueue's controller uses.
	discoveryClient := r.kubeClientSet.Discovery()
	for _, gv := range []string{"cert-manager.io/v1", "kueue.x-k8s.io/v1beta2"} {
		if _, err := discoveryClient.ServerResourcesForGroupVersion(gv); err != nil {
			TektonKueue.Status.MarkDependencyMissing(fmt.Sprintf("API %s does not exist. Please install %s", gv, gv))
			return err
		}
	}

	return nil
}
