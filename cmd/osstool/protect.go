package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/SchwarzDigits/oss-tooling/internal/config"
	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
	"github.com/SchwarzDigits/oss-tooling/internal/protect"
)

type protectFlags struct {
	orgs       []string
	dryRun     bool
	configPath string
}

func newProtectCmd() *cobra.Command {
	var f protectFlags
	cmd := &cobra.Command{
		Use:   "protect",
		Short: "Block force pushes to and deletion of the default branch of every public repository",
		Long: `Give every public repository of the organizations that is neither archived
nor a fork a repository ruleset named "` + protect.RulesetName + `": it blocks force pushes
to the default branch and its deletion, and nothing else.

Repositories without it get it. Where an owner disabled it, it applies again;
where an owner removed one of its two rules, the rule is added back. Rules
an owner added to it, and every other ruleset or branch protection rule,
stay as they are. Repositories listed under "protection_exempt" in the
config are left alone.

Orgs are read from --orgs, or from the config at --config.

Requires the GITHUB_TOKEN environment variable, with the repository
permission "Administration: write"; --dry-run needs read access only.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv("GITHUB_TOKEN")
			if token == "" {
				return errors.New("GITHUB_TOKEN is required")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			logger := slog.Default()
			cfg := config.LoadInventoryOrEmpty(f.configPath, logger)
			orgs := f.orgs
			if len(orgs) == 0 {
				orgs = cfg.Orgs
			}
			if len(orgs) == 0 {
				return errors.New("no orgs: pass --orgs or list orgs in " + f.configPath)
			}

			clients, err := gh.NewClients(ctx, token, logger)
			if err != nil {
				return fmt.Errorf("github clients: %w", err)
			}
			p := &protect.Protector{REST: clients.REST, Exempt: cfg.ProtectionExempt, DryRun: f.dryRun}

			out := cmd.OutOrStdout()
			verb := map[string]string{
				protect.ActionCreate:   "created",
				protect.ActionEnable:   "enabled again",
				protect.ActionComplete: "rules added back",
			}
			if f.dryRun {
				verb = map[string]string{
					protect.ActionCreate:   "would create",
					protect.ActionEnable:   "would enable again",
					protect.ActionComplete: "would add rules back",
				}
			}
			var changed, inPlace, exempt, failed int
			for _, org := range orgs {
				results, err := p.Org(ctx, org)
				if err != nil {
					fmt.Fprintf(out, "%s: %v\n", org, err)
					failed++
					continue
				}
				for _, r := range results {
					switch {
					case r.Err != nil:
						fmt.Fprintf(out, "%-22s %s: %v\n", "failed", r.Repo, r.Err)
						failed++
					case r.Action == protect.ActionExempt:
						fmt.Fprintf(out, "%-22s %s (%s)\n", "exempt", r.Repo, cfg.ProtectionExempt[r.Repo])
						exempt++
					case r.Action == protect.ActionNone:
						inPlace++
					default:
						fmt.Fprintf(out, "%-22s %s\n", verb[r.Action], r.Repo)
						changed++
					}
				}
			}
			fmt.Fprintf(out, "protect complete: changed=%d in_place=%d exempt=%d failed=%d dry_run=%t\n",
				changed, inPlace, exempt, failed, f.dryRun)
			if failed > 0 {
				return fmt.Errorf("%d failed", failed)
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&f.orgs, "orgs", nil, "comma-separated GitHub organizations (overrides config)")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "report what would change, change nothing")
	cmd.Flags().StringVar(&f.configPath, "config", "config/inventory.yml",
		"path to inventory YAML config (orgs, protection_exempt); missing file is logged and ignored")
	return cmd
}
