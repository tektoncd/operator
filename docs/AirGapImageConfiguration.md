<!--
---
linkTitle: "Air Gap Image Configuration"
weight: 101
---
-->

# Air Gap environment (aka disconnected environment)
When we have our cluster on a air gap or proxy environment,
we need to copy the actual images into our custom registry and update image details via environment variables on the operator deployment under the container `tekton-operator-lifecycle` as follows,
This will allow us to use images from our custom registry.

## Rewrite image registry 

You can rewrite the registry host of all images managed by the operator by setting the `TEKTON_REGISTRY_OVERRIDE` environment variable on the tekton-operator-lifecycle container. This keeps the original repository path and tag/digest, and only changes the registry host.

If not set, no change is applied (default behavior).


We can rewrite the actual registry `ghcr.io` of all images by simply set the environment variable `TEKTON_REGISTRY_OVERRIDE` ad follow:
```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: tekton-operator
  namespace: tekton-operator
spec:
  template:
    spec:
      containers:
        - name: tekton-operator-lifecycle
          env:
            # Optional: globally rewrite registry host for all images
            - name: TEKTON_REGISTRY_OVERRIDE
              value: my-internal-registry.io/my-tekton-folder
            # You can still specify per-image values; their registry host will be rewritten to the override above
            - name: IMAGE_DASHBOARD_TEKTON_DASHBOARD
              value: ghcr.io/tektoncd/dashboard:v0.48.0
```
Behavior and precedence:

- If `TEKTON_REGISTRY_OVERRIDE` is unset, images are taken from per-image env vars (if set) or from the shipped defaults.
- If `TEKTON_REGISTRY_OVERRIDE` is set, the operator rewrites the registry host for all resolved images (from per-image env vars and defaults, including images with no matching per-image env var), for every component. The repository path and tag/digest are preserved.
- There is currently no per-image opt-out when the global override is set. To exempt specific images, do not set `TEKTON_REGISTRY_OVERRIDE` and rely solely on per-image env vars.
- Images passed to a controller as `*-image*` flags (e.g. `-entrypoint-image`, `-shell-image`, `-el-image`) are rewritten too, as is the `tkn` image of the legacy pruner CronJob (`IMAGE_JOB_PRUNER_TKN`).
- The rewrite is idempotent: an image that already starts with `<override>/` is left unchanged.
- The first path component is treated as the registry host only if it contains a `.` or a `:`, or is `localhost`. Images without a registry host keep their full path: `bitnami/postgresql` becomes `<override>/bitnami/postgresql`.

### Helm chart

With the Helm chart, set `registry` instead of the env var. It rewrites the registry of the operator's own images (operator and webhook) and sets `TEKTON_REGISTRY_OVERRIDE` on the operator, which then rewrites the webhook proxy (`IMAGE_PIPELINES_PROXY`) and pruner `tkn` (`IMAGE_JOB_PRUNER_TKN`) images at runtime:

```yaml
registry: my-internal-registry.io/my-tekton-folder
```

A `TEKTON_REGISTRY_OVERRIDE` entry in `operator.additionalEnvs` takes precedence over `registry`.

## Rewrite image one by one

We can also rewrite images one by one using the following:

##### Sample: images as environment variable in operator deployment
```yaml
example.com/tektoncd/dashboard:v0.48.0
            - name: IMAGE_JOB_PRUNER_TKN
              value: custom-example.com/tektoncd/tkn:v0.31.0
```

### Tekton instance update

Changing `TEKTON_REGISTRY_OVERRIDE` on an existing installation is picked up automatically: the operator refreshes the affected `TektonInstallerSets` on its next reconcile, no manual action needed.

If you instead change one of the per-image environment variables (`IMAGE_*`) without touching `TEKTON_REGISTRY_OVERRIDE`, you will need to refresh the `TektonInstallerSets` manually so the new value can be taken into account.

```bash
kubectl delete tektoninstallerset <installer-set-name>
```

