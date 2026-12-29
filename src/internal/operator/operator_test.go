package operator

import (
	"encoding/json"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	api "github.com/quenchworks/undrain/src/api/v1alpha1"
	"github.com/quenchworks/undrain/src/internal/budget"
)

func TestPlan(t *testing.T) {
	always, ifHealthy := policyv1.AlwaysAllow, policyv1.IfHealthyBudget
	type ann = map[string]string
	for _, tc := range []struct {
		name   string
		ann    ann
		policy *policyv1.UnhealthyPodEvictionPolicyType
		ns     bool
		want   string
	}{
		{"not opted in", nil, nil, false, `null`},
		{"opted in", ann{api.AllowUnhealthyAnnotation: "true"}, nil, false,
			`{"metadata":{"annotations":{"undrain.quench-works.com/previous-policy":""}},"spec":{"unhealthyPodEvictionPolicy":"AlwaysAllow"}}`},
		{"opted in by the Namespace", nil, &ifHealthy, true,
			`{"metadata":{"annotations":{"undrain.quench-works.com/previous-policy":"IfHealthyBudget"}},"spec":{"unhealthyPodEvictionPolicy":"AlwaysAllow"}}`},
		{"opted out of the Namespace", ann{api.AllowUnhealthyAnnotation: "false"}, nil, true, `null`},
		{"done", ann{api.AllowUnhealthyAnnotation: "true", api.PreviousAnnotation: ""}, &always, false, `null`},
		{"somebody put it back", ann{api.AllowUnhealthyAnnotation: "true", api.PreviousAnnotation: ""}, nil, false, `null`},
		{"restore", ann{api.RestoreAnnotation: "true", api.PreviousAnnotation: "", api.AllowUnhealthyAnnotation: "true"}, &always, false,
			`{"metadata":{"annotations":{"undrain.quench-works.com/allow-unhealthy":null,"undrain.quench-works.com/previous-policy":null,"undrain.quench-works.com/restore":null}},"spec":{"unhealthyPodEvictionPolicy":null}}`},
		{"restore under a Namespace opt-in", ann{api.RestoreAnnotation: "true", api.PreviousAnnotation: "IfHealthyBudget"}, &always, true,
			`{"metadata":{"annotations":{"undrain.quench-works.com/allow-unhealthy":"false","undrain.quench-works.com/previous-policy":null,"undrain.quench-works.com/restore":null}},"spec":{"unhealthyPodEvictionPolicy":"IfHealthyBudget"}}`},
		{"restore of a policy that was never ours", ann{api.RestoreAnnotation: "true"}, &always, false,
			`{"metadata":{"annotations":{"undrain.quench-works.com/allow-unhealthy":null,"undrain.quench-works.com/previous-policy":null,"undrain.quench-works.com/restore":null}}}`},
	} {
		b := &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Annotations: tc.ann}, Spec: policyv1.PodDisruptionBudgetSpec{UnhealthyPodEvictionPolicy: tc.policy}}
		p, _ := plan(b, tc.ns)
		if got, _ := json.Marshal(p); string(got) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// A rollout leaves too few pods ready for a moment. That is no report yet, and neither is a budget whose broken pods
// a drain may take.
func TestStatus(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	b := &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "ns"},
		Status: policyv1.PodDisruptionBudgetStatus{ExpectedPods: 3, CurrentHealthy: 1, DesiredHealthy: 2,
			Conditions: []metav1.Condition{{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionFalse, LastTransitionTime: metav1.NewTime(now.Add(-time.Minute))}}}}
	on := func(node string) budget.Block {
		return budget.Block{Pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "ns"}, Spec: corev1.PodSpec{NodeName: node}}, Budgets: []string{"b"}}
	}
	blocks := []budget.Block{on("n1"), on("n1"), on("n2")}
	if st := status(b, nil, nil, blocks, now, 5*time.Minute); st.Cause != "" || st.Nodes != nil {
		t.Errorf("reported after a minute: %+v", st)
	}
	later := now.Add(5 * time.Minute)
	if st := status(b, nil, nil, blocks, later, 5*time.Minute); st.Cause != "unhealthy pods" || len(st.Nodes) != 2 {
		t.Errorf("after six minutes: %+v", st)
	}
	if st := status(b, nil, nil, nil, later, 5*time.Minute); st.Cause != "" {
		t.Errorf("reported although it blocks no pod: %+v", st)
	}
}
