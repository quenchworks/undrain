# undrain

**English** · [العربية](README.ar.md) · [Español](README.es.md)

undrain finds what would block a Kubernetes node drain, says why, and, where you opt in, stops broken pods from holding a node.

A node upgrade drains the node first, and one pod can hold it up for hours. `kubectl drain` then repeats a single sentence, `Cannot evict pod as it would violate the pod's disruption budget`, every five seconds. The sentence is the same for a budget that waits for a pod to recover and for a budget that can never be met. undrain tells them apart, for every node, before anybody drains.

It is the node sibling of [unthrottle](https://github.com/quenchworks/unthrottle) (CPU), [unoom](https://github.com/quenchworks/unoom) (memory), [unevict](https://github.com/quenchworks/unevict) (disk) and [unprobe](https://github.com/quenchworks/unprobe) (probes), and part of the [QuenchWorks](https://quench-works.com) tools.

## Causes

| Cause | What it means | What helps |
|---|---|---|
| `never allows` | The PodDisruptionBudget wants every pod it covers to stay, so it refuses also when all are ready. Often one replica with `minAvailable: 1` | Run one more replica, or allow one to be away. Only you can decide that |
| `unhealthy pods` | The budget would allow it, but too few of its pods are ready | Repair the pods. The opt-in fix lets a drain take the broken ones |
| `two budgets` | More than one budget covers the pod, and Kubernetes evicts no such pod | Keep one budget |
| `not counted` | Kubernetes could not work the budget out | The reason is in the advice |
| `no controller` | Nothing would recreate the pod, so `kubectl drain` stops without `--force` | Use a Deployment, or accept that it goes for good |

## Try it

`undrain check` needs nothing installed in the cluster. It lists pods and PodDisruptionBudgets, and evicts nothing:

```bash
go install github.com/quenchworks/undrain/src/cmd/undrain@latest
undrain check            # every node
undrain check node-a     # one node
```

```
NODE    NAMESPACE  POD                       BUDGET     CAUSE           SINCE  ADVICE
node-a  shop       bare                      -          no controller   -      nothing recreates it: kubectl drain needs --force and deletes it for good
node-a  shop       single-74c787bc56-4rg2v   single     never allows    94s    it covers one pod and never lets it go: run two, or set maxUnavailable to 1 and accept a short stop
node-a  shop       twice-74976467d8-56wsr    twice,web  two budgets     -      Kubernetes evicts no pod with two budgets: keep one of twice, web
node-a  shop       watcher-84fd8cb58c-mfsgf  watcher    unhealthy pods  94s    0 of 2 pods are ready and 1 must stay: look at watcher-84fd8cb58c-mfsgf and 1 more; unhealthyPodEvictionPolicy AlwaysAllow lets a drain take such pods
```

It exits with 3 when something blocks, 0 when nothing does and 1 when it could not tell, so a script can stop before the upgrade starts.

The operator keeps one `DrainReport` per budget that holds up drains:

```bash
helm install undrain oci://ghcr.io/quenchworks/charts/undrain -n undrain-system --create-namespace
kubectl get drainreports -A
```

## Stop broken pods from holding a node

By default a budget also protects pods that are not ready. When too few are ready, a drain can take none of them, not even the broken ones. Let it, for one budget:

```bash
kubectl annotate pdb/api undrain.quench-works.com/allow-unhealthy=true
# later, to put the budget's own policy back:
kubectl annotate pdb/api undrain.quench-works.com/restore=true
```

undrain then sets `unhealthyPodEvictionPolicy: AlwaysAllow` on it. Ready pods stay as protected as before. This is the only thing it ever changes: `minAvailable`, `maxUnavailable` and the selector are yours.

Annotating a Namespace opts in every budget there that does not set the key itself; `allow-unhealthy: "false"` on a budget opts it out. Without the opt-in, the report carries `proposedPatch`, the patch undrain would apply. The policy from before is kept in `undrain.quench-works.com/previous-policy`. When somebody or a tool such as Argo CD changes the policy back, undrain leaves it; put the change into the source as well.

## What it does not say

- Whether the pods fit on another node. A drain can succeed and leave them pending.
- Pods that an autoscaler may not move because of an annotation. `kubectl drain` does not look at those.
- The answer is about now. During a drain the budgets change as pods move.

## Rights

One Deployment, with no node agent and no right to evict. It lists pods, namespaces and PodDisruptionBudgets, writes its own DrainReports and events, and, with `operator.remediate`, patches PodDisruptionBudgets.

## Chart values

| Value | Default | Meaning |
|---|---|---|
| `operator.interval` | `30s` | How often pods and budgets are read |
| `operator.after` | `5m` | How long too few pods may be ready before it is reported. A rollout does that for a moment |
| `operator.remediate` | `true` | Grant the patch right for the opt-in fix; `false` reports and proposes only |

## Develop

```bash
make help        # every target
make check       # gofmt, vet, tests, CVE scan, chart lint
make e2e         # kind: every answer against the API server's own, the fix, restore
make kind-down
```

[DESIGN.md](DESIGN.md) records the behaviour undrain is built on, seen on Kubernetes v1.37.0.

## License

[MIT](LICENSE)
