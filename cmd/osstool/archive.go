package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/SchwarzDigits/oss-tooling/internal/archive"
	"github.com/SchwarzDigits/oss-tooling/internal/config"
	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
	"github.com/SchwarzDigits/oss-tooling/internal/inventory"
)

func newArchiveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "archive",
		Short: "Announce the archival of stale repositories, and archive them when due",
		Long: `Announce the archival of a stale repository with an issue in it ("announce"),
and, once the announced date has passed, archive the repositories nobody
answered for ("due").`,
	}
	cmd.AddCommand(newArchiveAnnounceCmd(), newArchiveDueCmd())
	return cmd
}

type announceFlags struct {
	repo       string
	snapshot   string
	date       string
	dryRun     bool
	configPath string
}

func newArchiveAnnounceCmd() *cobra.Command {
	var f announceFlags
	cmd := &cobra.Command{
		Use:   "announce",
		Short: "Open the issue that announces a repository's archival",
		Long: `Open an issue in the repository that announces its archival for --date,
six weeks from today by default, addressed to its owner and worded by its
visibility and stars. The facts come from an inventory snapshot.

Prints the line to add to archive_announced in the config. Run it with
your own token: the announcement comes from a person, not from a bot.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, ok := strings.Cut(f.repo, "/")
			if !ok || owner == "" || name == "" {
				return errors.New("--repo needs the form <org>/<repo>")
			}
			date := time.Now().UTC().Add(archive.Notice).Truncate(24 * time.Hour)
			if f.date != "" {
				d, err := time.Parse("2006-01-02", f.date)
				if err != nil {
					return fmt.Errorf("--date: %w", err)
				}
				date = d
			}
			repos, _, err := inventory.LoadSnapshot(f.snapshot)
			if err != nil {
				return fmt.Errorf("load --snapshot: %w", err)
			}
			var repo *inventory.Repository
			for i := range repos {
				if strings.EqualFold(repos[i].FullName, f.repo) {
					repo = &repos[i]
				}
			}
			if repo == nil {
				return fmt.Errorf("%s is not in the snapshot", f.repo)
			}
			if repo.IsArchived {
				return fmt.Errorf("%s is archived already", repo.FullName)
			}
			cfg := config.LoadInventoryOrEmpty(f.configPath, slog.Default())
			if reason, kept := cfg.Keep[repo.FullName]; kept {
				return fmt.Errorf("%s is kept on purpose: %s", repo.FullName, reason)
			}

			title, body := archive.Title(date), archive.Body(*repo, date)
			out := cmd.OutOrStdout()
			if f.dryRun {
				fmt.Fprintf(out, "Title: %s\n\n%s\n", title, body)
				return nil
			}
			token := os.Getenv("GITHUB_TOKEN")
			if token == "" {
				return errors.New("GITHUB_TOKEN is required")
			}
			ctx := cmd.Context()
			clients, err := gh.NewClients(ctx, token, slog.Default())
			if err != nil {
				return fmt.Errorf("github clients: %w", err)
			}
			if is, err := gh.FindArchivalIssue(ctx, clients.REST, owner, name); err != nil {
				return fmt.Errorf("look for an earlier announcement: %w", err)
			} else if is != nil && !is.Closed {
				return fmt.Errorf("%s has an open announcement already: %s", repo.FullName, is.URL)
			}
			url, err := gh.CreateIssue(ctx, clients.REST, owner, name, title, body)
			if err != nil {
				return fmt.Errorf("open the announcement: %w", err)
			}
			number := url[strings.LastIndex(url, "/")+1:]
			fmt.Fprintf(out, "announced: %s\n\nAdd to archive_announced in %s:\n  %s: %s # %s#%s\n",
				url, f.configPath, repo.FullName, date.Format("2006-01-02"), repo.FullName, number)
			return nil
		},
	}
	cmd.Flags().StringVar(&f.repo, "repo", "", "repository to announce, <org>/<repo> (required)")
	cmd.Flags().StringVar(&f.snapshot, "snapshot", "./output/latest", "inventory snapshot (file or directory) with the repository")
	cmd.Flags().StringVar(&f.date, "date", "", "archival date, YYYY-MM-DD (default: six weeks from today)")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "print the announcement instead of opening it")
	cmd.Flags().StringVar(&f.configPath, "config", "config/inventory.yml", "path to inventory YAML config (keep list)")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}

type dueFlags struct {
	orgs       []string
	dryRun     bool
	configPath string
}

func newArchiveDueCmd() *cobra.Command {
	var f dueFlags
	cmd := &cobra.Command{
		Use:   "due",
		Short: "Archive the announced repositories whose date has passed and nobody answered for",
		Long: `Go through archive_announced in the config and archive each repository
whose date has passed, provided its announcement is open and nobody but
its author answered it. The announcement gets a closing comment and is
closed first, since an archived repository's issues are read-only.

Repositories whose announcement got an answer, or was closed, are left
for a person to decide. Running this command is the approval: it is not
meant to run on a schedule.

Requires GITHUB_TOKEN with the repository permissions "Administration:
write" and "Issues: write"; --dry-run needs read access only.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv("GITHUB_TOKEN")
			if token == "" {
				return errors.New("GITHUB_TOKEN is required")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cfg := config.LoadInventoryOrEmpty(f.configPath, slog.Default())
			orgs := f.orgs
			if len(orgs) == 0 {
				orgs = cfg.Orgs
			}
			clients, err := gh.NewClients(ctx, token, slog.Default())
			if err != nil {
				return fmt.Errorf("github clients: %w", err)
			}
			a := &archive.Archiver{REST: clients.REST, DryRun: f.dryRun, Now: time.Now().UTC()}
			out := cmd.OutOrStdout()
			counts := map[string]int{}
			failed := 0
			for _, org := range orgs {
				for _, r := range a.Due(ctx, org, cfg.ArchiveAnnounced) {
					if r.Err != nil {
						fmt.Fprintf(out, "%-17s %s: %v\n", "failed", r.Repo, r.Err)
						failed++
						continue
					}
					fmt.Fprintf(out, "%-17s %s (%s)\n", r.Outcome, r.Repo, r.Detail)
					counts[r.Outcome]++
				}
			}
			fmt.Fprintf(out, "archive due complete: archived=%d would_archive=%d answered=%d no_announcement=%d already_archived=%d not_due=%d failed=%d dry_run=%t\n",
				counts[archive.OutcomeArchived], counts[archive.OutcomeWould], counts[archive.OutcomeAnswered],
				counts[archive.OutcomeNoIssue], counts[archive.OutcomeDone], counts[archive.OutcomeNotDue], failed, f.dryRun)
			if failed > 0 {
				return fmt.Errorf("%d failed", failed)
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&f.orgs, "orgs", nil, "comma-separated GitHub organizations (overrides config)")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "report what would be archived, change nothing")
	cmd.Flags().StringVar(&f.configPath, "config", "config/inventory.yml", "path to inventory YAML config (archive_announced)")
	return cmd
}
