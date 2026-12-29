# Changelog

What changed in each release, newest first. Versions are MAJOR.MINOR.YYYYMMDDNN; a minor can ship more
than once in a day. What comes next is in [ROADMAP.md](ROADMAP.md).

## 1.0 (2026-12-29)

- **`undrain check [node...]`.** Every pod that would hold up a drain, with the budget, the cause and what would help,
  from pods and PodDisruptionBudgets alone, with nothing installed. Exit code 3 when something blocks.
- **Operator.** One Deployment that keeps a `DrainReport` per budget that holds up drains. No node agent.
- **Opt-in fix.** `undrain.quench-works.com/allow-unhealthy=true` on a budget or its Namespace sets
  `unhealthyPodEvictionPolicy: AlwaysAllow`, so pods that are not ready no longer hold a node. `restore=true` puts the
  budget's own policy back. `minAvailable`, `maxUnavailable` and the selector are never changed.
- **Chart.** CRD, least-privilege RBAC (`operator.remediate=false` drops the patch right) and a values schema.
