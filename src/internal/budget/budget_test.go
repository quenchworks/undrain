package budget

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func pod(name, app string, ready bool, owner string) corev1.Pod {
	s := corev1.ConditionFalse
	if ready {
		s = corev1.ConditionTrue
	}
	p := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: map[string]string{"app": app}},
		Spec:   corev1.PodSpec{NodeName: "n1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: s}}}}
	if owner != "" {
		yes := true
		p.OwnerReferences = []metav1.OwnerReference{{Kind: owner, Name: "o", Controller: &yes}}
	}
	return p
}

// pdb has the status that the disruption controller of v1.37.0 gave the same budget in kind.
func pdb(name, app string, expected, healthy, desired, allowed int32) policyv1.PodDisruptionBudget {
	one := intstr.FromInt32(1)
	return policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Generation: 1},
		Spec:   policyv1.PodDisruptionBudgetSpec{MinAvailable: &one, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": app}}},
		Status: policyv1.PodDisruptionBudgetStatus{ObservedGeneration: 1, ExpectedPods: expected, CurrentHealthy: healthy, DesiredHealthy: desired, DisruptionsAllowed: allowed}}
}

func TestBlocks(t *testing.T) {
	always := policyv1.AlwaysAllow
	open := pdb("b", "a", 2, 0, 1, 0)
	open.Spec.UnhealthyPodEvictionPolicy = &always
	stale := pdb("b", "a", 2, 2, 1, 1)
	stale.Generation = 2
	failed := pdb("b", "a", 0, 0, 0, 0)
	failed.Status.Conditions = []metav1.Condition{{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionFalse, Reason: policyv1.SyncFailedReason, Message: "no controller"}}
	nothing := pdb("b", "a", 1, 1, 1, 0)
	nothing.Spec.Selector = nil
	elsewhere := pdb("b", "a", 1, 1, 1, 0)
	elsewhere.Namespace = "other"
	pending, done, going, static := pod("p", "a", false, "ReplicaSet"), pod("p", "a", false, "Job"), pod("p", "a", true, "ReplicaSet"), pod("p", "a", true, "Node")
	pending.Status.Phase, done.Status.Phase = corev1.PodPending, corev1.PodSucceeded
	now := metav1.Now()
	going.DeletionTimestamp = &now
	static.Annotations = map[string]string{corev1.MirrorPodAnnotationKey: "x"}

	type budgets = []policyv1.PodDisruptionBudget
	for _, tc := range []struct {
		name  string
		pod   corev1.Pod
		pdbs  budgets
		cause Cause // "": a drain takes the pod
		says  string
	}{
		{"one replica that must stay", pod("p", "a", true, "ReplicaSet"), budgets{pdb("b", "a", 1, 1, 1, 0)}, NeverAllows, "run two"},
		{"too few ready", pod("p", "a", true, "ReplicaSet"), budgets{pdb("b", "a", 3, 1, 2, 0)}, UnhealthyPods, "1 of 3 pods are ready and 2 must stay"},
		{"not ready, none ready", pod("p", "a", false, "ReplicaSet"), budgets{pdb("b", "a", 2, 0, 1, 0)}, UnhealthyPods, "look at p; unhealthyPodEvictionPolicy"},
		{"not ready, enough others are", pod("p", "a", false, "ReplicaSet"), budgets{pdb("b", "a", 2, 1, 1, 0)}, "", ""},
		{"not ready, AlwaysAllow", pod("p", "a", false, "ReplicaSet"), budgets{open}, "", ""},
		{"ready, AlwaysAllow changes nothing", pod("p", "a", true, "ReplicaSet"), budgets{open}, UnhealthyPods, ""},
		{"allowed", pod("p", "a", true, "ReplicaSet"), budgets{pdb("b", "a", 2, 2, 1, 1)}, "", ""},
		{"two budgets, one allows", pod("p", "a", true, "ReplicaSet"), budgets{pdb("c", "a", 2, 2, 1, 1), pdb("b", "a", 2, 1, 1, 0)}, TwoBudgets, "keep one of b, c"},
		{"budget changed a moment ago", pod("p", "a", true, "ReplicaSet"), budgets{stale}, NotCounted, "try again"},
		{"controller cannot count", pod("p", "a", true, "ReplicaSet"), budgets{failed}, NotCounted, "no controller"},
		{"budget without a selector", pod("p", "a", true, "ReplicaSet"), budgets{nothing}, "", ""},
		{"budget of another namespace", pod("p", "a", true, "ReplicaSet"), budgets{elsewhere}, "", ""},
		{"nothing recreates it", pod("p", "a", true, ""), nil, NoController, "--force"},
		{"DaemonSet", pod("p", "a", true, "DaemonSet"), budgets{pdb("b", "a", 1, 1, 1, 0)}, "", ""},
		{"static pod", static, budgets{pdb("b", "a", 1, 1, 1, 0)}, "", ""},
		{"pending", pending, budgets{pdb("b", "a", 1, 0, 1, 0)}, "", ""},
		{"finished", done, budgets{pdb("b", "a", 1, 0, 1, 0)}, "", ""},
		{"on its way out", going, budgets{pdb("b", "a", 1, 1, 1, 0)}, "", ""},
	} {
		got := Blocks([]corev1.Pod{tc.pod}, tc.pdbs)
		if tc.cause == "" {
			if len(got) != 0 {
				t.Errorf("%s: blocked by %q", tc.name, got[0].Cause)
			}
			continue
		}
		if len(got) != 1 || got[0].Cause != tc.cause || !strings.Contains(got[0].Advice, tc.says) {
			t.Errorf("%s: got %+v, want %q saying %q", tc.name, got, tc.cause, tc.says)
		}
	}
}
