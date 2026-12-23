<!--
---
linkTitle: "TektonConfig"
weight: 1
---
-->
# Tekton Config

TektonConfig custom resource is the top most component of the operator which allows user to install and customize all other
components at a single place.

Operator provides support for installing and managing following operator components through `TektonConfig`:

- [TektonPipeline](./TektonPipeline.md)
- [TektonTrigger](./TektonTrigger.md)

Other than the above components depending on the platform operator also provides support for

- On both Kubernetes and OpenShift
  - [TektonChain](./TektonChain.md)
  - [TektonResult](./TektonResult.md)
  - [ManualApprovalGate](./ManualApprovalGate.md)
  - [ShipwrightBuild](./ShipwrightBuild.md) (installed via `spec.platforms.<platform>.shipwrightBuild`)
- On Kubernetes
  - [TektonDashboard](./TektonDashboard.md)
  - [OpenShiftPipelinesAsCode](./OpenShiftPipelinesAsCode.md) (installed via `spec.platforms.kubernetes.pipelinesAsCode`; same CRD/kind as on OpenShift)
- On OpenShift
  - [TektonAddon](./TektonAddon.md)
  - [OpenShiftPipelinesAsCode](./OpenShiftPipelinesAsCode.md)
  - [SharedResource](./SharedResource.md) (installed via `spec.platforms.openshift.sharedResource`)
- When Tekton Kueue multi-cluster is enabled with Hub role (both Kubernetes and OpenShift)
  - [TektonMulticlusterProxyAAE](./TektonMulticlusterProxyAAE.md)

The TektonConfig CR provides the following features

```yaml
apiVersion: operator.tekton.dev/v1alpha1
kind: TektonConfig
metadata:
  name: config
spec:
  targetNamespace: tekton-pipelines
  targetNamespaceMetadata:
    labels: {}
    annotations: {}
  profile: all
  config:
    nodeSelector: <>
    tolerations: []
    priorityClassName: system-cluster-critical
  chain:
    disabled: false
  manualApproval:
    disabled: true
  pipeline:
    await-sidecar-readiness: true
    coschedule: workspaces
    disable-creds-init: false
    disable-home-env-overwrite: true
    disable-working-directory-overwrite: true
    disable-inline-spec: "pipeline,pipelinerun,taskrun"
    enable-api-fields: beta
    enable-bundles-resolver: true
    enable-cel-in-whenexpression: false
    enable-cluster-resolver: true
    enable-custom-tasks: true
    enable-git-resolver: true
    enable-hub-resolver: true
    enable-param-enum: false
    enable-provenance-in-status: true
    enable-step-actions: false
    enforce-nonfalsifiability: none
    keep-pod-on-cancel: false
    max-result-size: 4096
    metrics.count.enable-reason: false
    metrics.pipelinerun.duration-type: histogram
    metrics.pipelinerun.level: pipeline
    metrics.taskrun.duration-type: histogram
    metrics.taskrun.level: task
    # Tracing configuration (optional)
    # traces.enabled: true
    # traces.endpoint: "http://jaeger-collector.jaeger.svc.cluster.local:4318/v1/traces"
    # traces.credentialsSecret: ""
    require-git-ssh-secret-known-hosts: false
    results-from: termination-message
    running-in-environment-with-injected-sidecars: true
    send-cloudevents-for-runs: false
    set-security-context: false
    trusted-resources-verification-no-match-policy: ignore
    performance:
      disable-ha: false
      buckets: 1
      replicas: 1
      threads-per-controller: 2
      kube-api-qps: 5.0
      kube-api-burst: 10
    options:
      disabled: false
      configMaps: {}
      deployments: {}
      webhookConfigurationOptions: {}
  pruner:
    disabled: false
    schedule: "0 8 * * *"
    resources:
      - taskrun
      - pipelinerun
    keep: 3
    # keep-since: 1440
    # NOTE: you can use either "keep" or "keep-since", not both
    prune-per-resource: true
  dashboard:
    readonly: true
    options:
      disabled: false
      configMaps: {}
      deployments: {}
      webhookConfigurationOptions: {}
  result:
    disabled: false
    is_external_db: false
    options: {}
    performance:
      disable-ha: false
      buckets: 1
      replicas: 1
  trigger:
    disabled: false
platforms:
    openshift:   # or `kubernetes:` on Kubernetes clusters
      pipelinesAsCode:
        additionalPACControllers:
          <controllerName>:
            enable: true
            configMapName:
            secretName:
            settings:
        enable: true
        settings:
          application-name: Pipelines as Code CI
          auto-configure-new-github-repo: "false"
          bitbucket-cloud-check-source-ip: "true"
          custom-console-name: ""
          custom-console-url: ""
          custom-console-url-pr-details: ""
          custom-console-url-pr-tasklog: ""
          error-detection-from-container-logs: "false"
          error-detection-max-number-of-lines: "50"
          error-detection-simple-regexp:
            ^(?P<filename>[^:]*):(?P<line>[0-9]+):(?P<column>[0-9]+):([
            ]*)?(?P<error>.*)
          error-log-snippet: "true"
          error-log-snippet-number-of-lines: "3"
          enable-cancel-in-progress-on-pull-requests: "false"
          enable-cancel-in-progress-on-push: "false"
          hub-catalog-name: tekton
          hub-url: https://api.hub.tekton.dev/v1
          require-ok-to-test-sha: "false"
          skip-push-event-for-pr-commits: "true"
          remote-tasks: "true"
          secret-auto-create: "true"
          secret-github-app-token-scoped: "true"
      shipwrightBuild:
        enabled: false
      sharedResource:   # OpenShift only
        enabled: false
      options:
        disabled: false
        configMaps: {}
        deployments: {}
        webhookConfigurationOptions: {}
```

Look for the particular section to understand a particular field in the spec.

### Target Namespace

This allows user to choose a namespace to install the Tekton Components such as pipelines, triggers.

By default, namespace would be `tekton-pipelines` for Kubernetes and `openshift-pipelines` for OpenShift.

**Note:** Namespace `openshift-operators` is not allowed in `OpenShift` as a `targetNamespace`.

### Target Namespace Metadata

`targetNamespaceMetadata` allows user to add their custom `labels` and `annotations` to the target namespace via TektonConfig CR.

### Profile

This allows user to choose which all components to install on the cluster.
There are 3 profiles available:

- `all`: This profile will install all components (TektonPipeline, TektonTrigger, TektonResult and TektonChain)
- `basic`: This profile will install only TektonPipeline, TektonTrigger, TektonResult and TektonChain component
- `lite`: This profile will install only TektonPipeline component

