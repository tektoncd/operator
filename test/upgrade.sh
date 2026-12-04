#!/usr/bin/env bash

# Copyright 2020 The Tekton Authors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Upgrade test:
#   1. Install latest released operator
#   2. Record/assert release TektonConfig version (baseline)
#   3. Switch the release install to the event-based pruner (cron pruner off)
#   4. Create workloads and wait for success
#   5. Upgrade to current HEAD (with an explicit VERSION bump)
#   6. Assert pre/post upgrade versions match the new VERSION
#   7. Assert component CRs Ready and no InstallerSets on the old release-version
#   8. Re-check that pre-upgrade workloads survived and new workloads succeed
#
# UPGRADE_PROFILE=all also installs cert-manager and upstream Kueue, then enables
# Shipwright and Tekton Kueue before upgrade. Multi-cluster stays off: the proxy
# and syncer need a second cluster, and the proxy serving cert is OpenShift-only.
# That profile is the separate nightly/manual workflow, not /test upgrade.
#
# Local (cluster already exists):
#   E2E_SKIP_CLUSTER_CREATION=true KO_DOCKER_REPO=<registry> ./test/upgrade.sh
#
# CI (Kind):
#   ./hack/setup-kind.sh ... --e2e-script ./test/upgrade.sh --e2e-env ./test/e2e-tests-kind.env

source $(dirname $0)/e2e-common.sh
set -ueo pipefail

TARGET=${TARGET:-kubernetes}
E2E_SKIP_CLUSTER_CREATION=${E2E_SKIP_CLUSTER_CREATION:-"false"}
UPGRADE_NS=operator-upgrade-test
UPGRADE_VERSION=${UPGRADE_VERSION:-"upgrade-test-$(git rev-parse --short HEAD)"}
# default: release install, then event-based pruner.
# all: also cert-manager, upstream Kueue, Shipwright, and Tekton Kueue.
UPGRADE_PROFILE=${UPGRADE_PROFILE:-default}
# Matches the Kueue module tekton-kueue v0.5.0 builds against.
KUEUE_VERSION=${KUEUE_VERSION:-v0.19.14}
KUEUE_NAMESPACE=kueue-system
SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)
RELEASE_VERSION_LABEL_KEY='operator.tekton.dev/release-version'

case "${UPGRADE_PROFILE}" in
  default|all) ;;
  *) fail_test "unknown UPGRADE_PROFILE ${UPGRADE_PROFILE} (want default or all)" ;;
esac

echo "upgrade test platform: ${TARGET}"
echo "upgrade profile: ${UPGRADE_PROFILE}"
echo "upgrade version: ${UPGRADE_VERSION}"

# create cluster unless skipped (Kind CI sets E2E_SKIP_CLUSTER_CREATION=true)
if [[ "${E2E_SKIP_CLUSTER_CREATION}" != "true" ]]; then
  initialize $@
fi

function set_upgrade_operator_version() {
  local operator_yaml="config/${TARGET}/base/operator.yaml"
  local info_yaml="config/base/config-info.yaml"

  echo ">> Setting operator VERSION to ${UPGRADE_VERSION}"
  # Portable in-place sed (GNU and BSD)
  sed -i.bak "s/value: \"devel\"/value: \"${UPGRADE_VERSION}\"/g" "${operator_yaml}"
  sed -i.bak "s/version: \"devel\"/version: \"${UPGRADE_VERSION}\"/g" "${info_yaml}"
  rm -f "${operator_yaml}.bak" "${info_yaml}.bak"
}

function create_pre_upgrade_workloads() {
  echo ">> Creating pre-upgrade workloads"
  kubectl apply -f "${SCRIPT_DIR}/upgrade/workloads-pre.yaml"
  wait_for_taskrun_success upgrade-echo-pre
}

function wait_for_taskrun_success() {
  local name=${1}
  echo ">> Waiting for TaskRun ${name} to succeed"
  # Succeeded condition is True when the TaskRun completed successfully
  if ! kubectl wait --for=condition=Succeeded=True "taskrun/${name}" -n "${UPGRADE_NS}" --timeout=10m; then
    echo "TaskRun ${name} did not succeed:"
    kubectl get taskrun "${name}" -n "${UPGRADE_NS}" -o yaml || true
    fail_test "TaskRun ${name} failed or timed out"
  fi
}

