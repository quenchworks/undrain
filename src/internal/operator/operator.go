// Package operator is undrain's control loop: each tick it reads pods and PodDisruptionBudgets, and keeps one
// DrainReport per budget that holds up node drains. It keeps no state of its own between ticks but the last cause
// it sent an Event about.
package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	api "github.com/quenchworks/undrain/src/api/v1alpha1"
	"github.com/quenchworks/undrain/src/internal/budget"
	"github.com/quenchworks/undrain/src/internal/check"
)

// Config is what the operator's flags set.
type Config struct {
	Interval time.Duration
	After    time.Duration // how long pods may be unhealthy before it counts: a rollout does that for a moment
	Fix      bool          // false: never patch, only propose
}

type operator struct {
	cfg    Config
	kube   kubernetes.Interface
	dyn    dynamic.Interface
	causes map[types.UID]budget.Cause // last seen, so an Event fires once per change
}

// Run reconciles every Interval until ctx ends.
func Run(ctx context.Context, cfg Config, kube kubernetes.Interface, dyn dynamic.Interface) error {
	o := &operator{cfg: cfg, kube: kube, dyn: dyn, causes: map[types.UID]budget.Cause{}}
	t := time.NewTicker(cfg.Interval)
	defer t.Stop()
	for {
		if err := o.reconcile(ctx, time.Now()); err != nil {
			slog.Warn("reconcile", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (o *operator) reconcile(ctx context.Context, now time.Time) error {
	pods, pdbs, err := check.Read(ctx, o.kube)
	if err != nil {
		return err
	}
	namespaces, err := o.kube.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list namespaces: %w", err)
	}
	optedIn := map[string]bool{}
	for _, n := range namespaces.Items {
		optedIn[n.Name] = n.Annotations[api.AllowUnhealthyAnnotation] == "true"
	}
	reports, err := o.dyn.Resource(api.DrainReportResource).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list reports: %w", err)
	}
	current := map[string]*unstructured.Unstructured{}
	for i := range reports.Items {
		current[reports.Items[i].GetNamespace()+"/"+reports.Items[i].GetName()] = &reports.Items[i]
	}
	blocks := budget.Blocks(pods, pdbs)
	causes := map[types.UID]budget.Cause{}
	for i := range pdbs {
		b := &pdbs[i]
		st := status(b, pods, pdbs, blocks, now, o.cfg.After)
		cause := budget.Cause(st.Cause)
		if cause != "" && cause != o.causes[b.UID] {
			o.event(ctx, b, corev1.EventTypeWarning, "BlocksDrain", string(cause)+": "+st.Recommendation)
		}
		causes[b.UID] = cause
		msg, proposed, err := o.act(ctx, b, optedIn[b.Namespace], cause)
		if err != nil {
			slog.Warn("patch", "budget", b.Namespace+"/"+b.Name, "err", err)
		}
		st.ProposedPatch = proposed
		if msg != "" {
			st.LastAction = &api.Action{Time: now.UTC().Format(time.RFC3339), Message: msg}
			o.event(ctx, b, corev1.EventTypeNormal, "BudgetPatched", msg)
		}
		cur := current[b.Namespace+"/"+b.Name]
		if cur == nil && cause == "" && msg == "" {
			continue // never held anything up: nothing to say
		}
		if err := o.writeReport(ctx, now, b, cur, st); err != nil {
			slog.Warn("report", "budget", b.Namespace+"/"+b.Name, "err", err)
		}
	}
	o.causes = causes
	return nil
}

// status describes b. Pods that are not ready for a moment, as in a rollout, are no cause yet.
func status(b *policyv1.PodDisruptionBudget, pods []corev1.Pod, pdbs []policyv1.PodDisruptionBudget, blocks []budget.Block, now time.Time, after time.Duration) api.DrainReportStatus {
	members := budget.Members(b, pods)
	st := api.DrainReportStatus{Pods: b.Status.ExpectedPods, Ready: b.Status.CurrentHealthy, MustRun: b.Status.DesiredHealthy}
	for _, bl := range blocks { // in node order
		if bl.Pod.Namespace == b.Namespace && slices.Contains(bl.Budgets, b.Name) && !slices.Contains(st.Nodes, bl.Pod.Spec.NodeName) && len(st.Nodes) < 50 {
			st.Nodes = append(st.Nodes, bl.Pod.Spec.NodeName)
		}
	}
	cause, since := budget.Judge(b), budget.Since(b)
	advice := budget.Advice(b, cause, members)
	switch {
	case cause == budget.UnhealthyPods && len(st.Nodes) == 0: // a drain may take the pods that are not ready
		cause, advice = "", budget.Advice(b, "", nil)
	case cause == budget.UnhealthyPods && now.Sub(since) < after:
		cause, advice = "", fmt.Sprintf("too few pods are ready, for less than %s so far", after)
	case cause == budget.NotCounted && b.Status.ObservedGeneration < b.Generation:
		cause, advice = "", "changed a moment ago"
	}
	if two := budget.Overlap(b, members, pdbs); two != "" {
		cause, advice, since = budget.TwoBudgets, two, time.Time{}
	}
	st.Cause, st.Recommendation = string(cause), advice
	if cause == "" {
		st.Nodes = nil
	} else if !since.IsZero() {
		st.Since = since.UTC().Format(time.RFC3339)
	}
	return st
}

// act restores or fixes b when its annotations ask for it; else it returns the patch as proposed.
func (o *operator) act(ctx context.Context, b *policyv1.PodDisruptionBudget, nsOptedIn bool, cause budget.Cause) (msg, proposed string, err error) {
	patch, msg := plan(b, nsOptedIn)
	if patch != nil && o.cfg.Fix {
		// the version makes the API server refuse the patch when somebody changed the budget since it was read
		patch["metadata"].(map[string]any)["resourceVersion"] = b.ResourceVersion
		body, _ := json.Marshal(patch)
		if _, err := o.kube.PolicyV1().PodDisruptionBudgets(b.Namespace).Patch(ctx, b.Name, types.MergePatchType, body, metav1.PatchOptions{}); err != nil {
			return "", "", err
		}
		return msg, "", nil
	}
	if cause == budget.UnhealthyPods && !budget.AlwaysAllows(b) {
		return "", `{"spec":{"unhealthyPodEvictionPolicy":"AlwaysAllow"}}`, nil
	}
	return "", "", nil
}

// plan is the change b's annotations ask for, or nil.
func plan(b *policyv1.PodDisruptionBudget, nsOptedIn bool) (patch map[string]any, msg string) {
	const field = "unhealthyPodEvictionPolicy"
	previous, changed := b.Annotations[api.PreviousAnnotation]
	if b.Annotations[api.RestoreAnnotation] == "true" {
		ann := map[string]any{api.RestoreAnnotation: nil, api.PreviousAnnotation: nil, api.AllowUnhealthyAnnotation: nil}
		if nsOptedIn {
			ann[api.AllowUnhealthyAnnotation] = "false" // or the Namespace would opt it in again
		}
		patch = map[string]any{"metadata": map[string]any{"annotations": ann}}
		if !changed || !budget.AlwaysAllows(b) {
			return patch, "restore: nothing of undrain's to put back, opt-in removed"
		}
		if previous == "" {
			patch["spec"] = map[string]any{field: nil}
			return patch, "removed " + field + " again"
		}
		patch["spec"] = map[string]any{field: previous}
		return patch, "put " + field + " back to " + previous
	}
	want, set := b.Annotations[api.AllowUnhealthyAnnotation]
	if set && want != "true" || !set && !nsOptedIn || budget.AlwaysAllows(b) || changed { // changed: somebody put it back
		return nil, ""
	}
	if p := b.Spec.UnhealthyPodEvictionPolicy; p != nil {
		previous = string(*p)
	}
	return map[string]any{
		"metadata": map[string]any{"annotations": map[string]any{api.PreviousAnnotation: previous}},
		"spec":     map[string]any{field: string(policyv1.AlwaysAllow)},
	}, "set " + field + " to AlwaysAllow: pods that are not ready no longer hold a node"
}

// writeReport creates the DrainReport if there is none (owned by its budget, so it goes when the budget does) and
// writes the status through its subresource when something other than the time changed.
func (o *operator) writeReport(ctx context.Context, now time.Time, b *policyv1.PodDisruptionBudget, cur *unstructured.Unstructured, st api.DrainReportStatus) error {
	rc := o.dyn.Resource(api.DrainReportResource).Namespace(b.Namespace)
	old := api.DrainReportStatus{}
	if cur == nil {
		obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": api.GroupVersion.String(), "kind": "DrainReport"}}
		obj.SetName(b.Name)
		obj.SetNamespace(b.Namespace)
		obj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "policy/v1", Kind: "PodDisruptionBudget", Name: b.Name, UID: b.UID}})
		var err error
		cur, err = rc.Create(ctx, obj, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) { // made in an earlier tick that did not get to its status
			cur, err = rc.Get(ctx, b.Name, metav1.GetOptions{})
		}
		if err != nil {
			return err
		}
	} else if m, ok, _ := unstructured.NestedMap(cur.Object, "status"); ok {
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(m, &old); err != nil {
			return err
		}
	}
	if st.LastAction == nil {
		st.LastAction = old.LastAction
	}
	if st.Updated = old.Updated; reflect.DeepEqual(st, old) {
		return nil
	}
	st.Updated = now.UTC().Format(time.RFC3339)
	body, _ := json.Marshal(st)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return err
	}
	cur.Object["status"] = m
	_, err := rc.UpdateStatus(ctx, cur, metav1.UpdateOptions{})
	return err
}

func (o *operator) event(ctx context.Context, b *policyv1.PodDisruptionBudget, typ, reason, msg string) {
	now := metav1.Now()
	_, err := o.kube.CoreV1().Events(b.Namespace).Create(ctx, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{GenerateName: b.Name + "-", Namespace: b.Namespace},
		InvolvedObject: corev1.ObjectReference{APIVersion: "policy/v1", Kind: "PodDisruptionBudget", Name: b.Name, Namespace: b.Namespace, UID: b.UID},
		Type:           typ, Reason: reason, Message: msg,
		Source:         corev1.EventSource{Component: "undrain"},
		FirstTimestamp: now, LastTimestamp: now, Count: 1,
	}, metav1.CreateOptions{})
	if err != nil {
		slog.Warn("event", "budget", b.Namespace+"/"+b.Name, "reason", reason, "err", err)
	}
}
