// Package cli is the undrain command tree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/quenchworks/undrain/src/internal/check"
	"github.com/quenchworks/undrain/src/internal/operator"
)

// Version is stamped at build time with -ldflags "-X github.com/quenchworks/undrain/src/internal/cli.Version=...".
var Version = "dev"

// Execute runs the command tree and returns the process exit code: 0 ok, 1 runtime error, 2 usage, 3 a drain is blocked.
func Execute(ctx context.Context) int {
	root := &cobra.Command{
		Use:           "undrain",
		Short:         "Find what would block a Kubernetes node drain, and why",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			lvl, _ := cmd.Flags().GetString("log-level")
			var l slog.Level
			if err := l.UnmarshalText([]byte(lvl)); err != nil {
				return usageError{fmt.Errorf("--log-level: %w", err)}
			}
			slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: l})))
			return nil
		},
	}
	root.PersistentFlags().String("log-level", env("LOG_LEVEL", "info"), "debug, info, warn or error")
	root.AddCommand(checkCmd(), operatorCmd(), &cobra.Command{
		Use: "version", Short: "Print the version", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) { fmt.Fprintln(cmd.OutOrStdout(), Version) },
	})
	if err := root.ExecuteContext(ctx); err != nil {
		if errors.Is(err, errBlocked) {
			return 3
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		if _, ok := err.(usageError); ok {
			return 2
		}
		return 1
	}
	return 0
}

type usageError struct{ error }

// errBlocked makes `undrain check` exit 3, so a script can stop before it drains.
var errBlocked = errors.New("blocked")

func checkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check [node...]",
		Short: "List every pod that would hold up a drain of the nodes, with the cause; no install needed",
		Long: "check reads the cluster's pods and PodDisruptionBudgets, and prints every pod that a drain of its node\n" +
			"could not evict now: the budget, why, and what would help. It changes nothing and evicts nothing.\n" +
			"With no node it checks all of them. It needs list on pods and poddisruptionbudgets, and get on nodes\n" +
			"when you name one. Exit code: 0 nothing blocks, 3 something does, 1 it could not tell.",
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, err := restConfig()
			if err != nil {
				return err
			}
			kube, err := kubernetes.NewForConfig(rc)
			if err != nil {
				return err
			}
			n, err := check.Run(cmd.Context(), kube, args, cmd.OutOrStdout())
			if err == nil && n > 0 {
				return errBlocked
			}
			return err
		},
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// restConfig uses the in-cluster service account, or KUBECONFIG / ~/.kube/config outside a cluster.
func restConfig() (*rest.Config, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), nil).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("kubernetes config: %w", err)
		}
	}
	cfg.UserAgent = "undrain/" + Version
	return cfg, nil
}

func operatorCmd() *cobra.Command {
	var cfg operator.Config
	cmd := &cobra.Command{
		Use:   "operator",
		Short: "Keep a DrainReport per PodDisruptionBudget that holds up drains",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cfg.Interval <= 0 {
				return usageError{fmt.Errorf("--interval must be positive, got %s", cfg.Interval)}
			}
			rc, err := restConfig()
			if err != nil {
				return err
			}
			kube, err := kubernetes.NewForConfig(rc)
			if err != nil {
				return err
			}
			dyn, err := dynamic.NewForConfig(rc)
			if err != nil {
				return err
			}
			slog.Info("operator starting", "version", Version, "interval", cfg.Interval, "fix", cfg.Fix)
			return operator.Run(cmd.Context(), cfg, kube, dyn)
		},
	}
	cmd.Flags().DurationVar(&cfg.Interval, "interval", 30*time.Second, "how often to read pods and budgets")
	cmd.Flags().DurationVar(&cfg.After, "after", 5*time.Minute, "how long pods may be unhealthy before it is reported")
	cmd.Flags().BoolVar(&cfg.Fix, "fix", true, "patch budgets annotated allow-unhealthy=true; false only proposes")
	return cmd
}