### List of image environment variables

#### Images supported in kubernetes

| Component              | Container/Args name                | Environment Variable                               |
|------------------------|------------------------------------|----------------------------------------------------|
| Chains                 | tekton-chains-controller           | `IMAGE_CHAINS_TEKTON_CHAINS_CONTROLLER`            |
| Dashboard              | tekton-dashboard                   | `IMAGE_DASHBOARD_TEKTON_DASHBOARD`                 |                        |
| Manual Approval Gate   | manual-approval                    | `IMAGE_MAG_MANUAL_APPROVAL`                        |
| Manual Approval Gate   | tekton-taskgroup-controller        | `IMAGE_MAG_TEKTON_TASKGROUP_CONTROLLER`            |
| Pipeline               | arg:entrypoint-image               | `IMAGE_PIPELINES_ARG__ENTRYPOINT_IMAGE`            |
| Pipeline               | arg:git-image                      | `IMAGE_PIPELINES_ARG__GIT_IMAGE`                   |
| Pipeline               | arg:nop-image                      | `IMAGE_PIPELINES_ARG__NOP_IMAGE`                   |
| Pipeline               | arg:shell-image                    | `IMAGE_PIPELINES_ARG__SHELL_IMAGE`                 |
| Pipeline               | arg:shell-image-win                | `IMAGE_PIPELINES_ARG__SHELL_IMAGE_WIN`             |
| Pipeline               | arg:workingdirinit-image           | `IMAGE_PIPELINES_ARG__WORKINGDIRINIT_IMAGE`        |
| Pipeline               | controller (resolvers controller)  | `IMAGE_PIPELINES_CONTROLLER`                       |
| Pipeline               | tekton-events-controller           | `IMAGE_PIPELINES_TEKTON_EVENTS_CONTROLLER`         |
| Pipeline               | tekton-pipelines-controller        | `IMAGE_PIPELINES_TEKTON_PIPELINES_CONTROLLER`      |
| Pipeline               | webhook                            | `IMAGE_PIPELINES_WEBHOOK`                          |
| Results                | api                                | `IMAGE_RESULTS_API`                                |
| Results                | postgres                           | `IMAGE_RESULTS_POSTGRES`                           |
| Results                | db-migrate                         | `IMAGE_RESULTS_DB_MIGRATE`                         |
| Results                | watcher                            | `IMAGE_RESULTS_WATCHER`                            |
| Triggers               | arg:el-image                       | `IMAGE_TRIGGERS_ARG__EL_IMAGE`                     |
| Triggers               | tekton-triggers-controller         | `IMAGE_TRIGGERS_TEKTON_TRIGGERS_CONTROLLER`        |
| Triggers               | tekton-triggers-core-interceptors  | `IMAGE_TRIGGERS_TEKTON_TRIGGERS_CORE_INTERCEPTORS` |
| Triggers               | webhook                            | `IMAGE_TRIGGERS_WEBHOOK`                           |
| Pipelines Proxy        | webhook Proxy image                | `IMAGE_PIPELINES_PROXY`                            |
| Pruner CronJob         | image used in pruner cronJob       | `IMAGE_JOB_PRUNER_TKN`                             |
| Tekton Pruner          | image used by pruner controller    | `IMAGE_PRUNER_CONTROLLER`                          |
| Tekton Pruner          | image used by pruner webhook       | `IMAGE_PRUNER_WEBHOOK`                             |
| Tekton Kueue           | controller                         | `IMAGE_KUEUE_MANAGER`                             |
| Tekton Kueue           | webhook                            | `IMAGE_KUEUE_WEBHOOK`                             |
| Multicluster Proxy AAE | proxy-aae                          | `IMAGE_MULTICLUSTERPROXYAAE_PROXY_AAE`          |
| Syncer Service         | workload-controller                | `IMAGE_SYNCER_SERVICE_WORKLOAD_CONTROLLER`         |


