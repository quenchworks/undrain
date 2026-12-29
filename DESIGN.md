# undrain: design

undrain says which pods would hold up a node drain, and why, before somebody drains. It is the node sibling of
unthrottle (CPU), unoom (memory), unevict (disk) and unprobe (probes).

## What Kubernetes says (kind, v1.37.0, 2026-12-29)

A lab with one app per case, each pod asked for with a dry-run eviction, then `kubectl drain --dry-run=server`.

| Case | The eviction API's answer |
|---|---|
| One replica, `minAvailable: 1` | 429 `Cannot evict pod as it would violate the pod's disruption budget.` |
| Two pods that never get ready, `maxUnavailable: 1` | The same sentence |
| Two budgets over the same pods | 500 `This pod has more than one PodDisruptionBudget, which the eviction subresource does not support.` |
| A pod without a controller | Allowed. `kubectl drain` refuses it without `--force` |

`kubectl drain` tries a 429 again every five seconds until its timeout, which by default never comes. The first case
will never end by itself, the second ends when the pods recover, and the sentence is the same for both. The budget's
status holds the difference: `desiredHealthy >= expectedPods` means that it refuses also when every pod is ready.

## Data: pods and budgets only

The verdict on a pod follows the eviction API's own order (`pkg/registry/core/pod/storage/eviction.go`):

1. A pod that is pending, finished or on its way out is evicted without asking a budget.
2. More than one matching budget: refused.
3. A pod that is not ready goes when the budget's `unhealthyPodEvictionPolicy` is `AlwaysAllow`, or when enough other
   pods are ready.
4. Otherwise `disruptionsAllowed` decides.

undrain asks no eviction, not even a dry run, because that needs the right to evict (`create` on `pods/eviction`).
The end-to-end test does ask, for every pod, and fails when the two answers differ.

DaemonSet pods and static pods are left out, as `kubectl drain` leaves them on the node.

## The fix

Only `unhealthyPodEvictionPolicy: AlwaysAllow` is ever written, and only on a budget (or Namespace) that opts in. It
lets a drain take pods that are not ready. It never lowers the number of ready pods. Raising `maxUnavailable` or
adding a replica would: that is a decision about the app, so undrain only says it.

The patch names the version of the budget it was made from, so the API server refuses it when somebody changed the
budget in between. When the policy is changed back by hand or by a GitOps tool, undrain does not fight for it.

## Reports

One `DrainReport` per budget, with the budget's name and owned by it. A budget that never held anything up gets none.
Too few ready pods is reported after five minutes (`--after`), since every rollout does that for a moment.