# Record the release operator version from the cluster and assert it looks like a
# real release install (not already our upgrade VERSION). Prevents a silent
# fresh-install of HEAD from passing as an "upgrade".
function record_and_assert_release_baseline() {
  echo ">> Recording pre-upgrade TektonConfig version baseline"
  PRE_UPGRADE_VERSION=$(current_tektonconfig_version)
  PRE_UPGRADE_VERSION=$(echo -n "${PRE_UPGRADE_VERSION}" | tr -d '[:space:]')
  export PRE_UPGRADE_VERSION

  if [[ -z "${PRE_UPGRADE_VERSION}" ]]; then
    fail_test "TektonConfig release-version label is empty after installing the release"
  fi
  if [[ "${PRE_UPGRADE_VERSION}" == "${UPGRADE_VERSION}" ]]; then
    fail_test "pre-upgrade version already equals UPGRADE_VERSION (${UPGRADE_VERSION}); not a release→HEAD upgrade"
  fi

  local info_version
  info_version=$(version_from_info_cm)
  info_version=$(echo -n "${info_version}" | tr -d '[:space:]')
  if [[ "${PRE_UPGRADE_VERSION}" != "${info_version}" ]]; then
    fail_test "TektonConfig version (${PRE_UPGRADE_VERSION}) != tekton-operator-info (${info_version})"
  fi

  echo "pre-upgrade baseline version: ${PRE_UPGRADE_VERSION} (release tag: ${INSTALLED_RELEASE_TAG:-unknown})"
}