#### Images supported in OpenShift
Supports all the images listed above in kubernetes and following are specific to OpenShift

| Component            | Container/Args name               | Environment Variable                      |
|----------------------|-----------------------------------|-------------------------------------------|
| Pipeline-as-code     | pac-controller                    | `IMAGE_PAC_PAC_CONTROLLER`                |
| Pipeline-as-code     | pac-webhook                       | `IMAGE_PAC_PAC_WEBHOOK`                   |
| Pipeline-as-code     | pac-watcher                       | `IMAGE_PAC_PAC_WATCHER`                   |
| Console Plugin (PF5) | console-plugin                    | `IMAGE_PIPELINES_CONSOLE_PLUGIN_LEGACY`   |
| Console Plugin (PF6) | console-plugin                    | `IMAGE_PIPELINES_CONSOLE_PLUGIN`          |
| Results              | retention-policy-agent            | `IMAGE_RESULTS_RETENTION_POLICY_AGENT`    |
| Addons               |                                   | `IMAGE_ADDONS_BUILD`                      |
| Addons               |                                   | `IMAGE_ADDONS_GENERATE`                   |
| Addons               |                                   | `IMAGE_ADDONS_GEN_ENV_FILE`               |
| Addons               |                                   | `IMAGE_ADDONS_GIT_RUN`                    |
| Addons               |                                   | `IMAGE_ADDONS_KN`                         |
| Addons               |                                   | `IMAGE_ADDONS_LOAD_SCRIPTS`               |
| Addons               |                                   | `IMAGE_ADDONS_MAVEN_GENERATE`             |
| Addons               |                                   | `IMAGE_ADDONS_MAVEN_GOALS`                |
| Addons               |                                   | `IMAGE_ADDONS_MVN_SETTINGS`               |
| Addons               |                                   | `IMAGE_ADDONS_OC`                         |
| Addons               |                                   | `IMAGE_ADDONS_PARAM_BUILDER_IMAGE`        |
| Addons               |                                   | `IMAGE_ADDONS_PARAM_GITINITIMAGE`         |
| Addons               |                                   | `IMAGE_ADDONS_PARAM_KN_IMAGE`             |
| Addons               |                                   | `IMAGE_ADDONS_PARAM_MAVEN_IMAGE`          |
| Addons               |                                   | `IMAGE_ADDONS_PARAM_TKN_IMAGE`            |
| Addons               |                                   | `IMAGE_ADDONS_PREPARE`                    |
| Addons               |                                   | `IMAGE_ADDONS_REPORT`                     |
| Addons               |                                   | `IMAGE_ADDONS_S2I_BUILD`                  |
| Addons               |                                   | `IMAGE_ADDONS_S2I_GENERATE`               |
| Addons               |                                   | `IMAGE_ADDONS_SKOPEO_COPY`                |
| Addons               |                                   | `IMAGE_ADDONS_SKOPEO_RESULTS`             |
| Addons               |                                   | `IMAGE_ADDONS_TKN`                        |
| Addons               |                                   | `IMAGE_ADDONS_TKN_CLI_SERVE`              |
| Addons               |                                   | `IMAGE_ADDONS_TKN_CLI_SERVE_INIT_CONFIG`  |

#### OpenShift Console Plugin Compatibility
When deploying the Tekton Operator on OpenShift Container Platform (OCP) with the console plugin enabled, you must account for your OCP version.

Starting with **OpenShift 4.22**, the console plugin was upgraded to use PatternFly 6 (PF6), while earlier versions use PatternFly 5 (PF5). To ensure compatibility, you need to provide both of the following environment variables:

`IMAGE_PIPELINES_CONSOLE_PLUGIN`: Point this to the **PF6** image.

`IMAGE_PIPELINES_CONSOLE_PLUGIN_LEGACY`: Point this to the **PF5** image.

**Note:** You do not need to manually configure which image to use at runtime. The operator will automatically detect your OCP version and deploy the correct console plugin image.