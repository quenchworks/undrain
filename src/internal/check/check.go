// Package check is `undrain check`: one pass over the cluster that lists every pod a node drain could not evict
// now. It also holds the reads the operator shares.
package check

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/duration"
	"k8s.io/client-go/kubernetes"

	"github.com/quenchworks/undrain/src/internal/budget"
)

// Read lists the cluster's pods and PodDisruptionBudgets.
func Read(ctx context.Context, kube kubernetes.Interface) ([]corev1.Pod, []policyv1.PodDisruptionBudget, error) {
	pods, err := kube.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list pods: %w", err)
	}
	pdbs, err := kube.PolicyV1().PodDisruptionBudgets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list poddisruptionbudgets: %w", err)
	}
	return pods.Items, pdbs.Items, nil
}

// Run prints what blocks a drain of the named nodes, or of any node, and returns how many pods do.
func Run(ctx context.Context, kube kubernetes.Interface, nodes []string, w io.Writer) (int, error) {
	for _, n := range nodes { // a typo must not read as "nothing blocks"
		if _, err := kube.CoreV1().Nodes().Get(ctx, n, metav1.GetOptions{}); err != nil {
			return 0, fmt.Errorf("node %s: %w", n, err)
		}
	}
	pods, pdbs, err := Read(ctx, kube)
	if err != nil {
		return 0, err
	}
	found := budget.Blocks(pods, pdbs)
	if len(nodes) > 0 {
		found = slices.DeleteFunc(found, func(b budget.Block) bool { return !slices.Contains(nodes, b.Pod.Spec.NodeName) })
	}
	if len(found) == 0 {
		_, err := fmt.Fprintln(w, "nothing blocks a drain now")
		return 0, err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NODE\tNAMESPACE\tPOD\tBUDGET\tCAUSE\tSINCE\tADVICE")
	for _, b := range found {
		names, since := "-", "-"
		if len(b.Budgets) > 0 {
			names = strings.Join(b.Budgets, ",")
		}
		if !b.Since.IsZero() {
			since = duration.HumanDuration(time.Since(b.Since))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", b.Pod.Spec.NodeName, b.Pod.Namespace, b.Pod.Name, names, b.Cause, since, b.Advice)
	}
	return len(found), tw.Flush()
}
