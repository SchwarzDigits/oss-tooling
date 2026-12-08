package main

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/SchwarzDigits/oss-tooling/internal/config"
	"github.com/SchwarzDigits/oss-tooling/internal/inventory"
)

type alertsFlags struct {
	from       string
	to         string
	configPath string
	licenses   string
}

func newInventoryPublicAlertsCmd() *cobra.Command {
	var f alertsFlags
	cmd := &cobra.Command{
		Use:   "public-alerts",
		Short: "List the repositories that became public, as issues to open",
		Long: `Compare two snapshots and print, as a JSON array, one issue per repository
that is public in --to and was not in --from: added as public, or made
public. Forks and archived repositories are left out. Each entry has the
repository, the issue title and a Markdown body with what the inventory
knows about it and a checklist.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			fromRepos, fromDate, err := inventory.LoadSnapshot(f.from)
			if err != nil {
				return fmt.Errorf("load --from: %w", err)
			}
			toRepos, toDate, err := inventory.LoadSnapshot(f.to)
			if err != nil {
				return fmt.Errorf("load --to: %w", err)
			}
			cfg := config.LoadInventoryOrEmpty(f.configPath, slog.Default())
			opts := inventory.ReportOptions{LicensesApproved: cfg.LicensesApproved, ProtectionExempt: cfg.ProtectionExempt}
			if f.licenses != "" {
				classes, err := inventory.LoadLicenseClassifications(f.licenses)
				if err != nil {
					return fmt.Errorf("license classifications: %w", err)
				}
				opts.Licenses = classes
			}
			alerts := inventory.PublicAlerts(fromRepos, toRepos, fromDate, toDate, opts)
			if alerts == nil {
				alerts = []inventory.PublicAlert{}
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(alerts)
		},
	}
	cmd.Flags().StringVar(&f.from, "from", "", "previous snapshot (file or directory) (required)")
	cmd.Flags().StringVar(&f.to, "to", "", "newer snapshot (file or directory) (required)")
	cmd.Flags().StringVar(&f.configPath, "config", "config/inventory.yml",
		"path to inventory YAML config (approved licenses, protection exemptions); missing file is logged and ignored")
	cmd.Flags().StringVar(&f.licenses, "license-classifications", "",
		"optional: ORT license classifications file — judges each repo's license")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}
