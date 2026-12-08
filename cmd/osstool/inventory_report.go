package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SchwarzDigits/oss-tooling/internal/config"
	"github.com/SchwarzDigits/oss-tooling/internal/inventory"
)

type reportFlags struct {
	input      string
	output     string
	diffFrom   string
	configPath string
	archiveURL string
	licenses   string
}

func newInventoryReportCmd() *cobra.Command {
	var f reportFlags
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Generate a Markdown summary from previously collected per-org JSON files",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := config.LoadInventoryOrEmpty(f.configPath, slog.Default())
			opts := inventory.ReportOptions{
				DiffFrom:         f.diffFrom,
				Keep:             cfg.Keep,
				Announced:        cfg.ArchiveAnnounced,
				LicensesApproved: cfg.LicensesApproved,
				ProtectionExempt: cfg.ProtectionExempt,
				ArchiveURL:       strings.TrimRight(f.archiveURL, "/"),
			}
			if f.licenses != "" {
				classes, err := inventory.LoadLicenseClassifications(f.licenses)
				if err != nil {
					return fmt.Errorf("license classifications: %w", err)
				}
				opts.Licenses = classes
			}
			if err := inventory.GenerateReport(f.input, f.output, opts); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "report written: %s\n", f.output)
			return nil
		},
	}

	cmd.Flags().StringVar(&f.input, "input", "./output/latest", "directory containing per-org JSON files")
	cmd.Flags().StringVar(&f.output, "output", "./output/summary.md", "path to write the Markdown report")
	cmd.Flags().StringVar(&f.diffFrom, "diff-from", "",
		"optional: previous snapshot (file or directory) to diff against — adds what changed since then")
	cmd.Flags().StringVar(&f.configPath, "config", "config/inventory.yml",
		"path to inventory YAML config (keep list, announced archivals, approved licenses); missing file is logged and ignored")
	cmd.Flags().StringVar(&f.licenses, "license-classifications", "",
		"optional: ORT license classifications file (license-classifications.yml of oss-compliance) — checks each own public repo's license against it")
	cmd.Flags().StringVar(&f.archiveURL, "archive-url", "",
		"optional: web address of the published reports and snapshots, e.g. https://github.com/schwarzdigits-ospo/oss-inventory/blob/main — adds links to the previous report and the data")
	return cmd
}
