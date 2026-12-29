// Package v1alpha1 is the undrain.quench-works.com/v1alpha1 API: the DrainReport the operator keeps per
// PodDisruptionBudget and the annotations that steer it. charts/undrain/crds holds the CustomResourceDefinition;
// keep the two in step.
package v1alpha1

// Group is the API group of every undrain resource.
const Group = "undrain.quench-works.com"

// AllowUnhealthyAnnotation set to "true" on a PodDisruptionBudget (or on its Namespace) lets undrain set
// unhealthyPodEvictionPolicy to AlwaysAllow, so pods that are not ready no longer hold a node. undrain never
// changes minAvailable, maxUnavailable or the selector.
const AllowUnhealthyAnnotation = Group + "/allow-unhealthy"

// PreviousAnnotation is where the operator keeps the policy a budget had before; empty when it had none.
const PreviousAnnotation = Group + "/previous-policy"

// RestoreAnnotation set to "true" on a budget the operator changed puts that policy back and drops the opt-in.
const RestoreAnnotation = Group + "/restore"
