# Roadmap

What comes next, in rough order. Each line is one change someone can pick up. Shipped changes are in
[CHANGELOG.md](CHANGELOG.md).

## Next

- **Metrics and alerts.** Prometheus metrics per budget and cause, a ServiceMonitor and a PrometheusRule, as unoom has.
- **Room elsewhere.** Say when the pods of a node would fit on no other node, so a drain leaves them pending.
- **Autoscaler holds.** Pods annotated `cluster-autoscaler.kubernetes.io/safe-to-evict: "false"` or
  `karpenter.sh/do-not-disrupt: "true"`, which stop an autoscaler but not `kubectl drain`.
- **Admission policy.** Export a policy that warns about a budget that never allows an eviction when it is created.
