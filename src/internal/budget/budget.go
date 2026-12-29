// Package budget answers the question the eviction API answers for one pod at a time, for all pods and with the
// reason: would a node drain get this pod off its node now? It needs nothing but pods and PodDisruptionBudgets.
package budget

import (
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// Cause is why a drain cannot evict a pod.
type Cause string

const (
	// NeverAllows: the budget wants every pod it covers to stay, so it refuses also when all are ready.
	NeverAllows Cause = "never allows"
	// UnhealthyPods: the budget would allow it, but too few of its pods are ready.
	UnhealthyPods Cause = "unhealthy pods"
	// TwoBudgets: the eviction API refuses a pod that more than one budget covers.
	TwoBudgets Cause = "two budgets"
	// NotCounted: the disruption controller could not work out the budget, or has not yet.
	NotCounted Cause = "not counted"
	// NoController: nothing would recreate the pod, so kubectl drain stops without --force.
	NoController Cause = "no controller"
)

// Block is one pod that a drain of its node cannot evict.
type Block struct {
	Pod     *corev1.Pod
	Budgets []string
	Cause   Cause
	Since   time.Time // zero when the cluster does not say
	Advice  string
}

// Blocks lists the pods that would hold up a drain of their node, in the order of node, namespace and name.
func Blocks(pods []corev1.Pod, pdbs []policyv1.PodDisruptionBudget) []Block {
	var out []Block
	for i := range pods {
		if b := blocked(&pods[i], pods, pdbs); b != nil {
			out = append(out, *b)
		}
	}
	slices.SortFunc(out, func(a, b Block) int {
		return strings.Compare(a.Pod.Spec.NodeName+"\x00"+a.Pod.Namespace+"\x00"+a.Pod.Name, b.Pod.Spec.NodeName+"\x00"+b.Pod.Namespace+"\x00"+b.Pod.Name)
	})
	return out
}

func blocked(p *corev1.Pod, pods []corev1.Pod, pdbs []policyv1.PodDisruptionBudget) *Block {
	owner := metav1.GetControllerOf(p)
	_, static := p.Annotations[corev1.MirrorPodAnnotationKey]
	switch {
	case p.Spec.NodeName == "" || static || owner != nil && owner.Kind == "DaemonSet":
		return nil // a drain leaves these alone
	case p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed || p.DeletionTimestamp != nil:
		return nil // done, or on its way out
	}
	if p.Status.Phase != corev1.PodPending { // the eviction API asks no budget about a pending pod
		cover := Covering(p, pdbs)
		var names []string
		for _, b := range cover {
			names = append(names, b.Name)
		}
		if len(cover) > 1 {
			slices.Sort(names)
			return &Block{Pod: p, Budgets: names, Cause: TwoBudgets, Advice: twoAdvice(names)}
		}
		if len(cover) == 1 && !lets(cover[0], p) {
			c := Judge(cover[0])
			return &Block{Pod: p, Budgets: names, Cause: c, Since: Since(cover[0]), Advice: Advice(cover[0], c, Members(cover[0], pods))}
		}
	}
	if owner == nil {
		return &Block{Pod: p, Cause: NoController, Advice: "nothing recreates it: kubectl drain needs --force and deletes it for good"}
	}
	return nil
}

func twoAdvice(names []string) string {
	return "Kubernetes evicts no pod with two budgets: keep one of " + strings.Join(names, ", ")
}

// lets follows the eviction API (pkg/registry/core/pod/storage/eviction.go) for a pod that b alone covers.
func lets(b *policyv1.PodDisruptionBudget, p *corev1.Pod) bool {
	if !ready(p) {
		if AlwaysAllows(b) || b.Status.CurrentHealthy >= b.Status.DesiredHealthy && b.Status.DesiredHealthy > 0 {
			return true
		}
	}
	return b.Status.ObservedGeneration >= b.Generation && b.Status.DisruptionsAllowed > 0
}

// AlwaysAllows says whether pods that are not ready may go at any time.
func AlwaysAllows(b *policyv1.PodDisruptionBudget) bool {
	return b.Spec.UnhealthyPodEvictionPolicy != nil && *b.Spec.UnhealthyPodEvictionPolicy == policyv1.AlwaysAllow
}

// Judge says why b allows no eviction, or "" when it allows one or covers no pod.
func Judge(b *policyv1.PodDisruptionBudget) Cause {
	s := b.Status
	c := meta.FindStatusCondition(s.Conditions, policyv1.DisruptionAllowedCondition)
	switch {
	case s.ObservedGeneration < b.Generation || c != nil && c.Reason == policyv1.SyncFailedReason:
		return NotCounted
	case s.DisruptionsAllowed > 0 || s.ExpectedPods == 0:
		return ""
	case s.DesiredHealthy >= s.ExpectedPods:
		return NeverAllows
	}
	return UnhealthyPods
}

// Since is when b last stopped allowing evictions.
func Since(b *policyv1.PodDisruptionBudget) time.Time {
	if c := meta.FindStatusCondition(b.Status.Conditions, policyv1.DisruptionAllowedCondition); c != nil && c.Status == metav1.ConditionFalse {
		return c.LastTransitionTime.Time
	}
	return time.Time{}
}

// Advice is the one-line answer for b, whose pods are members.
func Advice(b *policyv1.PodDisruptionBudget, c Cause, members []*corev1.Pod) string {
	s := b.Status
	switch c {
	case NeverAllows:
		switch {
		case b.Spec.MaxUnavailable != nil:
			return fmt.Sprintf("maxUnavailable %s lets no pod go: set it to 1", b.Spec.MaxUnavailable.String())
		case s.ExpectedPods == 1:
			return "it covers one pod and never lets it go: run two, or set maxUnavailable to 1 and accept a short stop"
		case b.Spec.MinAvailable != nil:
			return fmt.Sprintf("minAvailable %s keeps all %d pods: lower it, or set maxUnavailable to 1", b.Spec.MinAvailable.String(), s.ExpectedPods)
		}
	case UnhealthyPods:
		a := fmt.Sprintf("%d of %d pods are ready and %d must stay", s.CurrentHealthy, s.ExpectedPods, s.DesiredHealthy)
		var down []string
		for _, p := range members {
			if !ready(p) && p.DeletionTimestamp == nil {
				down = append(down, p.Name)
			}
		}
		if len(down) > 0 {
			slices.Sort(down)
			a += ": look at " + down[0]
			if len(down) > 1 {
				a += fmt.Sprintf(" and %d more", len(down)-1)
			}
			if !AlwaysAllows(b) {
				a += "; unhealthyPodEvictionPolicy AlwaysAllow lets a drain take such pods"
			}
		}
		return a
	case NotCounted:
		if cond := meta.FindStatusCondition(s.Conditions, policyv1.DisruptionAllowedCondition); cond != nil && cond.Reason == policyv1.SyncFailedReason && cond.Message != "" {
			return "Kubernetes cannot work it out: " + cond.Message
		}
		return "Kubernetes has not worked it out yet: try again"
	}
	return "lets drains through"
}

// Overlap names the budgets that share a running pod with b, and the advice about them; "" when none does.
func Overlap(b *policyv1.PodDisruptionBudget, members []*corev1.Pod, pdbs []policyv1.PodDisruptionBudget) string {
	for _, p := range members {
		if cover := Covering(p, pdbs); len(cover) > 1 {
			var names []string
			for _, c := range cover {
				names = append(names, c.Name)
			}
			slices.Sort(names)
			return twoAdvice(names)
		}
	}
	return ""
}

// Covering lists the budgets whose selector matches p.
func Covering(p *corev1.Pod, pdbs []policyv1.PodDisruptionBudget) []*policyv1.PodDisruptionBudget {
	var out []*policyv1.PodDisruptionBudget
	for i := range pdbs {
		if covers(&pdbs[i], p) {
			out = append(out, &pdbs[i])
		}
	}
	return out
}

// Members lists the pods b covers.
func Members(b *policyv1.PodDisruptionBudget, pods []corev1.Pod) []*corev1.Pod {
	var out []*corev1.Pod
	for i := range pods {
		if covers(b, &pods[i]) {
			out = append(out, &pods[i])
		}
	}
	return out
}

func covers(b *policyv1.PodDisruptionBudget, p *corev1.Pod) bool {
	if b.Namespace != p.Namespace {
		return false
	}
	// policy/v1: no selector matches nothing, an empty one everything in the namespace
	sel, err := metav1.LabelSelectorAsSelector(b.Spec.Selector)
	return err == nil && sel.Matches(labels.Set(p.Labels))
}

func ready(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
