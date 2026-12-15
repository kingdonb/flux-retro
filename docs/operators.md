# Workloads that operators make

flux-retro reads Deployments, StatefulSets, DaemonSets and CronJobs (DSC-19).
On many clusters a large share of these are not in Git: an operator made them
from a custom resource that is. This page says, for each operator commonly run
beside Flux, what flux-retro does with the workloads it makes, what is wrong,
and what is planned.

**Today** means the code at the current `main`. **Planned** means a design
that has not been built or released. **Unverified** marks weak evidence.

## Why this page exists

An operator turns one object in Git into pods. Each of flux-retro's three
questions about a change can be answered by a different object:

- **Where is the image declared?** In the object in Git: a custom resource
  field, a chart value, or the operator's own version. Never the made
  workload.
- **May flux-retro write it?** Only where Git decides it. The operator puts
  its own version back on anything it made.
- **When is the change live?** When the pods that take traffic run it. The
  object Flux applied is often Ready long before.

Flux decides Ready with kstatus. For a custom resource, kstatus uses only
`observedGeneration`, `Reconciling`, `Stalled` and `Ready`. Many operators
publish none of these, or publish them out of step with a change. kstatus
then says Current, and helm-controller and kustomize-controller report Ready.
Ending a change at Flux's Ready says live too early.

## The rules

### Today

- **An owned workload is read-only** (DSC-20). A workload with a controller
  owner reference is Unmanaged, "made by *Kind name*, not declared in Git".
  flux-retro never writes it, never clones a repository for it, and does not
  group it under the release that made its owner.
- **It can still be tracked** by its own annotations (DSC-1). A tracked owned
  workload, or any workload under `--scan-mode=all`, gets an ImageRepository
  and an ImagePolicy; no write follows.
