//go:build e2e
// +build e2e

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

package common

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tektoncd/operator/test/client"
	"github.com/tektoncd/operator/test/resources"
	"github.com/tektoncd/operator/test/utils"
	pipelinev1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/pointer"
)

// TestTektonPipelineArtifactsFeatureFlag verifies the "enable-artifacts" feature flag
// end-to-end: a Task step that references the artifacts path is rejected by the
// validating webhook while the flag is disabled (the default), and once the flag is
// enabled on TektonPipeline, a TaskRun step can write artifacts that are recorded in
// the TaskRun status.
func TestTektonPipelineArtifactsFeatureFlag(t *testing.T) {
	crNames := utils.GetResourceNames()

	clients := client.Setup(t, crNames.TargetNamespace)

	// Cleanup handlers
	utils.CleanupOnInterrupt(func() { utils.TearDownPipeline(clients, crNames.TektonPipeline) })
	utils.CleanupOnInterrupt(func() { utils.TearDownNamespace(clients, crNames.TargetNamespace) })
	defer utils.TearDownNamespace(clients, crNames.TargetNamespace)
	defer utils.TearDownPipeline(clients, crNames.TektonPipeline)

	// Ensure no TektonConfig exists (required for TektonPipeline to work independently)
	resources.EnsureNoTektonConfigInstance(t, clients, crNames)

	t.Run("artifacts-disabled-by-default", func(t *testing.T) {
		_, err := resources.EnsureTektonPipelineWithArtifactsExists(clients.TektonPipeline(), crNames, pointer.Bool(false))
		if err != nil {
			t.Fatalf("TektonPipeline %q failed to create: %v", crNames.TektonPipeline, err)
		}

		resources.AssertTektonPipelineCRReadyStatus(t, clients, crNames)

		assertEnableArtifactsFlag(t, clients, crNames.TargetNamespace, "false")

		// While the feature flag is disabled, a step referencing the artifacts
		// path must be rejected by the validating webhook.
		taskRun := artifactsTaskRun(crNames.TargetNamespace, "artifacts-disabled-")
		_, err = clients.TektonClient.TaskRuns(crNames.TargetNamespace).Create(context.TODO(), taskRun, metav1.CreateOptions{})
		if err == nil {
			t.Fatal("expected TaskRun using step artifacts to be rejected while enable-artifacts is false, got no error")
		}
		if !strings.Contains(err.Error(), "enable-artifacts") {
			t.Fatalf("expected rejection to mention 'enable-artifacts', got: %v", err)
		}
		t.Logf("TaskRun correctly rejected while enable-artifacts is false: %v", err)
	})

	t.Run("artifacts-enabled", func(t *testing.T) {
		// Clean up the TektonPipeline from the previous subtest so the flag can be re-created with a new value.
		utils.TearDownPipeline(clients, crNames.TektonPipeline)

		_, err := resources.EnsureTektonPipelineWithArtifactsExists(clients.TektonPipeline(), crNames, pointer.Bool(true))
		if err != nil {
			t.Fatalf("TektonPipeline %q failed to create: %v", crNames.TektonPipeline, err)
		}

		resources.AssertTektonPipelineCRReadyStatus(t, clients, crNames)

		assertEnableArtifactsFlag(t, clients, crNames.TargetNamespace, "true")

		taskRun := artifactsTaskRun(crNames.TargetNamespace, "artifacts-enabled-")
		createdTaskRun, err := clients.TektonClient.TaskRuns(crNames.TargetNamespace).Create(context.TODO(), taskRun, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("Failed to create TaskRun: %v", err)
		}
		t.Logf("Created TaskRun: %s", createdTaskRun.Name)

		err = resources.WaitForTaskRunHappy(
			clients.TektonClient,
			crNames.TargetNamespace,
			createdTaskRun.Name,
			func(tr *pipelinev1.TaskRun) (bool, error) {
				if tr.IsDone() {
					if tr.IsSuccessful() {
						return true, nil
					}
					return false, fmt.Errorf("TaskRun failed")
				}
				return false, nil
			},
		)
		if err != nil {
			t.Fatalf("TaskRun did not complete successfully: %v", err)
		}

		finalTaskRun, err := clients.TektonClient.TaskRuns(crNames.TargetNamespace).Get(context.TODO(), createdTaskRun.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("Failed to get TaskRun: %v", err)
		}

		if finalTaskRun.Status.Artifacts == nil || len(finalTaskRun.Status.Artifacts.Outputs) == 0 {
			t.Fatalf("expected TaskRun status to contain output artifacts, got: %+v", finalTaskRun.Status.Artifacts)
		}

		found := false
		for _, output := range finalTaskRun.Status.Artifacts.Outputs {
			if output.Name == "image" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected an output artifact named 'image', got: %+v", finalTaskRun.Status.Artifacts.Outputs)
		}
		t.Log("TaskRun artifacts recorded in status as expected - enable-artifacts feature is working end-to-end")
	})
}

// assertEnableArtifactsFlag verifies the feature-flags ConfigMap has the expected value for "enable-artifacts".
func assertEnableArtifactsFlag(t *testing.T, clients *utils.Clients, targetNamespace, expectedValue string) {
	t.Helper()
	cm, err := clients.KubeClient.CoreV1().ConfigMaps(targetNamespace).Get(context.Background(), "feature-flags", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Failed to get feature-flags ConfigMap: %v", err)
	}
	if cm.Data["enable-artifacts"] != expectedValue {
		t.Fatalf("expected enable-artifacts=%s in feature-flags ConfigMap, got %q", expectedValue, cm.Data["enable-artifacts"])
	}
}

// artifactsTaskRun returns a TaskRun whose single step writes an output artifact
// to the path referenced by "$(step.artifacts.path)".
func artifactsTaskRun(namespace, generateName string) *pipelinev1.TaskRun {
	return &pipelinev1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: generateName,
			Namespace:    namespace,
		},
		Spec: pipelinev1.TaskRunSpec{
			TaskSpec: &pipelinev1.TaskSpec{
				Steps: []pipelinev1.Step{
					{
						Name:  "write-artifacts",
						Image: "busybox:stable",
						Script: `cat > $(step.artifacts.path) << 'EOF'
{
  "outputs": [
    {
      "name": "image",
      "values": [
        {
          "uri": "pkg:oci/busybox",
          "digest": {"sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
        }
      ]
    }
  ]
}
EOF
`,
					},
				},
			},
		},
	}
}
