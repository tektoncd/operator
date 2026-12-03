<!--
---
linkTitle: "Measuring and Estimating etcd Usage"
weight: 1000
---
-->
# Measuring and estimating etcd usage

Use this guide to compare the storage footprint and write activity of Tekton
workloads managed by Operator. It is intended for platform operators planning
capacity or investigating etcd pressure. Measure before and after a change to
[TektonPipeline performance settings](./TektonPipeline.md#performance-properties)
using comparable workloads and the same observation scope.

Adapted from the original guide by [@thc1006](https://github.com/thc1006)
in [tektoncd/pipeline#10329](https://github.com/tektoncd/pipeline/pull/10329).

## What the measurements mean

etcd uses [multi-version concurrency control (MVCC)](https://etcd.io/docs/v3.6/learning/api/#revisions).
A successful put advances a key's `version`. The first put counts as version 1;
version 10 means ten puts in the **current key lifetime**, including the first
one. Deleting and recreating a key starts a new lifetime at version 1.
`create_revision` and `mod_revision` are positions in the store-wide revision
sequence, not per-key counts. The response header revision is a snapshot
coordinate for that store.

| Measure | What it tells you |
| --- | --- |
| Write count | The key's `version`, not the number of API requests or the number of retained revisions. |
| Current serialized size | The byte length of the current stored value, not the size of `kubectl` output. |
| Estimated cumulative payload bytes | `version × current serialized size` per key. This estimates the bytes written as values, not the backend space they occupy. |

Compaction removes access to old revisions without resetting a live key's
version. The estimate overstates historical payload for values that grew and
understates it for values that shrank. Measuring historical payload exactly
requires observing each put's value size while that revision is available.
Neither method measures bytes used by keys, indexes, MVCC metadata, or database
pages, and neither measures disk I/O.

## Prerequisites and scope

- Use `kubectl` with existing read authorization for the named PipelineRun and
  relevant TaskRuns, Pods, and Events in the **workload namespace**. This is not
  necessarily the namespace where Operator installs the Pipelines controller.
- Use `jq` for the examples and Bash for the shell snippets.
- The etcd examples require a compatible [etcdctl v3 client](https://etcd.io/docs/v3.6/install/)
  in an already authorized environment with its connection to the correct
  backend configured. Direct etcd access is highly privileged; Kubernetes
  RBAC authorization does not grant it. If your platform does not provide
  approved access, use the Kubernetes observations below and any backend
  metrics your platform exposes. Do not infer etcd versions or stored-value
  sizes from Kubernetes API output.

Use only exact keys for the objects selected below. Start with keys-only
reads. Read stored values only if necessary and explicitly authorized; they
can contain sensitive data. Do not print or retain raw result bodies.
See [Interacting with etcd](https://etcd.io/docs/v3.6/dev-guide/interacting_v3/)
for the behavior of range reads.

## Find objects for one PipelineRun

Choose a run and record its UID. Names and labels alone are insufficient:
a name can be reused, and labels can change.

```bash
set -o pipefail
NAMESPACE='builds'
PIPELINERUN='example-run'
PIPELINERUN_UID="$(kubectl get pipelinerun "$PIPELINERUN" -n "$NAMESPACE" \
  -o jsonpath='{.metadata.uid}')"
```

Proceed only if the lookup succeeded and returned a nonempty UID. List
TaskRuns whose controller owner reference matches that UID:

```bash
kubectl get taskruns -n "$NAMESPACE" -o json \
  | jq -r --arg uid "$PIPELINERUN_UID" '
      .items[]
      | select(any(.metadata.ownerReferences[]?;
          .controller == true and .uid == $uid))
      | [.metadata.name, .metadata.uid] | @tsv'
```

For each selected TaskRun, use its UID to find its Pods:

```bash
TASKRUN_UID='replace-with-the-selected-taskrun-uid'
kubectl get pods -n "$NAMESPACE" -o json \
  | jq -r --arg uid "$TASKRUN_UID" '
      .items[]
      | select(any(.metadata.ownerReferences[]?;
          .controller == true and .uid == $uid))
      | [.metadata.name, .metadata.uid] | @tsv'
```

If Events are in scope, query core Events for each selected PipelineRun,
TaskRun, and Pod UID and deduplicate Events by their own UID:

```bash
OBJECT_UID='replace-with-one-selected-object-uid'
kubectl get events -n "$NAMESPACE" \
  --field-selector "involvedObject.uid=$OBJECT_UID" \
  -o custom-columns='NAME:.metadata.name,UID:.metadata.uid'
```

Record each object's kind, namespace, name, and UID. Profile soon after the
run finishes: Events can expire, and pruning or garbage collection can remove
objects before discovery. Report missing objects and decide separately whether
CustomRuns, child PipelineRuns, PVCs, or Affinity Assistant resources belong
in your measurement; the example below does not include them.

## Measure selected keys at one revision

These are typical storage paths for this scope. Use the prefix and storage
layout confirmed for your platform, rather than guessing from API resource
names. Substitute the selected object's namespace and name.

| Object | Typical etcd key |
| --- | --- |
| PipelineRun | `/registry/tekton.dev/pipelineruns/<namespace>/<name>` |
| TaskRun | `/registry/tekton.dev/taskruns/<namespace>/<name>` |
| Pod | `/registry/pods/<namespace>/<name>` |
| Event (core API) | `/registry/events/<namespace>/<name>` |

Read the PipelineRun key first and record the response header revision. Then
use `--rev` for every key in this backend, including the PipelineRun itself.
The example uses the default `/registry` prefix and shows one TaskRun read.

```bash
set -o pipefail
PIPELINERUN_KEY="/registry/tekton.dev/pipelineruns/$NAMESPACE/$PIPELINERUN"
REVISION="$(etcdctl get "$PIPELINERUN_KEY" --keys-only -w json \
  | jq -er 'select((.kvs // []) | length == 1) | .header.revision')"
```

Stop if obtaining the revision fails. Never substitute an unpinned read.

```bash
TASKRUN='replace-with-the-selected-taskrun-name'
KEY="/registry/tekton.dev/taskruns/$NAMESPACE/$TASKRUN"
etcdctl get "$KEY" --keys-only --rev="$REVISION" -w json \
  | jq -e 'select((.kvs // []) | length == 1)
           | .kvs[0] | {version, create_revision, mod_revision}'
```

If stored-value sizing is authorized, repeat the same exact-key read at the
same revision without `--keys-only`. The JSON value is base64-encoded; the
filter computes its decoded byte length from the encoded length and padding
without printing or decoding the payload. This also works for binary or
encrypted values. An omitted `value` in a full-value response represents zero
bytes; do not use this filter on a keys-only response.

```bash
etcdctl get "$KEY" --rev="$REVISION" -w json \
  | jq -e 'select((.kvs // []) | length == 1) | .kvs[0]
           | (.value // "") as $v
           | {version, serialized_bytes: (
               (($v | length) / 4 * 3)
               - (if $v | endswith("==") then 2
                  elif $v | endswith("=") then 1 else 0 end))}'
```

If the lookup finds no key, record it as missing, not as zero writes. Treat
other read errors as failed observations. If compaction makes the pinned
revision unavailable, restart the snapshot rather than mixing revisions.
If resources are stored in separate etcd clusters, use a separate revision
per backend and report that the observations are not one atomic snapshot.

Pinning etcd reads does not pin Kubernetes API discovery. Recheck UIDs and
controller owner references afterward (for Events, recheck `involvedObject.uid`).
Exclude missing, replaced, or ambiguous objects from the totals and report
them separately. Keys-only output cannot verify a Kubernetes UID; even
matching API checks before and after are not a cross-API snapshot guarantee.
Encryption at rest changes the stored size and prevents checking identity from
the encrypted value alone.

## Summarize the workload and compare with backend usage

Keep one row per measured key. Sum write count, current bytes, and
`version × current serialized size` by kind and in total. Compute the product
per key **before** summing. If sizing is unavailable, report counts only.

The original guide reported this example for a completed three-task run:

| Kind | Keys | Writes | Current bytes | Estimated cumulative payload bytes |
| --- | ---: | ---: | ---: | ---: |
| Event | 65 | 70 | 41,081 | 44,031 |
| PipelineRun | 1 | 6 | 3,029 | 18,174 |
| Pod | 3 | 39 | 32,175 | 418,275 |
| TaskRun | 3 | 27 | 9,981 | 89,829 |
| **Total** | **72** | **142** | **86,266** | **570,309** |

The estimated payload was about 6.6 times the current value size. Pods
accounted for most of the estimated payload despite Events dominating key
count. These numbers illustrate the calculation, not a sizing baseline.

For actual backend space and quota pressure, use the platform's
[etcd maintenance metrics](https://etcd.io/docs/v3.6/op-guide/maintenance/#space-quota).
`etcd_mvcc_db_total_size_in_bytes` includes allocated free pages;
`etcd_mvcc_db_total_size_in_use_in_bytes` excludes them. Compare total size
with the backend quota. Compaction makes space reusable inside the backend;
defragmentation can return unused space to the filesystem. These are
backend-wide measurements, not per-workload or per-controller attribution.

## Attribute API activity to controllers

Use `managedFields` as a clue to which managers changed field ownership.
Project only the relevant metadata from a named object:

```bash
kubectl get taskrun "$TASKRUN" -n "$NAMESPACE" -o json --show-managed-fields \
  | jq '[.metadata.managedFields[]? | {manager, operation, subresource, time}]'
```

Manager names are not authenticated identities, and entries can change or
disappear as ownership moves. This is not a write history.

If you already have authorized access to
[Kubernetes audit records](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/),
use an existing `Metadata`-level observation for the selected resources.
Filter by namespace, resource, name, and the observation window; match UID
where present, and account for status subresources. Count successful `create`,
`update`, and `patch` requests at `ResponseComplete`, excluding dry runs
(`dryRun=All` in the request URI) and duplicates by audit ID, then group by
`user.username`. Use that identity as an actor
clue; it might be shared by multiple controllers. If UID or lifetime cannot
be determined, don't attribute same-name activity to a specific object.

Audit records count API requests, not etcd puts. Successful no-op requests may
not write a new version, and audit coverage may be incomplete. Do not force
audit counts to match etcd versions or use them to assign bytes to controllers.
