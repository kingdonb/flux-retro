# Hearing about a new version

Flux says so each time an `ImagePolicy` chooses a new version. Sending that
to a chat, or to a program of your own, takes two more objects, and they are
Flux's: a `Provider` and an `Alert`. flux-retro does not make them
([#68](https://github.com/kingdonb/flux-retro/issues/68)). This page shows
them written by hand, with the example of
[Doing it without flux-retro](without-flux-retro.md): a Deployment `podinfo`
in the namespace `default`, and its policy `podinfo-podinfod`.

[Flux's alerts guide](https://fluxcd.io/flux/monitoring/alerts/) is the full
account, and nothing here repeats it.

## The event

When a policy's choice changes, Flux's image-reflector-controller records an
event on the policy:

```console
$ flux events --for ImagePolicy/podinfo-podinfod -n default
LAST SEEN  TYPE    REASON     OBJECT                        MESSAGE
9s         Normal  Succeeded  ImagePolicy/podinfo-podinfod  Latest image tag for ghcr.io/stefanprodan/podinfo resolved to 6.17.0 (previously ghcr.io/stefanprodan/podinfo:6.5.0)
```

The event does not depend on automation. On a line with a marker it says
what Flux is about to commit. On a line that is tracked and has no marker it
says that there is a version somebody could release.

## Send it somewhere

A `Provider` is where to send. An `Alert` is which events.

```yaml
apiVersion: notification.toolkit.fluxcd.io/v1
kind: Provider
metadata:
  name: news
  namespace: default
spec:
  type: generic
  address: http://news.default.svc.cluster.local/hook
---
apiVersion: notification.toolkit.fluxcd.io/v1
kind: Alert
metadata:
  name: new-versions
  namespace: default
spec:
  providerRef:
    name: news
  eventSeverity: info
  eventSources:
    - kind: ImagePolicy
      name: "*"
  inclusionList:
    - "Latest image tag"
```

- **`type: generic`** posts the event as JSON to the address, which is what
  a program wants. For people there are `slack`, `msteams`, `discord`,
  `telegram`, `matrix` and more, each with its own address and Secret:
  [Provider reference](https://fluxcd.io/flux/components/notification/providers/).
- **`name: "*"`** is every policy in the Alert's namespace. To take only the
  policies flux-retro made, add its label under the name:

  ```yaml
      - kind: ImagePolicy
        name: "*"
        matchLabels:
          app.kubernetes.io/managed-by: flux-retro
  ```

- **Another namespace** is another entry with `namespace:` in it. Flux
  refuses that when it runs with `--no-cross-namespace-refs=true`; then each
  namespace needs an Alert and a Provider of its own.
- **`inclusionList`** keeps the Alert to this one message, and
  **`eventSeverity: info`** is needed because the event is not an error.
  Both are in the
  [Alert reference](https://fluxcd.io/flux/components/notification/alerts/).

An older Flux may have these two kinds as `v1beta3` only. Flux 2.10 serves
both.

## What arrives

The `generic` provider sends this, with the header
`Gotk-Component: image-reflector-controller`:

```json
{
  "involvedObject": {
    "kind": "ImagePolicy",
    "namespace": "default",
    "name": "podinfo-podinfod",
    "uid": "9cf1dafe-3d0b-496e-be21-d990750e7434",
    "apiVersion": "image.toolkit.fluxcd.io/v1",
    "resourceVersion": "1040"
  },
  "relatedObject": {
    "kind": "ImageRepository",
    "namespace": "default",
    "name": "ghcr-io-stefanprodan-podinfo-a39829ff",
    "uid": "9dd36695-4e7a-4cf2-96c9-c18ff84ee2e8",
    "apiVersion": "image.toolkit.fluxcd.io/v1",
    "resourceVersion": "938"
  },
  "severity": "info",
  "timestamp": "2026-12-23T23:44:31Z",
  "message": "Latest image tag for ghcr.io/stefanprodan/podinfo resolved to 6.17.0 (previously ghcr.io/stefanprodan/podinfo:6.5.0)",
  "reason": "Succeeded",
  "action": "SelectImage",
  "reportingController": "image-reflector-controller",
  "reportingInstance": "image-reflector-controller-66d77c6cb7-r5csp"
}
```

Nothing in it is signed. A receiver outside the cluster should check who is
calling: `generic-hmac` signs the body, and a Secret with a `headers` key
adds a header the receiver can compare
([generic webhook](https://fluxcd.io/flux/components/notification/providers/#generic-webhook),
[with HMAC](https://fluxcd.io/flux/components/notification/providers/#generic-webhook-with-hmac)).

## Two things to expect

**A new policy announces itself.** Its first choice is an event too, with no
"previously" in the message. Tracking twenty rows sends twenty messages.

**flux-retro makes two policies for some rows.** Where the range is not `*`
there is a second policy, `podinfo-podinfod.newest`, with the same label
([what flux-retro adds](without-flux-retro.md#what-flux-retro-adds)). An
Alert by label gets both, and they mean different things:

- `podinfo-podinfod` chose a version inside the range. If the line is
  automated, Flux commits it.
- `podinfo-podinfod.newest` chose a version outside the range. Nothing will
  commit it. It is a reason to look at the range.

The message is the same for both. The policy's name, in `involvedObject`,
tells them apart, and an Alert cannot: its lists match the message alone.

## Sooner than the next scan

A policy changes when its `ImageRepository` is scanned, at the repository's
`interval`: for the ones flux-retro makes, the chart's `scanInterval`, 5
minutes unless set. The news is that late at most, which is soon enough for
nearly everything. A registry that can call a webhook can
have the scan run at once, through a Flux `Receiver`:
[Running `main` on a cluster](releasing.md#running-main-on-a-cluster) has
one, and says why it is for a workload under development and not for every
workload.

## When the image comes from a mirror

A workload that runs from your own registry has a policy that scans your own
registry. Its event says when the mirror received a version, not when
upstream released it, and a mirror filled by hand or once a week is where
the waiting is.

To hear from upstream, scan upstream as well. The second `ImageRepository`
reads the list of tags and pulls nothing; no line is marked for its policy,
so nothing runs from it.

```yaml
apiVersion: image.toolkit.fluxcd.io/v1
kind: ImageRepository
metadata:
  name: podinfo-upstream
  namespace: default
spec:
  image: ghcr.io/stefanprodan/podinfo
  interval: 30m0s
---
apiVersion: image.toolkit.fluxcd.io/v1
kind: ImagePolicy
metadata:
  name: podinfo-upstream
  namespace: default
spec:
  imageRepositoryRef:
    name: podinfo-upstream
  policy:
    semver:
      range: ">=6.0.0"
```

Name that policy in the Alert's `eventSources`. An upstream with many kinds
of tag needs
[`filterTags`](https://fluxcd.io/flux/components/image/imagepolicies/#filter-tags)
to keep to releases.

What hears the news can then fill the mirror, for instance by starting the
workflow that runs
[`flux mirror sync`](https://github.com/fluxcd/flux-mirror). flux-retro does
not know that an image is a mirror of another, and its dashboard does not
show upstream ahead of the mirror:
[#11](https://github.com/kingdonb/flux-retro/issues/11).

## Everything that is behind, at once

An event is one change. For a list, `flux get image policy -A` shows what
every policy chose. It does not show what is running.

flux-retro's dashboard is drawn from `GET /api/v1/workloads`, which has both.
A [read-only instance](install.md#a-read-only-instance) started with
`insecureNoAuth` answers it without a sign-in, to a port-forward and to
nothing else: its listener is bound to loopback in the pod.

```bash
kubectl -n flux-retro-view port-forward deploy/flux-retro-view 9080:9080 &
curl -s http://localhost:9080/api/v1/workloads | jq -r '
  .workloads[] | . as $w | .containers[]
  | select(.status == "update-available" or .newest)
  | "\($w.namespace)/\($w.name) \(.name): runs \(.tag), latest \(.latest // "-"), newest \(.newest // "-")"'
```

```
podinfo/podinfo podinfod: runs 6.17.0, latest 6.17.0, newest 7.1.0
```

`update-available` is a tracked line whose policy chose another version than
the one in Git. An automated line is never that: its status is `automated`,
since Flux commits the version itself. `newest` is set when a later version
exists outside the range. This is the dashboard's own API, described in
[the web spec](spec/05-web.md), and it may change with the dashboard.
