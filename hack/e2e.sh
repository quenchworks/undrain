#!/usr/bin/env bash
# e2e on kind: `undrain check` must agree with the API server's own dry-run eviction for every pod of
# examples/budgets.yaml, the operator must report each budget, fix the opted-in one so that its pods can really be
# evicted, leave the others as they are, and put the policy back. It runs with the chart's own rights.
set -euo pipefail
name=${KIND_CLUSTER:-undrain-e2e}
export KUBECONFIG=${KUBECONFIG:-$(mktemp)}
clusters=$(kind get clusters)
grep -qx "$name" <<<"$clusters" || kind create cluster --name "$name"
kind export kubeconfig --name "$name" >/dev/null # also when CI created the cluster
[[ $(kubectl config current-context) == "kind-$name" ]] || { echo "not on kind-$name"; exit 1; }
ns=undrain-e2e
fail=0
bad() { echo "FAIL: $*"; fail=1; }
k() { kubectl -n "$ns" "$@"; }
policy() { k get pdb "$1" -o jsonpath='{.spec.unhealthyPodEvictionPolicy}'; }
report() { k get dr "$1" -o jsonpath="{.status.$2}" 2>/dev/null || true; }
evict() { # pod, "All" for a dry run or nothing for a real one
  printf '{"apiVersion":"policy/v1","kind":"Eviction","metadata":{"name":"%s","namespace":"%s"}}' "$1" "$ns" |
    kubectl create --raw "/api/v1/namespaces/$ns/pods/$1/eviction${2:+?dryRun=$2}" -f - 2>&1
}

# a bare pod is refused until the new namespace has its ServiceAccount
for i in $(seq 1 10); do kubectl apply -f examples/budgets.yaml >/dev/null && break; [[ $i -lt 10 ]]; sleep 2; done
for d in single twice fine; do k rollout status "deploy/$d" --timeout=180s; done
k wait --for=condition=Ready pod/bare --timeout=60s
for _ in $(seq 1 30); do # every pod runs, ready or not, and the budgets have counted them
  [[ $(k get pods --field-selector status.phase=Running --no-headers | wc -l) == 10 &&
    $(k get pdb -o jsonpath='{range .items[*]}{.metadata.name}={.status.expectedPods}/{.status.currentHealthy} {end}') == "fine=2/2 single=1/1 stuck=2/0 twice=2/2 watcher=2/0 web=2/2 " ]] && break
  sleep 2
done

rc=0
out=$(bin/undrain check) || rc=$?
echo "$out"
[[ $rc == 3 ]] || bad "check: exit code $rc, want 3"
row() { grep -qE "^[^ ]+ +$ns +$1 +$2 +$3" <<<"$out" || bad "check on $1: want $2 $3"; }
row 'single-[a-z0-9-]+' single 'never allows +[0-9a-z]+ +it covers one pod'
row 'stuck-[a-z0-9-]+' stuck 'unhealthy pods +[0-9a-z]+ +0 of 2 pods are ready and 1 must stay'
row 'twice-[a-z0-9-]+' twice,web 'two budgets +- +Kubernetes evicts no pod'
row bare - 'no controller'
while read -r p; do
  said=lets; grep -E "^[^ ]+ +$ns +$p " <<<"$out" | grep -qv 'no controller' && said=blocks
  real=lets; evict "$p" All >/dev/null || real=blocks
  [[ $said == "$real" ]] || bad "$p: undrain says $said, the API server $real"
done < <(k get pods -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}')
rc=0; bin/undrain check no-such-node 2>/dev/null || rc=$?
[[ $rc == 1 ]] || bad "check of an unknown node: exit code $rc, want 1"

helm dependency build charts/undrain >/dev/null
# the chart's CRD and rights are real; its image is not published yet, so the binary runs here as its ServiceAccount
helm upgrade --install undrain charts/undrain -n undrain-system --create-namespace -f charts/undrain/ci/e2e-values.yaml >/dev/null
kubectl -n undrain-system scale deploy undrain-undrain-operator --replicas=0 >/dev/null
kubectl wait --for=condition=Established crd/drainreports.undrain.quench-works.com --timeout=60s >/dev/null
sa=$(mktemp)
kubectl config view --raw --minify --flatten > "$sa"
kubectl --kubeconfig "$sa" config set-credentials op --token="$(kubectl -n undrain-system create token undrain-undrain-operator --duration=1h)" >/dev/null
kubectl --kubeconfig "$sa" config set-context --current --user=op >/dev/null
log="${TMPDIR:-/tmp}/undrain-e2e-operator.log"
KUBECONFIG=$sa bin/undrain operator --interval 5s --after 5s > "$log" 2>&1 &
op=$!
trap 'kill $op 2>/dev/null || true; rm -f "$sa"' EXIT
for _ in $(seq 1 24); do
  [[ $(policy stuck) == AlwaysAllow && $(report web cause) == "two budgets" ]] && break
  sleep 5
done
sleep 10 # two more passes, which must change nothing
k get dr
[[ $(policy stuck) == AlwaysAllow ]] || bad "stuck: policy is '$(policy stuck)'"
[[ $(report stuck recommendation) == "lets drains through" && -z $(report stuck cause) ]] || bad "stuck is still reported after the fix"
[[ $(report single cause) == "never allows" ]] || bad "report on single"
[[ $(report twice cause) == "two budgets" ]] || bad "report on twice"
[[ $(report watcher cause) == "unhealthy pods" && $(report watcher proposedPatch) == *AlwaysAllow* ]] || bad "report on watcher"
[[ -n $(report single 'nodes[0]') ]] || bad "report on single names no node"
[[ -z $(report fine recommendation) ]] || bad "a report on a budget that works"
for b in single watcher twice web fine; do [[ -z $(policy "$b") ]] || bad "$b was changed without opting in"; done
[[ $(k get events --field-selector reason=BudgetPatched --no-headers | wc -l) == 1 ]] || bad "want one BudgetPatched event"
[[ $(k get events --field-selector reason=BlocksDrain,involvedObject.name=single --no-headers | wc -l) == 1 ]] || bad "want one BlocksDrain event on single"

p=$(k get pods -l app=stuck -o jsonpath='{.items[0].metadata.name}')
evict "$p" >/dev/null || bad "a broken pod still cannot be evicted after the fix"
p=$(k get pods -l app=watcher -o jsonpath='{.items[0].metadata.name}')
! evict "$p" >/dev/null || bad "watcher's pod was evicted: the test proves nothing"

k annotate pdb stuck undrain.quench-works.com/restore=true >/dev/null
for _ in $(seq 1 24); do [[ -z $(policy stuck) ]] && break; sleep 5; done
sleep 10 # it must stay restored
[[ -z $(policy stuck) ]] || bad "restore left the policy at $(policy stuck)"
left=$(k get pdb stuck -o go-template='{{range $k, $v := .metadata.annotations}}{{$k}}{{"\n"}}{{end}}' | grep '^undrain\.' || true)
[[ -z $left ]] || bad "annotations left on stuck: $left"
if grep '"level":"\(WARN\|ERROR\)"' "$log"; then bad "the operator logged a problem"; fi
[[ $fail == 0 ]] && echo "E2E PASS"
exit $fail
