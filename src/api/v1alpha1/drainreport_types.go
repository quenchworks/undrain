package v1alpha1

import "k8s.io/apimachinery/pkg/runtime/schema"

var GroupVersion = schema.GroupVersion{Group: Group, Version: "v1alpha1"}

// DrainReportResource is the plural resource the dynamic client addresses.
var DrainReportResource = GroupVersion.WithResource("drainreports")

// DrainReportStatus says whether one PodDisruptionBudget holds up node drains, why, and what would help. A
// DrainReport has the name of its budget and no spec: the operator writes the status and nothing reads a desired
// state.
type DrainReportStatus struct {
	// Updated is when this status last changed (RFC 3339).
	Updated string `json:"updated"`
	// Cause is a budget.Cause value; empty when the budget lets drains through.
	Cause string `json:"cause,omitempty"`
	// Since is when the budget last stopped allowing evictions (RFC 3339).
	Since          string `json:"since,omitempty"`
	Recommendation string `json:"recommendation"`
	// Pods the budget covers, how many are ready, and how many of them must stay.
	Pods    int32 `json:"pods"`
	Ready   int32 `json:"ready"`
	MustRun int32 `json:"mustRun"`
	// Nodes that cannot be drained now because of this budget, at most 50.
	Nodes []string `json:"nodes,omitempty"`
	// LastAction is the operator's last change to the budget, if it made one.
	LastAction *Action `json:"lastAction,omitempty"`
	// ProposedPatch is the merge patch the operator would apply if the budget carried allow-unhealthy=true.
	ProposedPatch string `json:"proposedPatch,omitempty"`
}

// Action records a change the operator made.
type Action struct {
	Time    string `json:"time"`
	Message string `json:"message"`
}