- **Copied labels leak release intent** [#50]. `flux.Intent`,
  `Workload.Release()` and `SharedLines` read the `helm.toolkit.fluxcd.io/name`
  and `/namespace` labels without checking for an owner, so an operator that
  copies them hands the HelmRelease's intent and values place to a workload
  the release never rendered. This is a bug against DSC-20.
- **A change is live** when its Kustomization or HelmRelease part has ended
  (a release has upgraded and is Ready) and `rolledOut` holds for the written
  workload. `rolledOut` compares replica counts with the live `spec.replicas`.
- **A trail ends `live` or `unseen`**, the latter ten minutes after the change
  started, a window that includes the push, the source interval and the
  apply. A failure is shown only for a failed release, chart or FluxInstance
  (UI-26).

### Planned

1. **Flux's Ready starts an operator's part**; it never ends the change.
2. **Live is decided on the workload that serves traffic**: the asked image is
   in its pod template and `rolledOut` holds. An operator's phase or condition
   explains a wait but does not end it, because it can lag or be left over
   from the previous change [#53].
3. **0 replicas proves nothing.** Every check passes at zero, so the part ends
   with a note that no pod runs the version, never a bare `live` [#55].
4. **Copied labels give no intent and no values place** [#50].
5. **A trail can end `failed`** with the operator's message, and does not time
   out while the operator still reports progress [#56].
6. **A made workload is shown under its object in Git**, by owner references
   [#49].
7. **Objects are linked only by explicit references** (`spec.targetRef`,
   `scaleTargetRef`, `workloadRef`, owner UIDs), never by labels or names.
8. **flux-retro does not act for an operator.** It does not write `replicas`
   or slow Flux's automation. Where Flux has a remedy, such as a narrower
   ImagePolicy or a slower ImageRepository interval, it names it.

## Flagger

### What Flagger makes

For a `Canary` whose `spec.targetRef` is Deployment `X`, Flagger creates
`X-primary` (one controller owner reference to the Canary; created once, not
recreated), the Services `X` and `X-primary` (selecting the primary) and
`X-canary` (selecting the target), a `-primary` HPA when `autoscalerRef` is
set, and `-primary` copies of the pods' ConfigMaps and Secrets.

After initialization Flagger scales `X` to 0 (a DaemonSet target gets a
nodeSelector that matches no node), and the primary takes production traffic.
Flagger sees a template change on its own per-Canary interval, scales the
target up and shifts traffic to it step by step during the analysis. On
success it copies the target's template to the primary (Promoting), waits for
the primary's rollout (Finalising), scales the target to 0 and sets
Succeeded. On failure it sends all traffic to the primary, scales the target
to 0, and sets Failed with `Promoted` False. Flagger never writes to Git, so
Git and the target keep the new version while the primary runs the old one. A
retry needs another template change.

Flagger copies no label whose key contains `toolkit.fluxcd.io`, and with the
default `--include-label-prefix=""` no object labels except its selector. At
creation it copies all annotations except `*toolkit.fluxcd.io*`; each
promotion replaces them with those the prefix allows, by default none.

Flagger targets a Deployment, a DaemonSet or a Service (Kubernetes or
Knative). flux-retro has rows for the first two; Service targets are out of
scope.

### Today

- **The target `X` is a normal row**, writable and grouped under its
  HelmRelease when a chart renders it. Writes go to the release's values or
  the manifest. That is the right line.
- **`X-primary` is a separate read-only row**, not grouped with the target
  [#49].
- **flux-retro does not read Canaries.** No code mentions Flagger.
- **The row's tag comes from the target's template.**

### A change reads as live before any pod serves it

This is the main problem [#28]:

1. flux-retro commits the tag; Flux applies it to the target.
2. The HelmRelease turns Ready almost at once. The target at 0 replicas is
   Current, and Helm 3's wait agrees. The Canary is Current in every phase,
   Failed included: it has no `observedGeneration`, `Ready`, `Reconciling` or
   `Stalled`.
3. `rolledOut` passes for the target at 0.
4. The trail ends `live` seconds after the upgrade.

Flagger may not have noticed the change. It promotes it after the analysis,
or never, and the primary still runs the old image. A DaemonSet target is the
same: its desired count is 0.

If the chart or manifest sets `replicas: N` on the target, the server-side
apply forces conflicts and takes `replicas` back from Flagger. The trail waits
for N new pods and says `live`, but they serve only `X-canary`.

Plain manifests are affected the same way as a chart.

### Why Flux cannot answer this

- kstatus, used by Kustomization health checks and helm-controller's default
  `poller` wait, reports a Canary Current in every phase.
- `healthCheckExprs` on `status.phase` or the `Promoted` condition read the
  previous success until Flagger's next tick. Flagger's documented
  `kubectl wait canary/X --for=condition=promoted` has the same race; its CI
  example polls for Progressing first.
- Flux's CEL cheatsheet has no Canary entry.
- `status.lastAppliedSpec` is an FNV-32a hash of Flagger's Go structs, which
  no outside client can reproduce reliably.

The robust check compares the primary's pod template images with the asked
image. Upstream, `observedGeneration` and the target's generation or image in
`Canary.status` would let a check tell which change a status belongs to.

### Planned: a Canary part

[#28] The trail finds the Canary by `spec.targetRef` (same namespace,
apiVersion, kind and name), with read-only list access to
`canaries.flagger.app`. A part after the target's part ends when every asked
container in `X-primary`'s template runs the asked image reference, and
`rolledOut(X-primary)` holds. The second check matters because with
`skipAnalysis` Flagger promotes, scales down and sets Succeeded in one tick,
before the primary rolls out.

The phase only explains the wait. The primary can run the asked image in
Succeeded; in Initialized, when the Canary came with this change; and in
Failed, when the asked tag is the last promoted one (Flagger treats that as a
manual rollback and does not analyse it). A target at 0 carries the note
"scaled to zero by Flagger" so it does not read as the running version.

### A failed analysis

**Today:** after a rollback the HelmRelease stays Ready, no failure path
fires, and the trail says `live`. The pending flag is dropped because the
target's tag matches.

**Planned:** the trail ends `failed` with Flagger's message. While Failed,
Flagger rewrites `status.lastTransitionTime` every tick, so a Canary left
Failed by an earlier change looks fresh. flux-retro declares a failure only
when the trail has seen the Canary leave its previous state for this change,
or when the `Promoted` condition's own `lastTransitionTime` (stable across
Failed ticks) is after the end of the target's part, with reason Failed.

Two failures look alike:

| | canaryWeight | Primary runs | Target runs | Serving |
| --- | --- | --- | --- | --- |
| Analysis failed, rolled back | 0 | old | new, at 0 replicas | old |
| Primary unhealthy while Promoting or Finalising (Flagger v1.44.0+) | total | new, unhealthy | new | new, from the target |

Before v1.44.0 Flagger behaved differently here; this page does not cover it.
A `failed` outcome counts in UI-26 and does not stop Flux's automation. A
retry needs a new change in Git.

### Which version serves

**Today** the row shows the target's tag. During an analysis and after a
rollback the serving version is on the `X-primary` row; after a v1.44+
promotion failure the target serves.

**Planned** [#49]: `X-primary` is shown under its target via owner Canary →
`spec.targetRef`, since Flagger drops the labels. Weight 0 shows the primary's
tag; total weight with Failed shows the target's, primary marked unhealthy;
anything between shows both and the weight. The primary stays read-only:
"promoted by Flagger from X; change X's release to change it".

### Long analyses, gates, and overlapping changes

**Today** many analyses outlast ten minutes: up to one interval before
detection, interval × maxWeight/stepWeight, then the primary's rollout. The
Waiting and WaitingPromotion gates and `spec.suspend` have no limit. A new
target revision during Progressing or WaitingPromotion restarts the analysis;
with fast tags and automation the primary may never be promoted, and every
change reads `live`.

**Planned** [#28]: while the part is open in Progressing, Waiting,
WaitingPromotion, Promoting or Finalising, the ten-minute limit does not
apply; the step shows phase, weight and iterations, "held by a Flagger gate"
or "Canary suspended". Before detection the wait is bounded by the analysis
interval plus a margin from the end of the target's part. A change overtaken
before promotion ends `superseded`, and an automated canary target shows how
long since the primary last changed. flux-retro throttles nothing; the README
will name Flux's remedies.

### Annotations copied onto the primary

flux-retro's annotations on a plain-manifest target
(`image-automation.fluxcd.io/*`, legacy `fluxcd.io/automated` and
`fluxcd.io/tag.*`) do not contain `toolkit.fluxcd.io`, so Flagger copies them
onto `X-primary` at creation. The primary then reads as tracked, maybe
automated, and gets its own ImagePolicy; when it is automated it is reported
Unmanaged on every reconcile. Nothing is written. The first promotion removes the copies; with
`--include-label-prefix=*` they stay. Read in both code bases, not run. A
chart-rendered target keeps intent on the HelmRelease. **Planned** [#50]: a
workload owned by a Canary whose target is a row takes no intent and shows the
target's policy result.

### Flagger with KEDA

With `autoscalerRef` on a KEDA ScaledObject, Flagger sets
`autoscaling.keda.sh/paused-replicas: 0` between analyses, so the target sits
at 0 for plain manifests too. The Canary check runs before the zero-replica
rule, so the note does not blame KEDA [#28].

### Tests the Canary part needs

Canary in the chart; in a separate Kustomization; plain-manifest target;
DaemonSet target; `skipAnalysis`; rollback; manual rollback to the promoted
tag; v1.44+ promotion failure; stale Failed then a new change; restart
mid-analysis. **Unverified:** with `autoscalerRef`, Promote does not copy
replicas, and `rolledOut(X-primary)` is then enough.

## Prometheus Operator and kube-prometheus-stack

### What it makes

Each `Prometheus`, `Alertmanager` and `ThanosRuler` becomes a StatefulSet per
shard; a `PrometheusAgent` a StatefulSet, or a DaemonSet with the
PrometheusAgentDaemonSet gate. Each is owned by its custom resource and gets
its labels copied, `helm.toolkit.fluxcd.io/*` included (pod labels not
checked).

The image comes from `spec.image`, then a tagged or digested base image, then
`sha`, `tag`, `version`. kube-prometheus-stack builds `spec.image` from
`prometheus.prometheusSpec.image` {registry, repository, tag, sha}. Operator
flags set from chart values supply the rest: `--prometheus-config-reloader`
(tag defaults to the chart's appVersion) and `--thanos-default-base-image` for
the Prometheus sidecar. ThanosRuler uses `thanosRulerSpec.image`.

### Readiness

The custom resources have no top-level `observedGeneration` or `Ready`, so
kstatus calls them Current at once. `Available` counts ready pods.
`Reconciled` is stamped with the current generation by a separate status
queue that can run before the sync finishes, so it can read True while the
StatefulSet holds the old spec. Health-check expressions on either share the
race (prometheus-operator#4975). In PrometheusAgent DaemonSet mode,
`Available` reads False/StatefulSetNotFound regardless, and status is not
refreshed on DaemonSet changes (a TODO in the source).

### Today

- **Made StatefulSets are read-only rows**, not grouped [#49].
- **They take the release's intent** [#50]. With an automated release, the
  Prometheus row reads "Automated: Flux releases new tags that match the
  policy", counts under the automated and problems filters, and never gets a
  tag. If the release names containers, a made row missing one becomes
  InvalidAnnotations, and stale ImageUpdateAutomations in that namespace stop
  being deleted. Whether ANN-6 hits rendered Deployments too is
  **unverified**.
- **They join shared values places** [#50]. A made workload that sorts
  first and shares an image with a writable rendered Deployment of the same
  release leaves the Deployment with no policy, and its marker names one
  owned by a made object; the confirmed case is Strimzi's
  `<cluster>-entity-operator` and the chart's `strimzi-cluster-operator`. Alertmanager holds the
  config-reloader place for Prometheus. A shared Thanos tag joins the sidecar
  and the ruler, though they are separate values.
- **A chart bump ends at HelmRelease Ready.** The trail follows no workload,
  so it says `live` while every replica runs the old version, or crash-loops.

### Planned

- **Operator parts** [#53]. After the release, wait for each pod-making
  custom resource it renders whose generation changed. For every workload it
  owns (every shard), end when the template runs the image the resource now
  resolves to and `rolledOut` holds; the conditions' own `observedGeneration`
  shows only that the operator has seen the change. Sidecar images come from the operator's new flags, so
  the operator Deployment's part comes first. A paused resource ends with a
  note; `Reconciled=False`, `Available=False` or `Available=Degraded` explain a
  wait. A
  StatefulSet stuck in an OrderedReady rollout never completes without a pod
  deletion, which needs `failed` [#56]. Prometheus and Flagger are the two
  cases that must work.
- **Copied labels ignored** [#50]: `Intent`, `Release()` and the inventory
  skip Helm labels on owned objects, `SharedLines` skips owned workloads, and
  the UI checks "not writable" before "automated".
- **`-distroless`** [#51]. Flux's semver skips pre-releases, so `semver:*`
  picks `v3.17.0` over `v3.17.0-distroless` and the row reads "behind" at the
  same version. On the writable `prometheus-node-exporter` subchart, which
  defaults to distroless, automation would commit the plain variant as an
  "upgrade". The default policy will keep the suffix with `filterTags`.
- **`sha`** [#51]. flux-retro reads only `digest` or `@` in the tag, so a
  marker on `tag` beside a set `sha` renders `repo:new@sha256:old`: the old
  binary runs and the row shows the new tag. A non-empty `sha`, or a running
  digest where the values have only a tag, will count as a pin.
- **Chart-coupled images** [#57]. The operator tag defaults to appVersion and
  must match the CRDs and config-reloader. Today an unset tag invites the user
  to "write the running tag there to hand it over", and `semver:*` could pass
  the CRDs. A container whose tag equals `status.history[0].appVersion` (with
  or without `-distroless`) will read "moves with the chart; automate the
  chart instead", as will the admission-webhook Deployment.
- **Chart majors are CRD changes** [#57]. `upgrade.crds` defaults to
  `Create`, which never updates an existing CRD; `CreateReplace` does. The
  default chart policy stays on the current major and offers newer ones to a
  person, and a chart row warns when CRDs ship without `CreateReplace`.
- **Out of scope:** writing `prometheusSpec.image` ([#49] excludes it). If
  added, it must refuse a set `prometheusSpec.version`, a set `sha`,
  `global.imageRegistry`, and a Prometheus major. The README will say the
  operator's own resource here is `prometheus.prometheusSpec.image` in the
  release values. Certgen hook Jobs are not rows; a failed hook already fails
  the release.

## OpenTelemetry Operator and mesh injectors

An `OpenTelemetryCollector` in `deployment`, `daemonset` or `statefulset`
mode makes `<name>-collector` (owner reference **unverified**). In `sidecar`
mode, and for `Instrumentation`, containers are injected at pod creation via
`sidecar.opentelemetry.io/inject` on the template or namespace. Labels are
copied unless filtered, and the default filter appears empty
(**unverified**); annotations reach at least the TargetAllocator. Status has
an int64 `observedGeneration`, `version` and `image`; its conditions were not
found.

**Today:** made collectors are read-only rows with the same label leaks
[#50]. `spec.image` and `spec.targetAllocator.image` are not writable.
Injected containers are not shown, which is correct, since flux-retro reads
templates, not Pods; a rollout still waits for them. An injected image that
cannot be pulled stalls the rollout, which ends `unseen` with no cause.

**Planned:** a made row tracked by copied annotations says so [#50].
Custom-resource image fields may become places to write [#61], ending on the
operator's `status.image` and each owned workload's rollout; sidecar mode and
Instrumentation end with "pods pick this up when recreated" [#53].
`ProgressDeadlineExceeded` ends the part as failed with Kubernetes' message,
and with ReplicaSet access a webhook denial shows word for word [#56].

### Istio, Linkerd and other injectors

- **A proxy committed to Git** (`istioctl kube-inject`, `linkerd inject`) is
  selected like any container, and automation could bump it apart from its
  control plane. **Planned** [#59]: recognise `istio-proxy`, `istio-init`,
  `istio-validation`, `linkerd-proxy`, `linkerd-init` or
  `sidecar.istio.io/status`, native sidecars included; leave them out of the
  default selection and refuse an explicit one.
- **Istio's `image: auto`** parses as image `auto` with no tag, and tracking
  it likely makes a failing scanner; nothing refuses a marker on it
  (inferred). **Planned** [#59]: refuse a tagless `auto`, or any tagless image
  with `inject.istio.io/templates`.
- The README will say injected containers are neither shown nor changed,
  and rollouts still wait for them.

## Argo Rollouts

A `Rollout` replaces a Deployment and makes its own ReplicaSets, from an
inline `spec.template` or a Deployment named by `spec.workloadRef`, with a
canary or blue-green strategy. Argo writes nothing to Git. Its
`observedGeneration` and `workloadObservedGeneration` are strings, so kstatus
cannot compute a status and a release that renders a Rollout hangs under a
kstatus wait (argo-rollouts#4672 open; fluxcd/flux2#4632 closed as not
planned). The mitigations are `healthCheckExprs` or
`spec.waitStrategy.name: legacy`. CEL on the string field failed until fluxcd/pkg commit 3619c73;
the first Flux release with it is **unverified**.

**Today:**

- An inline Rollout is not a row.
- A `workloadRef` Deployment is a writable row, which is right: Argo's guide
  sends updates there. No owner reference is documented (**unverified** that
  none is set). It reads `live` early: Argo's guide gives it `replicas: 0`
  and `scaleDown` drives it there; with `scaleDown: never` (the default) the
  trail times the Deployment's own pods, not the canary.
- A rendered Rollout without the CEL fix times out the release, and sibling
  rows show a failure that does not name it. With a mitigation, Ready can
  come while the canary is paused.
- After an abort the change counts as done, since the tag comes from the
  template.

**Planned** [#58]: a promotion part with one adapter per controller
(Flagger's is [#28]). For a `workloadRef` Deployment it ends when both string
generations match, the phase is Healthy, `stableRS` equals `currentPodHash`,
and `abort` is false, showing phase, step and `status.message` meanwhile. An
abort reads "serving *stable tag*; *new tag* aborted" and the tag is not
offered again. A failed release holding a Rollout gets a note naming the
upstream issues and both mitigations, which make Ready earlier than
promotion. Overtaken changes end `superseded` (that Argo restarts is
inferred). Whether blue-green needs the selectors read is **unverified**.
Later, Rollout may become a fifth pod kind when the CRD is served, with
strategic merge patches refused unless the kustomization carries Argo's
`openapi:` or `configurations:` [#60]; whether kustomize's `images:` reaches
it without them is **unverified**.

## KEDA and HPA

KEDA does not own or label its target; it owns `keda-hpa-<name>`.
`minReplicaCount` defaults to 0: KEDA scales 0 to 1, the HPA 1 to N. At 0,
Kubernetes, kstatus, `kubectl rollout status` and helm-controller all call the
rollout done, and no pod has pulled the image.

**Today:** the target is a writable row; the HPA and ScaledObject are not
read, and flux-retro never edits `replicas`. A change at 0 replicas reads
`live`. A wrong-architecture tag, missing pull secret or crashing build shows
up at the next activation, after the trail closed. This needs Git to omit
`replicas`, as intended with KEDA; with `replicas: 1` in Git the apply runs a
pod and the answer is right by accident (not tested). The same applies to an
HPA scaling to zero (alpha HPAScaleToZero), `kubectl scale --replicas=0`, or a
scale-down mid-rollout. Moves between 1 and N are already handled. A
VerticalPodAutoscaler only delays a rollout and needs nothing.

**Planned** [#55]: when `spec.replicas` is 0 as the part would end, it ends
with "no pod runs it: it is scaled to zero, and its next scale-up is the
first to pull this version", naming the scaler from `scaleTargetRef` or
`autoscaling/v2` HPAs. The trail is not held open, or every idle workload
would end `unseen`. The Flagger check comes first.

### ScaledJob

The image is at `spec.jobTargetRef.template.spec.containers[].image`, in Git.
KEDA owns the Jobs, and under `rollout.strategy: default` ends running Jobs
when the ScaledJob changes.

**Today:** neither is a row. A Deployment change also changes the ScaledJob
when a chart drives both from one `image.tag`, or when a kustomization
`images:` entry is updated (it rewrites every `containers` list). The review
lists only the Deployment, and KEDA ends the worker's Jobs on every bump.

**Planned:** before a write, name the other objects reading the same place,
"also changes ScaledJob X; KEDA ends its running Jobs" [#54] (Helm hook Jobs
undecided). Later, ScaledJob as a CronJob-like pod kind, "its next Job uses
it" [#60]. KEDA's conditions have no `observedGeneration`, so a
current-generation failure check would never fire.

## Data operators

The version line is usually a custom resource field, and a wrong automated
bump can mean a database migration.

### CloudNativePG

CloudNativePG makes Pods and PVCs directly; a `Pooler` makes an owned
PgBouncer Deployment. The version is `spec.imageName` or
`spec.imageCatalogRef`, else the operator's default, so an operator upgrade
becomes a database upgrade; a new major runs an offline `pg_upgrade`, and
`supervised` updates wait for a person. `Ready` (True only in "Cluster in
healthy state") carries its own `observedGeneration`, but kstatus reads only
the condition's status, so until the first status write the old `Ready=True`
passes.

**Today:** a Postgres cluster has no row, unexplained. A Pooler is a
read-only row that `--scan-mode=all` scans for a line nobody can change. A
chart bump that changes a Cluster's image ends at Ready, racing the operator.

**Planned:** a Cluster part ending on `Ready` at the current generation, a
healthy phase and `status.image` (when that is written is **unverified**);
"Waiting for user action" becomes `manual` [#53]. A README line on operators
that make Pods without a workload [#60]. A writable `spec.imageName` would be
capped to the current major and OS suffix, as FLX-19 caps a FluxInstance.

### Strimzi

Kafka, Connect and MirrorMaker 2 run under StrimziPodSets, not a row kind.
Entity Operator, Cruise Control, Kafka Exporter and Bridge are Deployments
(ownership **unverified**); the default label exclusion keeps
`helm.toolkit.fluxcd.io/*`. `spec.kafka.version` is the line; the tag
`<operator>-kafka-<kafka>` encodes both versions. Failure is `NotReady=True`,
which kstatus reads as Current.

**Today:** Kafka has no row. If one release renders the operator and a Kafka,
the made `<cluster>-entity-operator` runs the operator's image with copied
labels; sorting first, it takes the shared values place, and the real
operator line gets no policy and is "updated together with" a row never
written. How common that is, is unknown. A tracked release also scans the
made Deployments.

**Planned:** owned workloads leave shared places [#50]. A Kafka part ends on
the generation, a fresh `Ready`, `status.kafkaVersion`, and current
StrimziPodSets, with `NotReady=True` a failure [#53]. Made rows say "set by
the Strimzi operator's version".

### MinIO Tenant

minio/operator is archived. A Tenant makes an owned StatefulSet per pool;
`spec.image` uses non-semver `RELEASE.<timestamp>` tags; status has no
conditions or `observedGeneration`. **Today:** pool rows are read-only,
`semver:*` selects nothing, and a chart bump reads `live` at once.
**Planned** [#53]: a part on `currentState` "Initialized", green
`healthStatus` and each pool rolled out; no scanners for untracked owned rows;
nothing more for an archived operator. The update order is **unverified**.

### ECK

An `Elasticsearch` makes a StatefulSet per nodeSet with `OnDelete`, since ECK
deletes Pods itself. `spec.version` is the line; status has `phase`,
`version` (lowest running), `observedGeneration` and conditions, no `Ready`.
Kibana switches to `Recreate` for upgrades, with downtime. **Today:**
`rolledOut` calls any `OnDelete` StatefulSet `manual`, wrong for an owned one
once made workloads are followed. A chart bump ends at the observed
generation, likely mid-ApplyingChanges (**unverified**). **Planned** [#53]:
`manual` only without an owner; a part ending on `status.version`, phase
Ready, `RunningDesiredVersion` and `ReconciliationComplete`, with Stalled or
Invalid a failure; one version policy across a stack.

### The operators themselves

An operator's Deployment is a writable row, and a bump reads `live` when the
operator pod is ready, while its operands have barely started. **Planned**
[#57]: upgrade known operators as a unit through their chart or manifests,
like DSC-21, refusing image-only writes; warn on `upgrade.crds`; for each
managed resource, a part or a plain statement that operands are not followed.
Recognising an operator without a hard-coded list is open. Operators that
take a version rather than an image are [#61].

## Flux Operator

### ResourceSet

A ResourceSet renders objects from templates and inputs, labelled
`resourceset.fluxcd.controlplane.io/*`, with no owner reference;
`spec.wait` defaults to false. Input providers can render registry tags into
HelmRelease values without a commit: gitless automation.

**Today:** generated objects are refused as "not applied by a Flux
Kustomization", which suggests they are outside GitOps; [#49] wrongly says
they "already read as applied by Flux". Under `--scan-mode=all` they get
scanners whose "newer" tag the provider may never pick. Generated per-tenant
GitRepositories and Kustomizations are writable though inputs can rename or
delete them.

**Planned:** a `Generated` reason, "generated by ResourceSet ns/name; change
the ResourceSet or its inputs", and [#49] corrected. A version chosen by an
OCI input provider is shown as such, with no newer tag or scanner [#19].
Sources from a ResourceSet say so; preview environments from branch or
pull-request providers are refused for writing. After 0.4.0, literal images
in `spec.resources` may become writable, refusing `<<` values and
`resourcesTemplate` [#62].

### FluxInstance

A FluxInstance is a row (DSC-12), written through LOC-18. Status has
`lastAppliedRevision`, component images and a history; `Ready` is True only
after every health check.

**Today:** the row is right: "not in sync" until `Ready` at the new
generation, "failed" on `Ready=False`. The trail is not: it ends `live` at
apply, before anything is installed, unless the Kustomization has
`wait: true` or a health check on it.

**Planned** [#52]: a part ending when `lastAppliedRevision` holds the asked
version and `Ready` is True at the generation, with failures on the step; the
row shows "asks *v*, runs *v′*"; a paused instance is named as the reason.

## Summary

| Operator | What flux-retro shows today | What is wrong today | Issue |
| --- | --- | --- | --- |
| Flagger | Target as a writable row; `X-primary` as a separate read-only row; no Canary | `live` at 0 replicas before promotion; a failed analysis reads `live`; analyses outlast ten minutes; copied annotations track the primary | [#28], [#49], [#50] |
| Prometheus Operator | Made StatefulSets or DaemonSets as read-only rows | They take the release's intent and shared places; a chart bump is `live` at Ready | [#50], [#53], [#56] |
| kube-prometheus-stack chart | Writable rows | `-distroless` reads behind; `sha` not a pin; operator tag can pass its CRDs | [#51], [#57] |
| OpenTelemetry Operator | Collectors as read-only rows; injected containers hidden | Label leaks; `spec.image` not writable; stalls end `unseen` | [#50], [#61], [#56] |
| Istio, Linkerd | Committed proxies as containers | Proxies selectable alone; `image: auto` parsed as an image | [#59] |
| Argo Rollouts | Inline: nothing. `workloadRef`: writable row | `live` at 0 replicas; Rollout breaks the release unnamed; abort counts as done | [#58], [#60] |
| KEDA ScaledObject, HPA | Target as a writable row | `live` at 0 replicas with no pod run | [#55] |
| KEDA ScaledJob | Nothing | Changed unseen through a shared place | [#54], [#60] |
| CloudNativePG | Pooler as a read-only row; no Cluster | Pooler scanned; chart bump races Ready | [#53], [#60] |
| Strimzi | Made Deployments as read-only rows; no Kafka | Entity Operator can take the operator's place; failure reads Current | [#50], [#53] |
| MinIO | Pool StatefulSets as read-only rows | `semver:*` selects nothing; `live` at once | [#53] |
| ECK | Read-only StatefulSet rows | Owned `OnDelete` would read `manual`; bump ends at the generation | [#53] |
| Flux Operator ResourceSet | Generated objects refused | Refusal reads as outside GitOps; scanners against providers | [#49], [#19], [#62] |
| Flux Operator FluxInstance | A row with a correct state | Trail `live` at apply | [#52] |

[#19]: https://github.com/kingdonb/flux-retro/issues/19
[#28]: https://github.com/kingdonb/flux-retro/issues/28
[#49]: https://github.com/kingdonb/flux-retro/issues/49
[#50]: https://github.com/kingdonb/flux-retro/issues/50
[#51]: https://github.com/kingdonb/flux-retro/issues/51
[#52]: https://github.com/kingdonb/flux-retro/issues/52
[#53]: https://github.com/kingdonb/flux-retro/issues/53
[#54]: https://github.com/kingdonb/flux-retro/issues/54
[#55]: https://github.com/kingdonb/flux-retro/issues/55
[#56]: https://github.com/kingdonb/flux-retro/issues/56
[#57]: https://github.com/kingdonb/flux-retro/issues/57
[#58]: https://github.com/kingdonb/flux-retro/issues/58
[#59]: https://github.com/kingdonb/flux-retro/issues/59
[#60]: https://github.com/kingdonb/flux-retro/issues/60
[#61]: https://github.com/kingdonb/flux-retro/issues/61
[#62]: https://github.com/kingdonb/flux-retro/issues/62
