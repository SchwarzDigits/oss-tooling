package inventory

import (
	"context"
	"log/slog"

	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
)

// enrichRepo runs the per-repo REST work that GraphQL doesn't cover.
//
// Each helper is fail-soft: errors are logged at WARN and the corresponding
// fields are left zero-valued. The Go error return is reserved for ctx
// cancellation, which the surrounding worker pool propagates upward.
func enrichRepo(ctx context.Context, c *gh.Clients, r *Repository, announced bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// An archived repository is read-only and only counted; its branch
	// rules, checks and owners no longer matter.
	if r.IsArchived {
		return nil
	}

	res := gh.GetDefaultBranchProtection(ctx, c.REST, r.Org, r.Name, r.DefaultBranch)
	r.DefaultBranchProtected = res.Protected
	r.BranchProtectionSource = res.Source
	r.BranchProtectionError = res.ErrMessage

	logger := slog.Default()

	if announced {
		is, err := gh.FindArchivalIssue(ctx, c.REST, r.Org, r.Name)
		if err != nil {
			logger.Log(ctx, warnLevel(r), "archival issue lookup failed", "repo", r.FullName, "err", err)
		} else if is != nil {
			r.ArchivalIssue = &ArchivalIssue{URL: is.URL, Closed: is.Closed, Replies: is.Replies}
		}
	}

	if r.UsesComplianceWorkflow {
		checks, err := gh.GetComplianceCheckStatuses(ctx, c.REST, r.Org, r.Name, r.ComplianceWorkflowFile)
		if err != nil {
			logger.Log(ctx, warnLevel(r), "compliance check status lookup failed", "repo", r.FullName, "err", err)
		} else if checks != nil {
			r.ComplianceChecks = &ComplianceChecks{
				SecretsVuln: toModelCheck(checks.SecretsVuln),
				License:     toModelCheck(checks.License),
			}
		}
	}

	owners, err := gh.GetCodeOwners(ctx, c.REST, r.Org, r.Name, r.DefaultBranch)
	if err != nil {
		logger.Log(ctx, warnLevel(r), "codeowners lookup failed", "repo", r.FullName, "err", err)
	}
	if len(owners) > 0 {
		r.LikelyOwner = owners[0]
		r.LikelyOwnerSource = "codeowners"
		return nil
	}

	login, err := gh.GetTopCommitter(ctx, c.REST, r.Org, r.Name, r.DefaultBranch)
	if err != nil {
		logger.Log(ctx, warnLevel(r), "top committer lookup failed", "repo", r.FullName, "err", err)
	}
	if login != "" {
		r.LikelyOwner = login
		r.LikelyOwnerSource = "top_committer_recent"
	}
	return nil
}

// warnLevel is the level for a failed lookup on r. The names of private
// repositories must not appear in a log that may be public, a run in a
// public repository or a local one shared for help: their warnings go to
// the debug level, which is not printed by default.
func warnLevel(r *Repository) slog.Level {
	if r.Visibility == "public" {
		return slog.LevelWarn
	}
	return slog.LevelDebug
}
