// Package archive announces the archival of stale repositories and, once
// the announced date has passed, archives those nobody answered for.
//
// An announcement is an issue in the repository itself, so that its owners
// and watchers see it. Archiving needs a decision by a person: the command
// that does it runs only when someone starts it, and leaves out every
// repository whose announcement got an answer or was closed.
package archive

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	gogithub "github.com/google/go-github/v66/github"

	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
	"github.com/SchwarzDigits/oss-tooling/internal/inventory"
)

// Notice is the time between an announcement and the archival by default.
const Notice = 6 * 7 * 24 * time.Hour

// popularStars marks the repositories whose archival deserves a note in
// the README first, as in the report.
const popularStars = 25

// Title is the title of the announcement for the date.
func Title(date time.Time) string {
	return fmt.Sprintf("%s on %s", gh.ArchivalTitlePrefix, date.Format("2006-01-02"))
}

// Body is the text of the announcement, for a repository as the inventory
// saw it.
func Body(r inventory.Repository, date time.Time) string {
	d := date.Format("2006-01-02")
	var b strings.Builder
	if r.LikelyOwner != "" {
		fmt.Fprintf(&b, "Hi @%s,\n\n", strings.TrimPrefix(r.LikelyOwner, "@"))
	} else {
		b.WriteString("Hi,\n\n")
	}

	kind := "inactive repositories"
	if r.Visibility == "public" {
		kind = "inactive public repositories"
	}
	since := "no commits since " + r.LastActivity().Format("2006-01-02")
	if !r.LatestReleaseAt.IsZero() && r.LatestReleaseAt.Before(r.LastActivity()) {
		since += " and no release since " + r.LatestReleaseAt.Format("2006-01-02")
	}
	fmt.Fprintf(&b, "the Schwarz Digits OSS Committee is cleaning up %s. This repository has had %s, so we plan to **archive it on %s**.\n\n", kind, since, d)

	if r.Visibility == "public" {
		b.WriteString("Archiving keeps the repository public and readable. Clones, links and raw file URLs keep working; it only becomes read-only. It can be unarchived at any time.\n\n")
	} else {
		b.WriteString("Archiving keeps the repository and its history; it only becomes read-only. It can be unarchived at any time.\n\n")
	}

	compliance := ""
	if !r.UsesComplianceWorkflow && r.Visibility == "public" {
		compliance = ", in which case we would also connect it to our central compliance checks"
	}
	if r.Visibility == "public" && r.Stars >= popularStars {
		var open []string
		if r.OpenIssues > 0 {
			open = append(open, plural(r.OpenIssues, "open issue", "open issues"))
		}
		if r.OpenPRs > 0 {
			open = append(open, plural(r.OpenPRs, "open pull request", "open pull requests"))
		}
		with := plural(r.Stars, "star", "stars")
		if len(open) > 0 {
			with += ", " + strings.Join(open, " and ")
		}
		fmt.Fprintf(&b, "With %s, this is one of our more visible repositories. Do you want to (a) keep maintaining it%s, or (b) archive it with a note in the README pointing to alternatives?\n\n", with, compliance)
		fmt.Fprintf(&b, "If you want to keep it active, please comment here before %s. Otherwise we will archive it as planned. Questions are welcome right here in this issue.\n", d)
	} else {
		fmt.Fprintf(&b, "Is it still maintained? If so, please comment here before %s and we will keep it active%s. Otherwise we will archive it as planned. Questions are welcome right here in this issue.\n", d, strings.Replace(compliance, ", in which case we would also", "; we would also", 1))
	}
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ClosingComment is posted on an announcement just before the archival.
const ClosingComment = "Archived as announced, since nobody asked to keep it. The repository stays readable, and an organization owner can unarchive it at any time."

// Outcomes of Due, per repository.
const (
	OutcomeArchived = "archived"
	OutcomeWould    = "would archive"
	OutcomeNotDue   = "not due"
	OutcomeDone     = "already archived"
	OutcomeAnswered = "answered"
	OutcomeNoIssue  = "no announcement"
)

// Result is what Due did, or would do, with one repository.
type Result struct {
	Repo    string
	Outcome string
	Detail  string
	Err     error
}

// Archiver archives repositories whose announced date has passed.
type Archiver struct {
	REST   *gogithub.Client
	DryRun bool
	Now    time.Time
}

// Due goes through the announced repositories of the organization, in
// order of name. A repository is archived only when its date has passed,
// it is not archived yet, its announcement exists and is open, and nobody
// but its author answered it. The announcement is closed with a comment
// first: an archived repository's issues are read-only.
func (a *Archiver) Due(ctx context.Context, org string, announced map[string]time.Time) []Result {
	var names []string
	for full := range announced {
		if o, _, ok := strings.Cut(full, "/"); ok && strings.EqualFold(o, org) {
			names = append(names, full)
		}
	}
	sort.Strings(names)

	var out []Result
	for _, full := range names {
		date := announced[full]
		owner, name, _ := strings.Cut(full, "/")
		res := Result{Repo: full}
		out = append(out, res)
		r := &out[len(out)-1]

		if a.Now.Before(date) {
			r.Outcome, r.Detail = OutcomeNotDue, "until "+date.Format("2006-01-02")
			continue
		}
		repo, _, err := a.REST.Repositories.Get(ctx, owner, name)
		if err != nil {
			r.Err = fmt.Errorf("read repository: %w", err)
			continue
		}
		if repo.GetArchived() {
			r.Outcome, r.Detail = OutcomeDone, "remove it from archive_announced"
			continue
		}
		is, err := gh.FindArchivalIssue(ctx, a.REST, owner, name)
		if err != nil {
			r.Err = fmt.Errorf("read announcement: %w", err)
			continue
		}
		switch {
		case is == nil:
			r.Outcome, r.Detail = OutcomeNoIssue, "no issue titled \""+gh.ArchivalTitlePrefix+" …\""
			continue
		case is.Closed:
			r.Outcome, r.Detail = OutcomeAnswered, "announcement closed: "+is.URL
			continue
		case len(is.Replies) > 0:
			r.Outcome, r.Detail = OutcomeAnswered, "replies from "+strings.Join(is.Replies, ", ")+": "+is.URL
			continue
		}
		if a.DryRun {
			r.Outcome, r.Detail = OutcomeWould, is.URL
			continue
		}
		if err := gh.CloseArchivalIssue(ctx, a.REST, owner, name, is.Number, ClosingComment); err != nil {
			r.Err = fmt.Errorf("close announcement: %w", err)
			continue
		}
		if err := gh.ArchiveRepository(ctx, a.REST, owner, name); err != nil {
			r.Err = fmt.Errorf("archive (announcement already closed, %s): %w", is.URL, err)
			continue
		}
		r.Outcome, r.Detail = OutcomeArchived, is.URL
	}
	return out
}