function assert_component_cr_ready() {
  local kind=${1}
  local name=${2}
  local ready
  if ! kubectl get "${kind}" "${name}" >/dev/null 2>&1; then
    fail_test "expected ${kind}/${name} to exist after upgrade"
  fi
  ready=$(kubectl get "${kind}" "${name}" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')
  if [[ "${ready}" != "True" ]]; then
    kubectl get "${kind}" "${name}" -o yaml || true
    fail_test "${kind}/${name} not Ready after upgrade (status=${ready})"
  fi
  echo "${kind}/${name} Ready=True"
}

# After a profile patch TektonConfig can still look Ready on the old release
# label. Wait until the newly enabled CR exists and is Ready.
function wait_component_cr_ready() {
  local kind=${1}
  local name=${2}
  local timeout_secs=${3:-${UPGRADE_PROFILE_READY_TIMEOUT:-900}}
  local start ready
  start=$(date +%s)
  echo ">> Waiting for ${kind}/${name} Ready (timeout ${timeout_secs}s)"
  until false; do
    if (( $(date +%s) - start >= timeout_secs )); then
      kubectl get "${kind}" "${name}" -o yaml 2>/dev/null || true
      fail_test "${kind}/${name} did not become Ready within ${timeout_secs}s"
    fi
    if kubectl get "${kind}" "${name}" >/dev/null 2>&1; then
      ready=$(kubectl get "${kind}" "${name}" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')
      if [[ "${ready}" == "True" ]]; then
        echo "${kind}/${name} Ready=True"
        return 0
      fi
    fi
    sleep 5
  done
}

function assert_components_ready_after_upgrade() {
  echo ">> Asserting component CRs are Ready after upgrade"
  assert_component_cr_ready tektonpipelines pipeline
  assert_component_cr_ready tektontriggers trigger
  assert_component_cr_ready tektonchains chain
  if [[ "${TARGET}" != "openshift" ]]; then
    assert_component_cr_ready tektondashboards dashboard
  fi
  assert_event_pruner_enabled
  if [[ "${UPGRADE_PROFILE}" == "all" ]]; then
    assert_all_profile_components_ready
  fi
}

function assert_no_installersets_on_old_release() {
  local old_version=${PRE_UPGRADE_VERSION}
  echo ">> Asserting no TektonInstallerSets remain on release-version=${old_version}"
  local leftover
  leftover=$(kubectl get tektoninstallersets \
    -l "${RELEASE_VERSION_LABEL_KEY}=${old_version}" \
    -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' || true)
  if [[ -n "${leftover}" ]]; then
    echo "InstallerSets still labeled with old release-version ${old_version}:"
    echo "${leftover}"
    kubectl get tektoninstallersets -l "${RELEASE_VERSION_LABEL_KEY}=${old_version}" -o wide || true
    fail_test "InstallerSets still carry old release-version ${old_version}"
  fi
  echo "no InstallerSets with ${RELEASE_VERSION_LABEL_KEY}=${old_version}"
}

function assert_upgrade_versions() {
  local expected=${UPGRADE_VERSION}
  echo ">> Asserting TektonConfig upgrade versions == ${expected}"

  local pre
  local post
  pre=$(kubectl get tektonconfig config -o jsonpath="{.status.annotations.operator\.tekton\.dev/pre-upgrade-version}")
  post=$(kubectl get tektonconfig config -o jsonpath="{.status.annotations.operator\.tekton\.dev/post-upgrade-version}")

  if [[ "${pre}" != "${expected}" ]]; then
    fail_test "pre-upgrade-version: want ${expected}, got ${pre}"
  fi
  if [[ "${post}" != "${expected}" ]]; then
    fail_test "post-upgrade-version: want ${expected}, got ${post}"
  fi
  echo "pre-upgrade-version and post-upgrade-version match ${expected}"
}

function verify_workloads_after_upgrade() {
  echo ">> Verifying pre-upgrade Task still exists"
  kubectl get task upgrade-echo -n "${UPGRADE_NS}" >/dev/null \
    || fail_test "Task upgrade-echo missing after upgrade"

  echo ">> Verifying pre-upgrade TaskRun still exists and succeeded"
  local pre_cond
  pre_cond=$(kubectl get taskrun upgrade-echo-pre -n "${UPGRADE_NS}" \
    -o jsonpath='{.status.conditions[?(@.type=="Succeeded")].status}')
  if [[ "${pre_cond}" != "True" ]]; then
    fail_test "pre-upgrade TaskRun no longer Succeeded after upgrade (status=${pre_cond})"
  fi

  echo ">> Creating post-upgrade TaskRun"
  kubectl apply -f "${SCRIPT_DIR}/upgrade/workloads-post.yaml"
  wait_for_taskrun_success upgrade-echo-post
}

function patch_tektonconfig() {
  local patch=${1}
  kubectl patch tektonconfig config --type merge -p "${patch}" \
    || fail_test "failed to patch TektonConfig"
}

# The auto-created TektonConfig turns the cron pruner on and the event-based
# pruner off. Both cannot be enabled. Switch before upgrade so the release
# operator installs TektonPruner and HEAD has to upgrade that InstallerSet.
function enable_event_pruner() {
  echo ">> Disabling cron pruner and enabling event-based TektonPruner"
  patch_tektonconfig '{"spec":{"pruner":{"disabled":true},"tektonpruner":{"disabled":false}}}'
}

function enable_all_components() {
  local platform_patch
  echo ">> Enabling event-based pruner, Shipwright, and Tekton Kueue"
  # Shipwright reads platforms.openshift on OpenShift and platforms.kubernetes
  # elsewhere. multi-cluster-disabled must be set: enabling Kueue does not
  # default it, and false installs the proxy and syncer.
  if [[ "${TARGET}" == "openshift" ]]; then
    platform_patch='"platforms":{"openshift":{"shipwrightBuild":{"enabled":true}}}'
  else
    platform_patch='"platforms":{"kubernetes":{"shipwrightBuild":{"enabled":true}}}'
  fi
  patch_tektonconfig "{\"spec\":{\"pruner\":{\"disabled\":true},\"tektonpruner\":{\"disabled\":false},${platform_patch},\"kueue\":{\"disabled\":false,\"multi-cluster-disabled\":true,\"config.yaml\":{\"queueName\":\"pipelines-queue\"}}}}"
}

function install_upstream_kueue() {
  local url="https://github.com/kubernetes-sigs/kueue/releases/download/${KUEUE_VERSION}/manifests.yaml"
  echo ">> Installing Kueue ${KUEUE_VERSION}"
  # Apply twice: the first pass installs CRDs, the second installs the controller.
  kubectl apply --server-side --force-conflicts -f "${url}" \
    || fail_test "Kueue install failed"
  kubectl wait --for=condition=Established crd/multikueueclusters.kueue.x-k8s.io --timeout=180s \
    || fail_test "Kueue MultiKueueCluster CRD did not become established"
  kubectl apply --server-side --force-conflicts -f "${url}" \
    || fail_test "Kueue install failed on second apply"
  kubectl wait --for=condition=Available deployment/kueue-controller-manager -n "${KUEUE_NAMESPACE}" --timeout=300s \
    || fail_test "Kueue controller did not become ready"
}

function assert_event_pruner_enabled() {
  local cron_disabled event_disabled
  cron_disabled=$(kubectl get tektonconfig config -o jsonpath='{.spec.pruner.disabled}')
  event_disabled=$(kubectl get tektonconfig config -o jsonpath='{.spec.tektonpruner.disabled}')
  if [[ "${cron_disabled}" != "true" ]]; then
    fail_test "cron pruner still enabled (spec.pruner.disabled=${cron_disabled})"
  fi
  if [[ "${event_disabled}" != "false" ]]; then
    fail_test "event-based pruner not enabled (spec.tektonpruner.disabled=${event_disabled})"
  fi
  assert_component_cr_ready tektonpruners pruner
}

function assert_all_profile_components_ready() {
  echo ">> Asserting Shipwright and Tekton Kueue are Ready"
  assert_component_cr_ready shipwrightbuilds shipwright-build
  assert_component_cr_ready tektonkueues kueue
  if kubectl get tektonmulticlusterproxyaae multicluster-proxy-aae >/dev/null 2>&1; then
    fail_test "multicluster proxy is installed; multi-cluster should stay disabled"
  fi
  if kubectl get syncerservice syncer-service >/dev/null 2>&1; then
    fail_test "syncer is installed; multi-cluster should stay disabled"
  fi
}

function configure_upgrade_profile() {
  case "${UPGRADE_PROFILE}" in
    all)
      enable_all_components
      ;;
    default)
      enable_event_pruner
      ;;
  esac
  # Profile patch can leave TektonConfig Ready on the old release version.
  # Wait for the new CRs before the TektonConfig check and assertions.
  wait_component_cr_ready tektonpruners pruner
  if [[ "${UPGRADE_PROFILE}" == "all" ]]; then
    wait_component_cr_ready shipwrightbuilds shipwright-build
    wait_component_cr_ready tektonkueues kueue
  fi
  tektonconfig_ready_wait "${UPGRADE_PROFILE_READY_TIMEOUT:-900}"
  assert_event_pruner_enabled
  if [[ "${UPGRADE_PROFILE}" == "all" ]]; then
    assert_all_profile_components_ready
  fi
}

if [[ "${UPGRADE_PROFILE}" == "all" ]]; then
  header "Install cert-manager and upstream Kueue"
  install_cert_manager
  install_upstream_kueue
fi

header "Install latest released operator"
install_latest_released_version ${TARGET}
tektonconfig_ready_wait

header "Assert pre-upgrade release baseline"
record_and_assert_release_baseline

header "Configure TektonConfig (${UPGRADE_PROFILE})"
configure_upgrade_profile

header "Create pre-upgrade workloads"
create_pre_upgrade_workloads

header "Upgrade to current HEAD"
set_upgrade_operator_version
install_operator_resources
tektonconfig_ready_wait "${UPGRADE_PROFILE_READY_TIMEOUT:-900}"

header "Assert upgrade versions"
assert_upgrade_versions

header "Assert components Ready and InstallerSets upgraded"
assert_components_ready_after_upgrade
assert_no_installersets_on_old_release

header "Re-check workloads after upgrade"
verify_workloads_after_upgrade

success