On Kubernetes, `all` profile will install `TektonDashboard` and on OpenShift `TektonAddon` will be installed.

### Config

Config provides fields to configure deployments created by the Operator.
This provides following fields:

- [`nodeSelector`][node-selector]
- [`tolerations`][tolerations]
- [`priorityClassName`][priorityClassName]

User can pass the required fields and this would be passed to all Operator components which will get added in all
deployments created by Operator.

Example:

```yaml
config:
  nodeSelector:
    key: value
  tolerations:
    - key: "key1"
      operator: "Equal"
      value: "value1"
      effect: "NoSchedule"
  priorityClassName: system-node-critical
```

This is an `Optional` section.

**NOTE**: If `spec.config.priorityClassName` is used, then the required [`priorityClass`][priorityClass] is
expected to be created by the user to get the Tekton resources pods in running state

### Pipeline

Pipeline section allows user to customize the Tekton pipeline features. This allow user to customize the values in configmaps.

Refer to [properties](./TektonPipeline.md#properties) section in TektonPipeline for available options.

Some of the fields have default values, so operator will add them if user haven't passed in CR. Other fields which
doesn't have default values won't be passed unless user specify them in CR. User can find those [here](./TektonPipeline.md#optional-properties).

Example:

```yaml
pipeline:
  disable-creds-init: false
  disable-home-env-overwrite: true
  disable-working-directory-overwrite: true
  enable-api-fields: stable
  enable-custom-tasks: false
  metrics.pipelinerun.duration-type: histogram
  metrics.pipelinerun.level: pipelinerun
  metrics.taskrun.duration-type: histogram
  metrics.taskrun.level: taskrun
  traces.enabled: true
  traces.endpoint: "http://jaeger-collector.jaeger.svc.cluster.local:4318/v1/traces"
  traces.credentialsSecret: "" # optional
  require-git-ssh-secret-known-hosts: false
  running-in-environment-with-injected-sidecars: true
  trusted-resources-verification-no-match-policy: ignore
  performance:
    replicas: 1
    disable-ha: false
    buckets: 1
    threads-per-controller: 2
    kube-api-qps: 5.0
    kube-api-burst: 10
```

### Chain

Chain section allows user to customize the Tekton Chain features. This allows user to customize the values in configmaps

Refer to [properties](https://github.com/tektoncd/operator/blob/main/docs/TektonChain.md#chain-config) section in TektonChain for available options

Example:

```yaml
chain:
  disabled: false # - `disabled` : if the value set as `true`, chains feature will be disabled (default: `false`)
  targetNamespace: tekton-pipelines
  generateSigningSecret: true # default value: false
  controllerEnvs:
    - name: MONGO_SERVER_URL # This is the only field supported at the moment which is optional and when added by user, it is added as env to Chains controller
      value: #value               # This can be provided same as env field of container
  artifacts.taskrun.format: in-toto
  artifacts.taskrun.storage: tekton,oci (comma separated values)
  artifacts.taskrun.signer: x509
  artifacts.oci.storage: oci (comma separated values)
  artifacts.oci.format: simplesigning
  artifacts.oci.signer: x509
  artifacts.pipelinerun.format: in-toto
  artifacts.pipelinerun.storage: tekton,oci (comma separated values)
  artifacts.pipelinerun.signer: x509
  storage.gcs.bucket: #value
  storage.oci.repository: #value
  storage.oci.repository.insecure: #value (boolean - true/false)
  storage.oci.encoding-format: #value (dsse or sigstore-bundle, default: dsse)
  storage.docdb.url: #value
  storage.grafeas.projectid: #value
  storage.grafeas.noteid: #value
  storage.grafeas.notehint: #value
  builder.id: #value
  signers.x509.fulcio.enabled: #value (boolean - true/false)
  signers.x509.fulcio.address: #value
  signers.x509.fulcio.issuer: #value
  signers.x509.fulcio.provider: #value
  signers.x509.identity.token.file: #value
  signers.x509.tuf.mirror.url: #value
  signers.kms.kmsref: #value
  signers.kms.auth.address: #value
  signers.kms.auth.token: #value
  signers.kms.auth.token-path: #value
  signers.kms.auth.oidc.path: #value
  signers.kms.auth.oidc.role: #value
  signers.kms.auth.oidc.token-path: #value (path to the file holding the JWT token used for OIDC authentication, default: /var/run/secrets/kubernetes.io/serviceaccount/token)
  signers.kms.auth.spire.sock: #value
  signers.kms.auth.spire.audience: #value
  transparency.enabled: #value (boolean - true/false)
  transparency.url: #value
```

### Manual Approval Gate

Manual Approval Gate section allows user to enable or disable the [ManualApprovalGate](./ManualApprovalGate.md) component through TektonConfig. When enabled, the operator installs and manages the ManualApprovalGate CR automatically.

Example:

```yaml
manualApproval:
  disabled: true # - `disabled` : if the value set as `true`, ManualApprovalGate will not be installed (default: `true`)
  options:
    disabled: false
    deployments: {}
```

- `disabled`: if set to `true`, the ManualApprovalGate component will not be installed. Default is `true` (disabled).
- `options`: allows customizing the ManualApprovalGate deployments and configmaps. See [Additional fields as options](#additional-fields-as-options) for details.

### Result

Result section allows user to customize the Tekton Result component, Refer to [Result Spec](https://github.com/tektoncd/operator/blob/main/docs/TektonResult.md#spec) section in TektonResult for available options.

On OpenShift, `route_tls_termination` controls TLS termination on the Results route. Only `reencrypt` is supported (and is the default). `edge` breaks the route outright (no client flag can fix it). `passthrough` also works, but the client connects to the backend's service-serving certificate, so it must trust the cluster's service CA (or pass `--insecure`). `reencrypt` instead presents the ingress router certificate; note that by default this is cluster-signed rather than publicly trusted, so clients may still need the cluster's ingress CA (or `--insecure`) unless the router uses a publicly trusted certificate. See [route_tls_termination](https://github.com/tektoncd/operator/blob/main/docs/TektonResult.md#property-route_tls_termination-openshift-only) for details.

Default Result configuration in TektonConfig looks like following if user doesn't specified any configuration options

Example:

```yaml
result:
  disabled: false
  is_external_db: false
  options: {}
```

User can customize Result configuration with following options

Example:

```yaml
result:
  disabled: false # - `disabled` : if the value set as `true`, result component will be disabled (default: `false`)
  targetNamespace: tekton-pipelines
  is_external_db: false # By default, this is set to false, TektonOperator will create Tekton Results database. If set to true, an external database will be used, and Tekton Results will retrieve its database credentials from the Kubernetes secret named tekton-results-postgres
  db_host: localhost
  db_port: 5342
  db_sslmode: verify-full
  db_sslrootcert: /etc/tls/db/ca.crt
  db_enable_auto_migration: true
  log_level: debug
  logs_api: true
  logs_type: File
  logs_buffer_size: 90kb
  logs_path: /logs
  auth_disable: true
  logging_pvc_name: tekton-logs
  secret_name: # optional
  gcs_creds_secret_name: <value>
  gcc_creds_secret_key: <value>
  gcs_bucket_name: <value>
  loki_stack_name: #optional
  loki_stack_namespace: #optional
  prometheus_port: 9090
  prometheus_histogram: false
  route_tls_termination: reencrypt # OpenShift only; only reencrypt is supported (default: reencrypt)
  watcher:
    completed_run_grace_period: 24h
    check_owner: true
    store_deadline: 10m
    disable_storing_incomplete_runs: true
    logs_api: true # leave unset when another forwarder stores logs; see the logs_api note in TektonResult.md
```

#### Tekton Results Watcher configuration

Watcher-specific settings are configured under `result.watcher`. These map to command-line flags on the `tekton-results-watcher` deployment. See [Results Watcher documentation](https://tekton.dev/docs/results/watcher/) for behavior details.

Not every watcher flag is exposed under `result.watcher`:
- Performance flags (`threadiness`, `qps`, `burst`, `disable-ha`) are configured under `result.performance`.
- Operator-managed flags (`api_addr`, `auth_mode`, `namespace`) are set by the operator and must not be overridden.
- Secrets (`token`) must not be stored in the CR; use Secrets / `auth_mode` instead.

For optional string fields (`summary_labels`, `summary_annotations`, `label_selector`):
- omit the field to keep the watcher binary default
- set a non-empty value to override
- set `""` to clear the default (operator passes an empty flag value)

Example:

```yaml
result:
  disabled: false
  watcher:
    completed_run_grace_period: 24h
    check_owner: true
    store_deadline: 10m
    disable_storing_incomplete_runs: true
    logs_api: true
    logs_timestamps: false
    store_event: false
    summary_labels: tekton.dev/pipeline
    label_selector: ""
```

| Field | Watcher flag | Default | Description |
|---|---|---|---|
| `completed_run_grace_period` | `-completed_run_grace_period` | `0` | Time after completion before deleting Runs from the cluster. `0` disables deletion. |
| `check_owner` | `-check_owner` | `true` | Skip deletion when the Run has owner references. |
| `store_deadline` | `-store_deadline` | `10m` | Max wait to store a Run before clearing its finalizer on delete. |
| `disable_storing_incomplete_runs` | `-disable_storing_incomplete_runs` | `false` | Only store Runs after they complete. |
| `logs_api` | `-logs_api` | `false` | Send logs to the Results API (separate from API server `logs_api`). Without it, the top-level `logs_api` stores no logs unless another forwarder sends them. Expected to be removed in a future release. |
| `logs_timestamps` | `-logs_timestamps` | `false` | Include timestamps in stored logs. |
| `store_event` | `-store_event` | `false` | Store Kubernetes events related to Runs. |
| `summary_labels` | `-summary_labels` | `tekton.dev/pipeline` | Comma-separated labels copied into Result summary. Omit to keep default; `""` clears it. |
| `summary_annotations` | `-summary_annotations` | `""` | Comma-separated annotations copied into Result summary. Omit to keep default; `""` clears it. |
| `label_selector` | `-label_selector` | `""` | Label selector for Runs eligible for post-grace deletion. Omit to keep default; `""` clears it. |
| `requeue_interval` | `-requeue_interval` | `10m` | Requeue delay for certain watcher events. |
| `forward_buffer` | `-forward_buffer` | `150s` | Wait time for log forwarder after TaskRun completion. |
| `update_log_timeout` | `-update_log_timeout` | `300s` | Timeout for log storage operations. |
| `dynamic_reconcile_timeout` | `-dynamic_reconcile_timeout` | `30s` | Timeout for dynamic reconciler processing. |
| `disable_crd_update` | `-disable_crd_update` | `false` | Disable Tekton CRD annotation updates during reconcile. |

User can configure custom database secret name for internal/external database via Tekton Config CR.

Example:

```yaml
result:
  db_secret_name: # custom database secret name
  db_secret_user_key: # optional: required if custom database secret user key is not "POSTGRES_USER"
  db_secret_password_key: # optional: required if custom database secret password key is not "POSTGRES_PASSWORD"
```

### Pruner

Pruner provides auto clean up feature for the Tekton `pipelinerun` and `taskrun` resources. In the background pruner container runs `tkn` command.

Example:

```yaml
pruner:
  disabled: false
  schedule: "0 8 * * *"
  startingDeadlineSeconds: 100 # optional
  resources:
    - taskrun
    - pipelinerun
  keep: 3
  # keep-since: 1440
  # NOTE: you can use either "keep" or "keep-since", not both
  prune-per-resource: true
```

- `disabled` : if the value set as `true`, pruner feature will be disabled (default: `false`)
- `schedule`: how often to run the pruner job. User can understand the schedule syntax [here][schedule].
- `startingDeadlineSeconds`: Optional deadline in seconds for starting the job if it misses scheduled time for any reason. Missed jobs executions will be counted as failed ones
- `resources`: supported resources for auto prune are `taskrun` and `pipelinerun`
- `keep`: maximum number of resources to keep while deleting or removing resources
- `keep-since`: retain the resources younger than the specified value in minutes
- `prune-per-resource`: if the value set as `true` (default value `false`), the `keep` applied to each resource. The resources(`pipeline` and/or `task`) taken dynamically from that namespace and applied. <br> example: in a namespace `ns-1` I have two `pipeline`, named `pipeline-1` and `pipeline-2`, the out come would be: `tkn pipelinerun delete --pipeline=my-pipeline-1 --keep=3 --namespace=ns-1`, `tkn pipelinerun delete --pipeline=my-pipeline-2 --keep=3 --namespace=ns-1`. the same way works for `task` too.<br> **We do not see any benefit by enabling `prune-per-resource=true`, when you use `keep-since`. As `keep-since` is limiting the resources by time(irrespective of resource count), there is no change on the outcome.**

> ### Note:
>
> if `disabled: false` and `schedule: ` with empty value, global pruner job will be disabled.
> however, if there is a prune schedule (`operator.tekton.dev/prune.schedule`) annotation present with a value in a namespace. a namespace wide pruner jobs will be created.

#### Pruner Namespace annotations

By default pruner job will be created from the global pruner config (`spec.pruner`), though user can customize a pruner config to a specific namespace with the following annotations. If some of the annotations are not present or has invalid value, for that value, falls back to global value or skipped the namespace.

- `operator.tekton.dev/prune.skip` - pruner job will be skipped to a namespace, if the value set as `true`
- `operator.tekton.dev/prune.schedule` - pruner job will be created on a specific schedule
- `operator.tekton.dev/prune.keep` - maximum number of resources will be kept
- `operator.tekton.dev/prune.keep-since` - retain the resources younger than the specified value in minutes
- `operator.tekton.dev/prune.prune-per-resource` - the `keep` or `keep-since` applied to each resource
- `operator.tekton.dev/prune.resources` - can be `taskrun` and/or `pipelinerun`, both value can be specified with comma separated. example: `taskrun,pipelinerun`
- `operator.tekton.dev/prune.strategy` - allowed values: either `keep` or `keep-since`

> ### Note:
>
> if a global value is not present the following values will be consider as default value <br> > `resources: pipelinerun` <br> > `keep: 100` <br>

### Tekton Kueue

The `spec.kueue` section allows you to install and manage the [Tekton Kueue](./TektonKueue.md) through TektonConfig. The Tekton Kueue component uses [Kueue](https://kueue.sigs.k8s.io) and [cert-manager](https://github.com/cert-manager/cert-manager); you must install Kueue and cert-manager CRDs before enabling Tekton Kueue, except on an OpenShift hub with `fleet-manager: acm`, where the plugin installs them. For full pre-requisites and multi-cluster configuration details, see [Tekton Kueue](./TektonKueue.md).

The deprecated `spec.scheduler` field is migrated automatically to `spec.kueue` during pre-upgrade reconciliation. If both fields are configured, `spec.kueue` takes precedence.

Tekton Kueue can be enabled by setting `disabled` to `false` in the kueue section. If you are working with multi-cluster pipelines, you can enable multi-cluster from the kueue config. In a multi-cluster environment a cluster can play the role of **Hub** or **Spoke**. The TektonConfig settings for Tekton Kueue for Hub and Spoke are defined below.

#### Hub cluster

```yaml
kueue:
  disabled: false
  multi-cluster-disabled: false
  multi-cluster-role: Hub
  config.yaml:
    queueName: pipelines-queue
  options: {}
```

#### Spoke cluster

```yaml
kueue:
  disabled: false
  multi-cluster-disabled: false
  multi-cluster-role: Spoke
  config.yaml:
    queueName: pipelines-queue
  options: {}
```

- `disabled`: set to `false` to enable the Tekton Kueue component (default is `true`).
- `multi-cluster-disabled`: when `false`, multi-cluster features are enabled (default is `true`).
- `fleet-manager`: `manual` (default when omitted) or `acm`. On an enabled
  OpenShift Hub, `acm` installs the Pipelines MultiKueue Plugin as a TektonKueue-owned
  subcomponent. See [Fleet manager](./TektonKueue.md#fleet-manager)
  for prerequisites, existing deployment options and removal behavior.
- `multi-cluster-role`: `Hub` or `Spoke`. When set to **Hub**, TektonConfig also creates and manages the [TektonMulticlusterProxyAAE](./TektonMulticlusterProxyAAE.md) component automatically (the proxy is used to communicate with spoke clusters, e.g. for [Kueue MultiKueue](https://kueue.sigs.k8s.io/docs/concepts/multikueue/)). On spoke clusters use `Spoke`; the proxy is not installed there.

See [TektonMulticlusterProxyAAE](./TektonMulticlusterProxyAAE.md) for details on the proxy component and its requirements.

#### OpenShift: proxy-aae Kueue namespace

The proxy-aae deployment reads `WORKERS_SECRET_NAMESPACE` to locate the Kueue operator namespace. The Kubernetes default is `kueue-system`; on OpenShift the operator automatically sets this to `openshift-kueue-operator`. If Kueue is installed in a non-default namespace, override `WORKERS_SECRET_NAMESPACE` via `spec.multiclusterProxyAAE.options` in TektonConfig:

```yaml
spec:
  multiclusterProxyAAE:
    options:
      deployments:
        proxy-aae:
          spec:
            template:
              spec:
                containers:
                - name: proxy-aae
                  env:
                  - name: WORKERS_SECRET_NAMESPACE
                    value: my-kueue-namespace
```

### Addon

TektonAddon install some resources along with Tekton Pipelines on the cluster. This provides few PipelineTemplates, ResolverTasks, ResolverStepActions and CommunityResolverTasks.

This section allows to customize installation of those resources through params. You can read more about the supported params [here](./TektonAddon.md).

Example:

```yaml
addon:
  params:
    - name: "pipelineTemplates"
      value: "true"
    - name: "resolverTasks"
      value: "true"
    - name: "resolverStepActions"
      value: "true"
    - name: "communityResolverTasks"
      value: "true"
```

**NOTE**: TektonAddon is currently available for OpenShift Platform only. Enabling this for Kubernetes platform is in roadmap
of Operator.

### Dashboard

Dashboard provides configuration options for the Tekton Dashboard if the specified profile value includes the Dashboard component. (E.g. `all` on Kubernetes)

Example:

```yaml
dashboard:
  readonly: true
```

- `readonly`: If set to true, install the Dashboard in read-only mode

This is an `Optional` section.

### Resolvers

As part of TektonPipelines, resolvers are installed which are by default enabled. User can disable them through TektonConfig.

```yaml
apiVersion: operator.tekton.dev/v1alpha1
kind: TektonConfig
metadata:
  name: config
spec:
  pipeline:
    enable-bundles-resolver: true
    enable-cluster-resolver: true
    enable-git-resolver: true
    enable-hub-resolver: true
```

User can also provide resolver specific configurations through TektonConfig. The Default configurations are **not** added by default in TektonConfig.
To override default configurations, user can provide the configurations as below. You can find the default configurations [here](https://github.com/tektoncd/pipeline/tree/main/config)

```yaml
apiVersion: operator.tekton.dev/v1alpha1
kind: TektonConfig
metadata:
  name: config
spec:
  pipeline:
    bundles-resolver-config:
      default-service-account: pipelines
    cluster-resolver-config:
      default-namespace: cluster-resolver-test
    enable-bundles-resolver: true
    enable-cluster-resolver: true
    enable-git-resolver: true
    enable-hub-resolver: true
    git-resolver-config:
      server-url: localhost.com
    hub-resolver-config:
      default-tekton-hub-catalog: tekton
      tekton-hub-api: "https://my-custom-tekton-hub.example.com"
      artifact-hub-api: "https://my-custom-artifact-hub.example.com"
```

Under the `hub-resolver-config`, the `tekton-hub-api` and `artifact-hub-api` will be passed as environment variable into `tekton-pipelines-remote-resolvers` controller.<br>
In the deployment the environment name will be converted as follows,

- `tekton-hub-api` => `TEKTON_HUB_API`
- `artifact-hub-api` => `ARTIFACT_HUB_API`

### NamespaceSync (OpenShift only)

The `namespaceSync` block under `spec.platforms.openshift` controls the **NamespaceSyncController**, which watches every user namespace and ensures Tekton-required resources are present and up to date. It replaces the legacy per-namespace batch loop that was part of the RBAC reconciler.

#### Resources managed per namespace

| Resource | Kind | Purpose |
|---|---|---|
| `pipeline` | `ServiceAccount` | Identity for PipelineRun pods |
| `pipelines-scc-rolebinding` | `RoleBinding` → `pipelines-scc-clusterrole` | Grants the pipeline SA permission to use the default SCC |
| `openshift-pipelines-edit` | `RoleBinding` → `ClusterRole/edit` | Gives the pipeline SA edit access within its namespace |
| `config-trusted-cabundle` | `ConfigMap` | CA bundle for custom/internal PKI trust |
| `config-service-cabundle` | `ConfigMap` | OpenShift service CA bundle |
| `openshift-pipelines-clusterinterceptors` | `ClusterRoleBinding` subject | Lets the pipeline SA call ClusterInterceptors |

#### Configuration fields

```yaml
spec:
  platforms:
    openshift:
      namespaceSync:
        createPipelineSA: true          # create/maintain the pipeline SA
        createSCCRoleBinding: true      # create/maintain pipelines-scc-rolebinding
        createEditRoleBinding: true     # create/maintain openshift-pipelines-edit
        createCABundles: true           # inject CA bundle ConfigMaps

        # Optional: restrict which namespaces are synced.
        # Omit entirely (or set to {}) to sync all non-system namespaces (default).
        # Use matchLabels/matchExpressions to restrict to a subset.
        namespaceSelector:
          matchLabels:
            pipelines.openshift.io/sync: "true"

        # Optional: automatically bind secrets to the pipeline SA.
        # Use secretName for an exact name, or labelSelector to match by label.
        secretBindings:
          - secretName: pipeline-quay-openshift     # Quay Bridge robot account secret
          - labelSelector:
              matchLabels:
                quay-integration: my-quay            # all secrets with this label
```

All boolean fields default to `true` when the `namespaceSync` block is present.

#### Disabling individual features

Set the flag to `false` to stop managing that resource class. Existing resources
are **not deleted** — the controller simply stops reconciling them:

```yaml
spec:
  platforms:
    openshift:
      namespaceSync:
        createEditRoleBinding: false   # do not create openshift-pipelines-edit
```

#### Restricting sync to specific namespaces

Use `namespaceSelector` to limit which namespaces the controller acts on.
Label namespaces you want synced, then configure the selector to match:

```bash
# Label a namespace to opt in
oc label namespace my-project pipelines.openshift.io/sync=true
```

```yaml
spec:
  platforms:
    openshift:
      namespaceSync:
        namespaceSelector:
          matchLabels:
            pipelines.openshift.io/sync: "true"
```

To disable sync for **all** namespaces while keeping the feature flags intact,
set all individual flags to `false`:

```yaml
namespaceSync:
  createPipelineSA: false
  createCABundles: false
  createEditRoleBinding: false
  createSCCRoleBinding: false
```

Or remove the `namespaceSync` field entirely to fall back to operator defaults.

#### Quay Bridge secret auto-binding

When the [Quay Bridge Operator](https://github.com/quay/quay-bridge-operator) is
installed, it creates a robot-account secret named `pipeline-quay-openshift` in
each namespace. Declare a `secretBinding` to have the NamespaceSyncController
automatically bind that secret to the `pipeline` SA as an image pull secret:

```yaml
spec:
  platforms:
    openshift:
      namespaceSync:
        secretBindings:
          - secretName: pipeline-quay-openshift
```

Once configured:
- When the secret appears in a namespace it is added to both `imagePullSecrets`
  and `secrets` on the `pipeline` SA within seconds.
- When the secret is deleted the reference is removed automatically.

#### Migration from legacy `spec.params`

Older releases controlled this behaviour through `spec.params` entries. These
are deprecated: the operator continues to honor them for backward
compatibility, but they should be migrated to the typed fields below. The
operator automatically migrates and persists them during the first
reconcile after an upgrade:

| Legacy `spec.params` | Typed field |
|---|---|
| `createRbacResource: "false"` | `createPipelineSA`, `createSCCRoleBinding`, `createEditRoleBinding` all set to `false` |
| `createCABundleConfigMaps: "false"` | `createCABundles: false` |
| `legacyPipelineRbac: "false"` | `createEditRoleBinding: false` |

After migration the legacy params are removed from `spec.params` and the typed
fields take effect. There is no need to manually update the TektonConfig CR.

---

### OpenShiftPipelinesAsCode

The PipelinesAsCode section allows you to customize the Pipelines as Code features on both Kubernetes and OpenShift. When you change the TektonConfig CR, the Operator automatically applies the settings to custom resources and configmaps in your installation. On Kubernetes, configure `spec.platforms.kubernetes.pipelinesAsCode` (the managed CR remains `OpenShiftPipelinesAsCode` for API compatibility).

Some of the fields have default values, so operator will add them if the user hasn't passed in CR. Other fields which
don't have default values unless the user specifies them. User can find those [here](https://pipelinesascode.com/docs/install/settings/#pipelines-as-code-configuration-settings).

Example:

```yaml
platforms:
  openshift:   # or `kubernetes:`
    pipelinesAsCode:
      additionalPACControllers:
        controllername:
          enable: true
          configMapName:
          secretName:
          settings:
      enable: true
      settings:
        application-name: Pipelines as Code CI
        auto-configure-new-github-repo: "false"
        bitbucket-cloud-check-source-ip: "true"
        custom-console-name: ""
        custom-console-url: ""
        custom-console-url-pr-details: ""
        custom-console-url-pr-tasklog: ""
        error-detection-from-container-logs: "false"
        error-detection-max-number-of-lines: "50"
        error-detection-simple-regexp:
          ^(?P<filename>[^:]*):(?P<line>[0-9]+):(?P<column>[0-9]+):([
          ]*)?(?P<error>.*)
        error-log-snippet: "true"
        enable-cancel-in-progress-on-pull-requests: "false"
        enable-cancel-in-progress-on-push: "false"
        hub-catalog-name: tekton
        hub-url: https://api.hub.tekton.dev/v1
        require-ok-to-test-sha: "false"
        remote-tasks: "true"
        secret-auto-create: "true"
        secret-github-app-token-scoped: "true"
```

#### Remote Hub Catalogs

Pipelines as Code supports configuring remote hub catalogs to fetch tasks and pipelines. You can configure custom catalogs using the `catalog-{INDEX}-*` settings pattern.

Each custom catalog requires the following three fields:

| Field | Description | Required |
|-------|-------------|----------|
| `catalog-{INDEX}-id` | Unique identifier for the catalog. Users reference tasks from this catalog using this ID as prefix (e.g., `custom://task-name`) | Yes |
| `catalog-{INDEX}-name` | Name of the catalog within the hub | Yes |
| `catalog-{INDEX}-url` | URL endpoint of the hub API | Yes |

`catalog-{INDEX}-type` and `hub-catalog-type` were removed in Pipelines as Code 0.51.0. On upgrade, the operator deletes `hub-catalog-type` from TektonConfig, the OpenShiftPipelinesAsCode CR, and the `pipelines-as-code` ConfigMap.

Where `{INDEX}` is a number that can be incremented to add multiple catalogs (e.g., `1`, `2`, `3`).

##### Example: Configuring a Custom Hub Catalog

```yaml
platforms:
  openshift:
    pipelinesAsCode:
      enable: true
      settings:
        catalog-1-id: "custom"
        catalog-1-name: "tekton"
        catalog-1-url: "https://api.custom.hub/v1"
```

##### Example: Configuring Multiple Hub Catalogs

You can configure multiple hub catalogs by incrementing the `catalog-{INDEX}` number:

```yaml
platforms:
  openshift:
    pipelinesAsCode:
      enable: true
      settings:
        catalog-1-id: "custom"
        catalog-1-name: "tekton"
        catalog-1-url: "https://api.custom.hub/v1"
        catalog-2-id: "artifact"
        catalog-2-name: "tekton-catalog-tasks"
        catalog-2-url: "https://artifacthub.io"
```

##### Referencing Tasks from Custom Catalogs

Once configured, users can reference tasks from custom catalogs by adding a prefix matching the catalog ID:

```yaml
pipelinesascode.tekton.dev/task: "custom://git-clone"
pipelinesascode.tekton.dev/task: "artifact://buildah"
```

> **Note:** Pipelines-as-Code will not try to fallback to the default or another custom hub if the task referenced is not found (the Pull Request will be set as failed).

For more details, see the [Pipelines-as-Code Remote Hub Catalogs documentation](https://pipelinesascode.com/docs/install/settings/#remote-hub-catalogs).

**NOTE**: On Kubernetes clusters, use `spec.platforms.kubernetes.pipelinesAsCode`. The custom resource kind remains `OpenShiftPipelinesAsCode`.

### ShipwrightBuild

The `shipwrightBuild` section under `spec.platforms` installs and manages the
[ShipwrightBuild](./ShipwrightBuild.md) component, a framework for building
container images on Kubernetes. It is available on both Kubernetes and OpenShift;
configure it under the matching platform block (`spec.platforms.openshift.shipwrightBuild`
or `spec.platforms.kubernetes.shipwrightBuild`). When enabled, the operator creates
and manages the singleton `ShipwrightBuild` CR automatically.

> **NOTE:** ShipwrightBuild depends on [TektonPipeline](./TektonPipeline.md) being
> installed and ready, since Shipwright runs builds as Tekton `TaskRuns`.

Example (OpenShift):

```yaml
spec:
  platforms:
    openshift:
      shipwrightBuild:
        enabled: true
```

Example (Kubernetes):

```yaml
spec:
  platforms:
    kubernetes:
      shipwrightBuild:
        enabled: true
```

- `enabled`: set to `true` to install the ShipwrightBuild component. Default is `true` for OpenShift platform and `false` for Kubernetes platform.

The operator propagates the top-level `spec.targetNamespace`, `spec.config`, and
`spec.networkPolicy` onto the generated `ShipwrightBuild` CR. For the full list of
fields on the component CR, see [ShipwrightBuild](./ShipwrightBuild.md).

### SharedResource

The `sharedResource` section under `spec.platforms.openshift` installs and manages
the [SharedResource](./SharedResource.md) component, which lets Tekton workloads
mount cluster `Secret` and `ConfigMap` resources as CSI volumes. When enabled, the
operator creates and manages the singleton `SharedResource` CR automatically.

> **NOTE:** SharedResource is an OpenShift-only component; it is configured only
> under `spec.platforms.openshift.sharedResource`.

Example:

```yaml
spec:
  platforms:
    openshift:
      sharedResource:
        enabled: true
```

- `enabled`: set to `true` to install the SharedResource component. Default is `true` when the block is present.

The operator propagates the top-level `spec.targetNamespace`, `spec.config`, and
`spec.networkPolicy` onto the generated `SharedResource` CR. For the full list of
fields on the component CR, see [SharedResource](./SharedResource.md).

### Event based pruner 

The `tektonpruner` section in the TektonConfig spec allows you to manage the event-driven Tekton Pruner, which enables configuration-based cleanup of Tekton resources such as PipelineRuns and TaskRuns.

> Important: This component is **disabled by default**. To enable the event-based pruner, the existing job-based pruner `pruner` **MUST** be disabled.

#### Basic Configuration

```yaml
  pruner:
    disabled: true  # Must disable job-based pruner
  tektonpruner:
    disabled: false  # Enable event-based pruner
    global-config:
      enforcedConfigLevel: global  # Options: global, namespace
      ttlSecondsAfterFinished: 3600  # Delete runs older than 1 hour (optional)
      historyLimit: 100              # Keep only 100 runs total (optional)
      successfulHistoryLimit: 50     # Keep only 50 successful runs (optional)
      failedHistoryLimit: 20         # Keep only 20 failed runs (optional)
    options: {}
```

#### Configuration Levels

The `enforcedConfigLevel` determines the configuration hierarchy:

- **`global`**: Cluster-wide defaults apply to all namespaces (no namespace overrides allowed)
- **`namespace`**: Allows namespace-level overrides via ConfigMaps in individual namespaces

#### Pruning Fields

You can specify any combination of these fields. The pruner deletes runs when **any one** of the specified conditions is met:

- **`ttlSecondsAfterFinished`**: Time in seconds to retain completed runs before pruning
- **`historyLimit`**: Maximum number of runs to retain for each status (applies independently to both successful and failed runs)
- **`successfulHistoryLimit`**: Maximum number of successful runs to retain
- **`failedHistoryLimit`**: Maximum number of failed runs to retain

**Note:** If `successfulHistoryLimit` or `failedHistoryLimit` is not specified, `historyLimit` value is used as fallback for that status type.

#### Namespace-Level Configuration

Configure different default pruning policies for specific namespaces in the global config:

```yaml
  tektonpruner:
    disabled: false
    global-config:
      enforcedConfigLevel: namespace
      historyLimit: 100  # Global default
      namespaces:
        dev-namespace:
          historyLimit: 50
          ttlSecondsAfterFinished: 1800  # 30 minutes for dev
        prod-namespace:
          successfulHistoryLimit: 200
          failedHistoryLimit: 50
          ttlSecondsAfterFinished: 86400  # 24 hours for prod
```

> **Note:** For advanced configurations including resource-level selectors and per-namespace overrides via ConfigMaps, refer to the [TektonPruner documentation](./TektonPruner.md).

#### Complete Example

```yaml
apiVersion: operator.tekton.dev/v1alpha1
kind: TektonConfig
metadata:
  name: config
spec:
  targetNamespace: tekton-pipelines
  profile: all
  pruner:
    disabled: true  # Disable job-based pruner
  tektonpruner:
    disabled: false
    global-config:
      enforcedConfigLevel: namespace
      historyLimit: 100
      ttlSecondsAfterFinished: 7200  # 2 hours
      namespaces:
        tekton-pipelines:
          historyLimit: 200
          successfulHistoryLimit: 150
          failedHistoryLimit: 50
        dev:
          ttlSecondsAfterFinished: 3600  # 1 hour
          historyLimit: 50
    options:
      disabled: false
      deployments:
        tekton-pruner-controller:
          spec:
            replicas: 1
```

**Configuration Notes:**
- Both pruners (job-based and event-based) cannot be enabled simultaneously
- The event-based pruner responds to resource events in real-time, providing more efficient cleanup
- When `enforcedConfigLevel` is set to `namespace`, individual namespaces can override these settings using ConfigMaps

#### Resource Limits

The operator applies default resource limits to pruner deployments based on benchmark data:

**Controller:** `requests: 100m CPU, 256Mi memory` | `limits: 2Gi memory`  
**Webhook:** `requests: 50m CPU, 64Mi memory` | `limits: 512Mi memory`

CPU limits are omitted to avoid CFS throttling during reconciliation bursts. Memory limits are based on linear growth (~13.6 MB per 1k resident PipelineRuns). The 2Gi controller limit supports up to ~50k runs with some safety margin.

**Benchmark data:**

| Scale | Resident PRs | Heap (MB) | Container (MB) |
|-------|--------------|-----------|----------------|
| Baseline | 0 | 23 | - |
| Low | 1,000 | 65 | 58 |
| Medium | 6,000 | 148 | 69 |
| High | 16,000 | 301 | 104 |
| Production | 41,000 | 579 | 170 |


**Override via options:**
```yaml
  tektonpruner:
    options:
      deployments:
        tekton-pruner-controller:
          spec:
            template:
              spec:
                containers:
                - name: controller
                  resources:
                    limits:
                      memory: 4Gi
                      cpu: 1000m
```

For >50k resident runs, calculate required memory: `memory_mb = 23 + (13.6 × runs_in_thousands)` and apply 1.5x safety factor.

### Additional fields as `options`

There is a field called `options` available in all the components.<br>

> **NOTE:** There is a possibility to have two different values for a field.<br>
> An example: with a pre-defined field you can set value and the same field may be defined under `options` as well. In that case value from `options` will be final.

> **NOTE:** The embedded objects are not merged as a whole. The operator copies a
> known set of fields onto the manifest, and the per-kind lists below are
> exhaustive - a field outside them is ignored silently, with no error or warning.
> If a field you set under `options` has no effect, it is most likely not
> supported yet - please open an issue.

A sample `options` field,

```yaml
options:
  disabled: false
  configMaps:
    config-leader-election: # name of the configMap
      data:
        lease-duration: "90s"
    pipeline-config-logging: # creates new configMap under targetNamespace
      metadata:
        labels:
          my-custom-logger: "true"
        annotations:
          logger-type: "uber-zap"
      data:
        loglevel.controller: "info"
        loglevel.webhook: "info"
        zap-logger-config: |
          {
            "level": "debug",
            "development": false,
            "sampling": {
              "initial": 100,
              "thereafter": 50
            },
            "outputPaths": ["stdout"],
            "errorOutputPaths": ["stderr"],
            "encoding": "json",
            "encoderConfig": {
              "timeKey": "ts",
              "levelKey": "severity",
              "nameKey": "logger",
              "callerKey": "caller",
              "messageKey": "message",
              "stacktraceKey": "stacktrace",
              "lineEnding": "",
              "levelEncoder": "",
              "timeEncoder": "iso8601",
              "durationEncoder": "",
              "callerEncoder": ""
            }
          }

  deployments:
    tekton-pipelines-controller: # name of the deployment
      metadata:
        labels:
          custom-label: "foo"
        annotations:
          custom-annotation: "foo"
      spec:
        replicas: 2
        strategy:
          type: RollingUpdate
          rollingUpdate:
            maxSurge: 0
            maxUnavailable: 1
        template:
          spec:
            containers:
              - name: tekton-pipelines-controller
                env:
                  - name: CONFIG_LOGGING_NAME
                    value: pipeline-config-logging
  statefulSets:
    web: # name of the statefulSets
      metadata:
        labels:
          custom-label: foo
        annotations:
          custom-annotation: foo
      spec:
        replicas: 3
        updateStrategy:
          type: RollingUpdate
          rollingUpdate:
            partition: 1
        template:
          spec:
            containers:
              - name: nginx
                env:
                  - name: NGINX_MODE
                    value: production
  horizontalPodAutoscalers:
    tekton-pipelines-webhook: # name of the hpa
      metadata:
        annotations:
        labels:
      spec:
        minReplicas: 2
        maxReplicas: 7
        metrics:
          - resource:
              name: cpu
              target:
                averageUtilization: 85
                type: Utilization
            type: Resource
  webhookConfigurationOptions:
    validation.webhook.pipeline.tekton.dev:
      failurePolicy: Fail
      timeoutSeconds: 20
      sideEffects: None
    webhook.pipeline.tekton.dev:
      failurePolicy: Fail
      timeoutSeconds: 20
      sideEffects: None
```

- `disabled` - disables the additional `options` support, if `disabled` set to `true`. default: `false`

#### ConfigMaps

Supports to update existing configMap also supports to create new configMap.

The following fields are supported in `configMap`

- `metadata`
  - `labels` - supports add and update
  - `annotations` - supports add and update
- `data` - supports add and update

#### Deployments

Supports to update the existing deployments. But not supported to create new deployment.

The following fields are supported in `deployment`

- `metadata`
  - `labels` - supports add and update
  - `annotations` - supports add and update
- `spec`
  - `replicas` - updates deployment replicas count
  - `strategy` - replaces the existing deployment strategy with this, if `type` is not empty
  - `template`
    - `metadata`
      - `labels` - supports add and update
      - `annotations` - supports add and update
    - `spec`
      - `affinity` - replaces the existing Affinity with this, if not empty
      - `priorityClassName` - replaces the existing PriorityClassName with this, if not empty
      - `nodeSelector` - replaces the existing NodeSelector with this, if not empty
      - `tolerations` - replaces the existing tolerations with this, if not empty
      - `topologySpreadConstraints` - replaces the existing TopologySpreadConstraints with this, if not empty
      - `runtimeClassName` - adds and updates runtimeClassName
      - `volumes` - adds and updates volumes
      - `initContainers` - adds and updates init-containers
        - `resources` - replaces the resources requirements with this, if not empty
        - `envs` - adds and updates environments
        - `volumeMounts` - adds and updates VolumeMounts
        - `args` - appends given args with existing arguments. **NOTE: THIS OPERATION DO NOT REPLACE EXISTING ARGS**
      - `containers` - adds and updates containers
        - `resources` - replaces the resources requirements with this, if not empty
        - `envs` - adds and updates environments
        - `volumeMounts` - adds and updates VolumeMounts
        - `args` - appends given args with existing arguments. **NOTE: THIS OPERATION DO NOT REPLACE EXISTING ARGS**

#### StatefulSets

Supports to update the existing StatefulSet. But not supported to create new StatefulSet.

The following fields are supported in `StatefulSet`

- `metadata`
  - `labels` - supports add and update
  - `annotations` - supports add and update
- `spec`
  - `replicas` - updates statefulSets replicas count
  - `updateStrategy` - replaces the existing statefulSet update strategy with this, if `type` is not empty
  - `serviceName` - updates service name
  - `podManagementPolicy` - updates pod management policy
  - `volumeClaimTemplates` - updates volume claim templates
  - `template`
    - `metadata`
      - `labels` - supports add and update
      - `annotations` - supports add and update
    - `spec`
      - `affinity` - replaces the existing Affinity with this, if not empty
      - `priorityClassName` - replaces the existing PriorityClassName with this, if not empty
      - `nodeSelector` - replaces the existing NodeSelector with this, if not empty
      - `tolerations` - replaces the existing tolerations with this, if not empty
      - `topologySpreadConstraints` - replaces the existing TopologySpreadConstraints with this, if not empty
      - `runtimeClassName` - adds and updates runtimeClassName
      - `volumes` - adds and updates volumes
      - `initContainers` - adds and updates init-containers
        - `resources` - replaces the resources requirements with this, if not empty
        - `envs` - adds and updates environments
        - `volumeMounts` - adds and updates VolumeMounts
        - `args` - appends given args with existing arguments. **NOTE: THIS OPERATION DO NOT REPLACE EXISTING ARGS**
      - `containers` - adds and updates containers
        - `resources` - replaces the resources requirements with this, if not empty
        - `envs` - adds and updates environments
        - `volumeMounts` - adds and updates VolumeMounts
        - `args` - appends given args with existing arguments. **NOTE: THIS OPERATION DO NOT REPLACE EXISTING ARGS**

#### HorizontalPodAutoscalers

Supports to update the existing HorizontalPodAutoscaler(HPA) also supports to create new HPA.

The following fields are supported in `HorizontalPodAutoscaler` (aka HPA)

- `metadata`
  - `labels` - supports add and update
  - `annotations` - supports add and update
- `spec`
  - `scaleTargetRef` - replaces scaleTargetRef with this, if `kind` and `name` are not empty
  - `minReplicas` - updates minimum replicas count
  - `maxReplicas` - updates maximum replicas count
  - `metrics` - replaces the metrics details with this array, if not empty
  - `behavior` - updates behavior data with this, if not empty
    - `scaleUp` - replaces scaleUp with this, if not empty
    - `scaleDown` - replaces scaleDown with this, if not empty

**NOTE**: If a Deployment or StatefulSet has a Horizontal Pod Autoscaling (HPA) and is in active state, Operator will not control the replicas to that resource. However if `status.desiredReplicas` and `spec.minReplicas` not present in HPA, operator takes the control. Also if HPA disabled, operator takes control. Even though the operator takes the control, the replicas value will be adjusted to the hpa's scaling range.

#### webhookConfigurationOptions

Defines additional options for each webhooks. Use webhook name as a key to define options for a webhook. Options are ignored if the webhook does not exist with the name key. To get detailed information about webhooks options visit https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/

the following options are supported for webhookConfigurationOptions

- `failurePolicy` - defines how unrecognized errors and timeout errors from the admission webhook are handled. Allowed values are `Ignore` or `Fail`
- `timeoutSeconds` - allows configuring how long the API server should wait for a webhook to respond before treating the call as a failure.
- `sideEffects` - indicates whether the webhook have a side effet. Allowed values are `None`, `NoneOnDryRun`, `Unknown`, or `Some`

[node-selector]: https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#nodeselector
[tolerations]: https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/
[schedule]: https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#cron-schedule-syntax
[priorityClassName]: https://kubernetes.io/docs/concepts/scheduling-eviction/pod-priority-preemption/#pod-priority
[priorityClass]: https://kubernetes.io/docs/concepts/scheduling-eviction/pod-priority-preemption/#priorityclass
