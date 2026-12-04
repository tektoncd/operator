# Tests

## Upgrade

Install the latest released operator, create workloads, upgrade to the current
checkout, assert TektonConfig pre/post upgrade versions, then re-check workloads.

```bash
# Cluster already exists
export E2E_SKIP_CLUSTER_CREATION=true
export KO_DOCKER_REPO=<container image registry>
./test/upgrade.sh
```

Optional: set `UPGRADE_VERSION` (default `upgrade-test-<git-short-sha>`). The
script patches `VERSION` in the operator Deployment and `tekton-operator-info`
ConfigMap before `make apply` so upgrade hooks actually run.

`UPGRADE_PROFILE` selects what TektonConfig is upgraded:

- `default` (the nightly and `/test upgrade`): after the release install is
  Ready, set `spec.pruner.disabled=true` and `spec.tektonpruner.disabled=false`,
  then upgrade. The workload is one `Task` and one `TaskRun`.
- `all`: also install cert-manager and upstream Kueue, and enable Shipwright
  and Tekton Kueue. Multi-cluster stays disabled, so the proxy and syncer are
  not installed.

```bash
UPGRADE_PROFILE=all ./test/upgrade.sh
```

### CI

- **Main component bump**: a pull request into `main` that changes
  `components.yaml` runs the default upgrade job from `.github/workflows/ci.yaml`.
  CI summary fails if the upgrade fails. Release-branch bumps and other PRs skip it.
- **Nightly** (periodic): `.github/workflows/upgrade.yml` runs at 02:00 UTC
  on `main` with `UPGRADE_PROFILE=default`.
- **Upgrade all** (periodic): `.github/workflows/upgrade-all.yml` runs at
  04:00 UTC on `main` with `UPGRADE_PROFILE=all`. It is not a PR check.
- **On demand on a PR**: comment `/test upgrade` (requires write access). See
  `.github/workflows/slash.yml`. That runs the default profile against the PR head.
- **Manual**: Actions → "Upgrade" or "Upgrade all" → Run workflow.

## Run E2E Tests Locally

To run run e2e tests locally (outside Tektoncd Plumbing CI):

If cluster is already available, then skip creation of GKE cluster by setting
`E2E_SKIP_CLUSTER_CREATION` environment variable:

```bash
export E2E_SKIP_CLUSTER_CREATION=true
```

If operator is already installed. (For example installed using any of the releases for Kubernetes or OpenShift),
then skip operator installation by setting `E2E_SKIP_OPERATOR_INSTALLATION` environment variable:

```bash
export E2E_SKIP_OPERATOR_INSTALLATION=true
```

Else, set `KO_DOCKER_ENV` so that operator resources could be installed before running 
e2e tests.

```bash
unset E2E_SKIP_OPERATOR_INSTALLATION
export KO_DOCKER_REPO=<container image registry>
```

Then run:

```shell script
./test/e2e-tests.sh
```

## Example 1: Testing in dev

if a cluster is already available and if we are testing code in development, then set `E2E_SKIP_CLUSTER_CREATION` variable to skip initialization of a GKE cluster.

```shell script
export E2E_SKIP_CLUSTER_CREATION=true
KO_DOCKER_REPO=<container image registry>
./test/e2e-tests.sh
```

## Example 2: Testing an Operator release for OpenShift

To test an already released version of the operator build for OpenShift Platform, using an
already existing OpenShift Cluster.

Install the operator on OpenShift. Then,

```shell script
E2E_SKIP_CLUSTER_CREATION=true E2E_SKIP_OPERATOR_INSTALLATION=true TARGET=openshift ./test/e2e-tests.sh
```
