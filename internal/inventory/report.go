package inventory

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"
)

//go:embed report.tmpl
var reportTemplate string

// licenseCheckMaxAge is how old the latest license check may be before it
// counts as a problem: the weekly schedule has stopped. The compliance
// alert in the inventory workflow uses the same limit.
const licenseCheckMaxAge = 10 * 24 * time.Hour

// listLimit is how many repositories a to-do or change line names before
// it says "and N more".
const listLimit = 8

// ReportOptions holds the optional inputs of GenerateReport.
type ReportOptions struct {
	// DiffFrom is a previous snapshot (file or directory). When set, the
	// report says what changed since then.
	DiffFrom string
	// Keep maps "<org>/<repo>" to the reason a stale repository stays
	// unarchived. Those repositories leave the archive candidates and are
	// listed with their reason instead.
	Keep map[string]string
	// Announced maps "<org>/<repo>" to the date its archival was announced
	// for. Until then it is no to-do; after that, archiving it is.
	Announced map[string]time.Time
	// Licenses classifies licenses, as for the dependencies. When set, the
	// report checks each own public repo's license against it: permissive
	// and public-domain licenses are fine, anything else needs an entry in
	// LicensesApproved.
	Licenses LicenseClassifications
	// LicensesApproved maps "<org>/<repo>" to the license ID approved for
	// it, as GitHub reports it.
	LicensesApproved map[string]string
	// ArchiveURL is the web address of the repository the reports and
	// snapshots are published to, e.g.
	// "https://github.com/schwarzdigits-ospo/oss-inventory/blob/main". When set,
	// the report links the previous report and its own data.
	ArchiveURL string
	// ProtectionExempt maps "<org>/<repo>" to the reason its default branch
	// goes without the baseline ruleset of `osstool protect`. An unprotected
	// default branch is no to-do there.
	ProtectionExempt map[string]string
}

// reportData is the model the template renders. Most cells are pre-rendered
// Markdown, so that the template only has to lay them out.
type reportData struct {
	Title   string
	Summary string
	Links   string

	Todos []todo

	StatusOrgs []string
	StatusRows []statusRow

	HasDiff       bool
	DiffSince     string
	ChangeBullets []string
	DiffMarkdown  string

	ChecksSummary string
	ChecksOpen    bool
	Checks        []complianceRow

	Onboard     []onboardRow
	OnboardMore []onboardRow
	OnboardNote string

	ArchiveCandidates []archiveRow
	Kept              []keptRow
	// GoingStale lists repositories that turn stale within three months.
	GoingStale string

	Inventory      []inventoryRow
	InventoryTotal inventoryRow
	LanguagesLine  string
	StarsLine      string

	GeneratedAt string
}

// todo is one entry of the "To do" list: something a person has to decide
// or change.
type todo struct {
	Icon   string
	Title  string
	Detail string // Markdown, usually a list of repository links; optional
	Action string // Markdown, the next step
}

type statusRow struct {
	Name  string
	Cells []string // one per organization, in StatusOrgs order
	Total string
}

type complianceRow struct {
	Repo            string // Markdown link
	SecretsVulnCell string
	LicenseCell     string

	// Sort keys (not rendered).
	fullName           string
	needsAttention     bool
	licenseCompletedAt time.Time
}

type onboardRow struct {
	Repo     string // Markdown link
	Stars    int
	Activity string
	Owner    string
}

type archiveRow struct {
	Repo       string // Markdown link, with a lock for private repositories
	Activity   string
	Stars      int
	Suggestion string

	lastActivity time.Time
}

type keptRow struct {
	Repo   string // Markdown link
	Reason string
}

type inventoryRow struct {
	Name      string
	Active    int
	Stale     int
	Archived  int
	Total     int
	OwnPublic int
	Private   int
	Forks     int
}

// GenerateReport reads OrgInventory JSON files from inputDir and writes a
// Markdown summary to outputPath (atomic tmp+rename). Files that fail to
// parse are skipped with a warning log.
func GenerateReport(inputDir, outputPath string, opts ReportOptions) error {
	logger := slog.Default()

	matches, err := filepath.Glob(filepath.Join(inputDir, "*.json"))
	if err != nil {
		return fmt.Errorf("glob %q: %w", inputDir, err)
	}
	sort.Strings(matches)

	var repos []Repository
	var orgs []string
	seen := map[string]bool{}
	for _, path := range matches {
		body, err := os.ReadFile(path)
		if err != nil {
			logger.Warn("skipping unreadable file", "path", path, "err", err)
			continue
		}
		var inv OrgInventory
		if err := json.Unmarshal(body, &inv); err != nil {
			logger.Warn("skipping invalid JSON", "path", path, "err", err)
			continue
		}
		if seen[inv.Org] {
			logger.Warn("duplicate org file", "org", inv.Org, "path", path)
		} else {
			seen[inv.Org] = true
			orgs = append(orgs, inv.Org)
		}
		repos = append(repos, inv.Repositories...)
	}

	var diff *Diff
	if opts.DiffFrom != "" {
		fromRepos, fromDate, err := LoadSnapshot(opts.DiffFrom)
		if err != nil {
			logger.Warn("diff-from snapshot unreadable, omitting changes", "path", opts.DiffFrom, "err", err)
		} else {
			d := ComputeDiff(fromRepos, repos, fromDate, snapshotDate(repos))
			diff = &d
		}
	}

	data := buildReport(repos, orgs, diff, opts, time.Now().UTC())

	tmpl, err := template.New("report").Funcs(template.FuncMap{
		"inc": func(i int) int { return i + 1 },
	}).Parse(reportTemplate)
	if err != nil {
		return fmt.Errorf("parse template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("render template: %w", err)
	}

	dir := filepath.Dir(outputPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %q: %w", dir, err)
		}
	}
	return atomicWrite(filepath.Dir(outputPath), outputPath, buf.Bytes())
}

// buildReport turns the repositories of one snapshot, and optionally the
// diff to an older one, into the template model. Ages and the stale cutoff
// are measured from the time the snapshot was collected, so that a report
// on an older snapshot shows the state of that day.
func buildReport(repos []Repository, orgs []string, diff *Diff, opts ReportOptions, generated time.Time) reportData {
	now := snapshotDate(repos)
	if now.IsZero() {
		now = generated
	}
	staleCutoff := now.Add(-staleAfter)
	names := newNamer(repos)
	for _, r := range repos {
		if !contains(orgs, r.Org) {
			orgs = append(orgs, r.Org)
		}
	}

	data := reportData{
		Title:       "OSS inventory · " + now.Format("2 Jan 2006"),
		GeneratedAt: generated.Format("2006-01-02 15:04 UTC"),
		StatusOrgs:  orgs,
	}

	// The repositories the program is about: own public ones, not
	// archived, with activity in the last year.
	var scoped []Repository
	for _, r := range repos {
		if ownPublic(r) && repoStatus(r, staleCutoff) == "active" {
			scoped = append(scoped, r)
		}
	}

	data.StatusRows = statusRows(repos, scoped, orgs, opts, now)
	data.Todos = todos(repos, scoped, orgs, diff, opts, names, now, staleCutoff)
	checks := complianceRows(repos, names, now)
	data.Checks = checks
	data.ChecksSummary, data.ChecksOpen = checksSummary(repos, checks, now)
	data.Onboard, data.OnboardMore, data.OnboardNote = onboardRows(repos, scoped, now)
	data.ArchiveCandidates, data.Kept = archiveRows(repos, opts, now, staleCutoff)
	data.GoingStale = goingStale(repos, opts, names, now)
	data.Inventory, data.InventoryTotal = inventoryRows(repos, orgs, staleCutoff)
	data.LanguagesLine, data.StarsLine = statsLines(repos, names)

	if diff != nil {
		data.HasDiff = true
		data.DiffSince = diff.FromDate.Format("2 Jan")
		data.ChangeBullets = changeBullets(*diff, names)
		data.DiffMarkdown = strings.TrimRight(stripDiffHeader(RenderDiffMarkdown(*diff)), "\n")
	}

	// Header: the whole situation in one line, plus where to look further.
	summary := []string{fmt.Sprintf("**%s**", plural(len(data.Todos), "thing to do", "things to do"))}
	if len(data.Todos) == 0 {
		summary[0] = "**Nothing to do**"
	}
	if diff != nil {
		summary = append(summary, plural(len(diff.NewlyPublic()), "new public repo", "new public repos"))
	}
	summary = append(summary, checksHeadline(checks))
	data.Summary = strings.Join(summary, " · ")

	var links []string
	if diff != nil && !diff.FromDate.IsZero() {
		since := "Compared with " + diff.FromDate.Format("2 Jan 2006")
		if opts.ArchiveURL != "" {
			since += fmt.Sprintf(" · [previous report](%s/reports/%s-summary.md)", opts.ArchiveURL, diff.FromDate.Format("2006-01-02"))
		}
		links = append(links, since)
	}
	if opts.ArchiveURL != "" {
		links = append(links, fmt.Sprintf("[data](%s/data/%s)", opts.ArchiveURL, now.Format("2006-01-02")))
	}
	data.Links = strings.Join(links, " · ")

	return data
}

// statusRows renders the status table: one row per measure, one column per
// organization, over the active own public repositories.
func statusRows(repos, scoped []Repository, orgs []string, opts ReportOptions, now time.Time) []statusRow {
	license := struct {
		name string
		ok   func(Repository) bool
	}{"LICENSE", func(r Repository) bool { return r.HasLicense }}
	if opts.Licenses != nil {
		license.name = "Allowed LICENSE"
		license.ok = func(r Repository) bool { return licenseVerdict(r, opts.Licenses, opts.LicensesApproved) == licenseOK }
	}
	measures := []struct {
		name string
		ok   func(Repository) bool
	}{
		{"Compliance workflow", func(r Repository) bool { return r.UsesComplianceWorkflow }},
		license,
		{"Security policy", func(r Repository) bool { return r.HasSecurity }},
		{"Protected default branch", func(r Repository) bool { return r.DefaultBranchProtected }},
	}
	var rows []statusRow
	for _, m := range measures {
		rows = append(rows, ratioRow(m.name, scoped, orgs, func(Repository) bool { return true }, m.ok))
	}
	// The checks run in every repository with the workflow, private ones
	// included.
	return append(rows, ratioRow("Compliance checks green", repos, orgs,
		func(r Repository) bool { return r.UsesComplianceWorkflow && !r.IsArchived },
		func(r Repository) bool { return len(checkProblems(r, now)) == 0 }))
}

// ratioRow counts, per organization, how many of the repositories that
// count also pass.
func ratioRow(name string, repos []Repository, orgs []string, counts, ok func(Repository) bool) statusRow {
	row := statusRow{Name: name}
	var n, total int
	for _, org := range orgs {
		var on, ot int
		for _, r := range repos {
			if r.Org != org || !counts(r) {
				continue
			}
			ot++
			if ok(r) {
				on++
			}
		}
		row.Cells = append(row.Cells, ratioCell(on, ot))
		n += on
		total += ot
	}
	row.Total = "–"
	if total > 0 {
		row.Total = fmt.Sprintf("%d / %d", n, total)
	}
	return row
}

// ratioCell renders "n / total" with a traffic light: all, some, or
// hardly any (under a quarter).
func ratioCell(n, total int) string {
	switch {
	case total == 0:
		return "–"
	case n == total:
		return fmt.Sprintf("✅ %d / %d", n, total)
	case n*4 < total:
		return fmt.Sprintf("🔴 %d / %d", n, total)
	default:
		return fmt.Sprintf("🟡 %d / %d", n, total)
	}
}

// todos derives the "To do" list, most urgent first. Each entry is
// something a person has to decide or change; an empty list means there
// is nothing to do.
func todos(repos, scoped []Repository, orgs []string, diff *Diff, opts ReportOptions, names namer, now, staleCutoff time.Time) []todo {
	var out []todo

	// Compliance checks that failed, never ran or stopped running.
	var broken []string
	for _, r := range sortedByName(repos) {
		if !r.UsesComplianceWorkflow || r.IsArchived {
			continue
		}
		if p := checkProblems(r, now); len(p) > 0 {
			broken = append(broken, fmt.Sprintf("%s (%s)", names.link(r), strings.Join(p, ", ")))
		}
	}
	if len(broken) > 0 {
		out = append(out, todo{
			Icon:   "❌",
			Title:  plural(len(broken), "repo with compliance checks that need attention", "repos with compliance checks that need attention"),
			Detail: strings.Join(broken, ", "),
			Action: "Open the run and fix the finding or the workflow.",
		})
	}

	// Repositories that became public: nobody has reviewed them yet.
	if diff != nil {
		byName := map[string]Repository{}
		for _, r := range repos {
			byName[r.FullName] = r
		}
		var opened []Repository
		for _, n := range diff.NewlyPublic() {
			if r, ok := byName[n]; ok {
				opened = append(opened, r)
			}
		}
		if len(opened) > 0 {
			out = append(out, todo{
				Icon:   "🆕",
				Title:  plural(len(opened), "repo became public", "repos became public"),
				Detail: names.links(opened),
				Action: "Check what they publish. They need a LICENSE, a security policy and the compliance workflow.",
			})
		}
	}

	// Public repositories without a LICENSE, forks included.
	var unlicensed []Repository
	for _, r := range sortedByName(repos) {
		if r.Visibility == "public" && !r.IsArchived && !r.HasLicense {
			unlicensed = append(unlicensed, r)
		}
	}
	if len(unlicensed) > 0 {
		out = append(out, todo{
			Icon:   "⚖️",
			Title:  plural(len(unlicensed), "public repo without a LICENSE", "public repos without a LICENSE"),
			Detail: names.links(unlicensed),
			Action: "Add a LICENSE, or archive the repo.",
		})
	}

	// Own public repositories whose license is not allowed as is.
	if opts.Licenses != nil {
		var forbidden, unapproved, unrecognized []string
		for _, r := range sortedByName(repos) {
			if !ownPublic(r) || r.IsArchived {
				continue
			}
			entry := fmt.Sprintf("%s (%s)", names.link(r), r.LicenseSPDXID)
			if was := opts.LicensesApproved[r.FullName]; was != "" && was != r.LicenseSPDXID {
				entry = fmt.Sprintf("%s (%s, approved was %s)", names.link(r), r.LicenseSPDXID, was)
			}
			switch licenseVerdict(r, opts.Licenses, opts.LicensesApproved) {
			case licenseForbidden:
				forbidden = append(forbidden, entry)
			case licenseNeedApproval:
				unapproved = append(unapproved, entry)
			case licenseUnrecognized:
				unrecognized = append(unrecognized, names.link(r))
			}
		}
		if len(forbidden) > 0 {
			out = append(out, todo{
				Icon:   "⛔",
				Title:  plural(len(forbidden), "repo with a forbidden license", "repos with a forbidden license"),
				Detail: strings.Join(forbidden, ", "),
				Action: "Change the license.",
			})
		}
		if len(unapproved) > 0 {
			out = append(out, todo{
				Icon:   "⚖️",
				Title:  plural(len(unapproved), "repo with a license that needs approval", "repos with a license that needs approval"),
				Detail: strings.Join(unapproved, ", "),
				Action: "Only permissive and public-domain licenses need no approval. Record the approval in `licenses_approved` in `config/inventory.yml`, or change the license.",
			})
		}
		if len(unrecognized) > 0 {
			out = append(out, todo{
				Icon:   "❓",
				Title:  plural(len(unrecognized), "repo whose license GitHub does not recognize", "repos whose license GitHub does not recognize"),
				Detail: strings.Join(unrecognized, ", "),
				Action: "Check the LICENSE file: GitHub recognizes unmodified license texts only. Fix it, or approve it as `NOASSERTION` in `licenses_approved`.",
			})
		}
	}

	// Branch protection and security policy, per organization.
	for _, org := range orgs {
		var unprotected []Repository
		for _, r := range sortedByName(scoped) {
			if _, exempt := opts.ProtectionExempt[r.FullName]; r.Org == org && !r.DefaultBranchProtected && !exempt {
				unprotected = append(unprotected, r)
			}
		}
		if len(unprotected) > 0 {
			out = append(out, todo{
				Icon:   "🔓",
				Title:  fmt.Sprintf("%s (%s)", plural(len(unprotected), "repo without a protected default branch", "repos without a protected default branch"), org),
				Detail: names.links(unprotected),
				Action: "The nightly protect run in oss-inventory adds the baseline ruleset to every public repo. If a repo stays here, check that run, or exempt the repo in `protection_exempt`.",
			})
		}
	}
	for _, org := range orgs {
		var noPolicy []Repository
		for _, r := range sortedByName(scoped) {
			if r.Org == org && !r.HasSecurity {
				noPolicy = append(noPolicy, r)
			}
		}
		if len(noPolicy) == 0 {
			continue
		}
		// A repository without a policy means the organization has no
		// public default one: it would have been inherited.
		t := todo{
			Icon:   "📄",
			Title:  fmt.Sprintf("%s (%s)", plural(len(noPolicy), "repo without a security policy", "repos without a security policy"), org),
			Action: fmt.Sprintf("One `SECURITY.md` in [%[1]s/.github](https://github.com/%[1]s/.github) covers all of them.", org),
		}
		if len(noPolicy) <= listLimit {
			t.Detail = names.links(noPolicy)
		}
		out = append(out, t)
	}

	// Announced archivals: answered, due, or done.
	var answered, due, done []Repository
	for _, r := range sortedByName(repos) {
		d, ok := opts.Announced[r.FullName]
		switch {
		case !ok:
		case r.IsArchived:
			done = append(done, r)
		case announcementAnswered(r):
			answered = append(answered, r)
		case !now.Before(d):
			due = append(due, r)
		}
	}
	if len(answered) > 0 {
		var items []string
		for _, r := range answered {
			items = append(items, fmt.Sprintf("%s ([%s](%s))", names.link(r), answerNote(r), r.ArchivalIssue.URL))
		}
		out = append(out, todo{
			Icon:   "💬",
			Title:  plural(len(answered), "archival announcement got an answer", "archival announcements got an answer"),
			Detail: strings.Join(items, ", "),
			Action: "Read it. If the repo stays, move it from `archive_announced` to `keep` in `config/inventory.yml`; otherwise reply, and it is archived as planned.",
		})
	}
	if len(due) > 0 {
		out = append(out, todo{
			Icon:   "🗄️",
			Title:  "Archive now: " + plural(len(due), "repo past its announced date", "repos past their announced date"),
			Detail: names.links(due),
			Action: "Run the workflow *Archive due repos* in oss-inventory: it closes the announcements and archives the repos nobody answered for.",
		})
	}
	if len(done) > 0 {
		out = append(out, todo{
			Icon:   "🧹",
			Title:  plural(len(done), "archived repo still in `archive_announced`", "archived repos still in `archive_announced`"),
			Detail: names.links(done),
			Action: "Remove them from `archive_announced` in `config/inventory.yml`.",
		})
	}

	// Stale repositories nobody has decided about yet, by kind of decision.
	groups := []struct {
		hint, title, action string
	}{
		{hintArchive, "Archive: %s without activity for over two years", "Announce it with `osstool archive announce`, an issue in the repo with six weeks' notice, and add the line it prints to `archive_announced` in `config/inventory.yml`. Or add the repo to `keep`."},
		{hintRecent, "Still maintained? %s without activity for over a year", "Ask the owners. If they stay, add them to `keep` in `config/inventory.yml`."},
		{hintFork, "Still needed? %s", "Check whether the upstream project still matters."},
	}
	for _, g := range groups {
		var rs []Repository
		for _, r := range repos {
			if repoStatus(r, staleCutoff) != "stale" || archiveHint(r, now) != g.hint {
				continue
			}
			if _, kept := opts.Keep[r.FullName]; kept {
				continue
			}
			if _, announced := opts.Announced[r.FullName]; announced {
				continue
			}
			rs = append(rs, r)
		}
		if len(rs) == 0 {
			continue
		}
		sort.Slice(rs, func(i, j int) bool { return rs[i].LastActivity().Before(rs[j].LastActivity()) })
		noun := plural(len(rs), "repo", "repos")
		if g.hint == hintFork {
			noun = plural(len(rs), "stale fork", "stale forks")
		}
		out = append(out, todo{
			Icon:   "🗄️",
			Title:  fmt.Sprintf(g.title, noun),
			Detail: names.links(rs),
			Action: g.action,
		})
	}
	return out
}

// checkProblems lists what is wrong with a repository's compliance checks:
// a failed check, a check that never ran, or a license check so old that
// the weekly schedule must have stopped.
func checkProblems(r Repository, now time.Time) []string {
	c := r.ComplianceChecks
	if c == nil {
		return []string{"no check data"}
	}
	var p []string
	for _, k := range []struct {
		name  string
		check ComplianceCheck
	}{{"secrets/vuln", c.SecretsVuln}, {"license", c.License}} {
		switch k.check.Status {
		case "failure":
			p = append(p, k.name+" failed")
		case "no_run":
			p = append(p, k.name+" never ran")
		}
	}
	if c.License.CompletedAt != nil && now.Sub(*c.License.CompletedAt) > licenseCheckMaxAge {
		p = append(p, "license check older than "+humanDuration(licenseCheckMaxAge))
	}
	return p
}

func complianceRows(repos []Repository, names namer, now time.Time) []complianceRow {
	var rows []complianceRow
	for _, r := range repos {
		if !r.UsesComplianceWorkflow || r.IsArchived {
			continue
		}
		c := r.ComplianceChecks
		if c == nil {
			c = &ComplianceChecks{SecretsVuln: ComplianceCheck{Status: "no_run"}, License: ComplianceCheck{Status: "no_run"}}
		}
		row := complianceRow{
			Repo:            names.link(r),
			SecretsVulnCell: renderCheckCell(c.SecretsVuln, now),
			LicenseCell:     renderCheckCell(c.License, now),
			fullName:        r.FullName,
			needsAttention:  len(checkProblems(r, now)) > 0,
		}
		if c.License.CompletedAt != nil {
			row.licenseCompletedAt = *c.License.CompletedAt
		}
		rows = append(rows, row)
	}
	// Anything needing attention first, then the oldest license check.
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.needsAttention != b.needsAttention {
			return a.needsAttention
		}
		if !a.licenseCompletedAt.Equal(b.licenseCompletedAt) {
			return a.licenseCompletedAt.Before(b.licenseCompletedAt)
		}
		return a.fullName < b.fullName
	})
	return rows
}

// checksSummary is the sentence above the checks table, and whether the
// table should be open: it is folded away when everything is green.
func checksSummary(repos []Repository, rows []complianceRow, now time.Time) (string, bool) {
	if len(rows) == 0 {
		return "_No repository uses the central compliance workflow._", false
	}
	var bad int
	for _, r := range rows {
		if r.needsAttention {
			bad++
		}
	}
	if bad > 0 {
		return fmt.Sprintf("❌ **%d of %d repos need attention.**", bad, len(rows)), true
	}
	var newest, oldest time.Time
	for _, r := range repos {
		if !r.UsesComplianceWorkflow || r.IsArchived || r.ComplianceChecks == nil {
			continue
		}
		for _, c := range []ComplianceCheck{r.ComplianceChecks.SecretsVuln, r.ComplianceChecks.License} {
			if c.CompletedAt == nil {
				continue
			}
			if newest.IsZero() || c.CompletedAt.After(newest) {
				newest = *c.CompletedAt
			}
			if oldest.IsZero() || c.CompletedAt.Before(oldest) {
				oldest = *c.CompletedAt
			}
		}
	}
	s := fmt.Sprintf("✅ **All %d repos green.**", len(rows))
	if !newest.IsZero() {
		s += fmt.Sprintf(" Newest check %s ago, oldest %s ago.", humanDuration(now.Sub(newest)), humanDuration(now.Sub(oldest)))
	}
	return s, false
}

// checksHeadline is the checks part of the header line.
func checksHeadline(rows []complianceRow) string {
	var bad int
	for _, r := range rows {
		if r.needsAttention {
			bad++
		}
	}
	switch {
	case len(rows) == 0:
		return "no compliance checks yet"
	case bad == 0:
		return fmt.Sprintf("all %d compliance checks green", len(rows))
	default:
		return fmt.Sprintf("%d of %d compliance checks need attention", bad, len(rows))
	}
}

// onboardRows lists the active own public repositories without the
// workflow, most stars first: the first five, the rest, and a note on what
// is left out.
func onboardRows(repos, scoped []Repository, now time.Time) (top, more []onboardRow, note string) {
	var rs []Repository
	for _, r := range scoped {
		if !r.UsesComplianceWorkflow {
			rs = append(rs, r)
		}
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Stars != rs[j].Stars {
			return rs[i].Stars > rs[j].Stars
		}
		return rs[i].FullName < rs[j].FullName
	})
	for i, r := range rs {
		row := onboardRow{Repo: fmt.Sprintf("[%s](%s)", r.FullName, r.URL), Stars: r.Stars, Activity: activityCell(r, now), Owner: ownerCell(r)}
		if i < 5 {
			top = append(top, row)
		} else {
			more = append(more, row)
		}
	}
	var forks int
	for _, r := range repos {
		if r.IsFork && r.Visibility == "public" && !r.IsArchived && !r.UsesComplianceWorkflow {
			forks++
		}
	}
	note = "Not listed: stale repos, see [Archive candidates](#archive-candidates)."
	if forks > 0 {
		note = fmt.Sprintf("Not listed: %s (out of scope) and stale repos, see [Archive candidates](#archive-candidates).", plural(forks, "fork", "forks"))
	}
	return top, more, note
}

func archiveRows(repos []Repository, opts ReportOptions, now, staleCutoff time.Time) ([]archiveRow, []keptRow) {
	var rows []archiveRow
	var kept []keptRow
	for _, r := range repos {
		if repoStatus(r, staleCutoff) != "stale" {
			continue
		}
		link := fmt.Sprintf("[%s](%s)", r.FullName, r.URL)
		if reason, ok := opts.Keep[r.FullName]; ok {
			kept = append(kept, keptRow{Repo: link, Reason: reason})
			continue
		}
		if r.Visibility != "public" {
			link += " 🔒"
		}
		suggestion := archiveSuggestion(r, now)
		if d, ok := opts.Announced[r.FullName]; ok {
			suggestion = "Announced: archive on " + d.Format("2 Jan 2006")
			switch {
			case announcementAnswered(r):
				suggestion = "💬 Announced, " + answerNote(r) + ": read it first"
			case !now.Before(d):
				suggestion = "⏰ Announced date passed: archive now"
			}
			if r.ArchivalIssue != nil {
				suggestion += fmt.Sprintf(" ([issue](%s))", r.ArchivalIssue.URL)
			}
		}
		rows = append(rows, archiveRow{
			Repo:         link,
			Activity:     activityCell(r, now),
			Stars:        r.Stars,
			Suggestion:   suggestion,
			lastActivity: r.LastActivity(),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].lastActivity.Before(rows[j].lastActivity) })
	sort.Slice(kept, func(i, j int) bool { return kept[i].Repo < kept[j].Repo })
	return rows, kept
}

// goingStale lists the repositories that turn stale within three months,
// least time left first: asking their owners now is cheaper than deciding
// about them later. Forks and kept repositories are left out.
func goingStale(repos []Repository, opts ReportOptions, names namer, now time.Time) string {
	var rs []Repository
	for _, r := range repos {
		age := now.Sub(r.LastActivity())
		if r.IsArchived || r.IsFork || age < goingStaleAfter || age >= staleAfter {
			continue
		}
		if _, kept := opts.Keep[r.FullName]; kept {
			continue
		}
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].LastActivity().Before(rs[j].LastActivity()) })
	var items []string
	for _, r := range rs {
		item := fmt.Sprintf("%s (%s", names.link(r), monthsSince(r, now))
		if r.Visibility != "public" {
			item += ", 🔒"
		}
		if keptAliveByBots(r) {
			item += ", 🤖"
		}
		items = append(items, item+")")
	}
	return strings.Join(items, ", ")
}

func inventoryRows(repos []Repository, orgs []string, staleCutoff time.Time) ([]inventoryRow, inventoryRow) {
	var rows []inventoryRow
	total := inventoryRow{Name: "All"}
	for _, org := range orgs {
		row := inventoryRow{Name: org}
		for _, r := range repos {
			if r.Org != org {
				continue
			}
			row.Total++
			switch repoStatus(r, staleCutoff) {
			case "active":
				row.Active++
			case "stale":
				row.Stale++
			case "archived":
				row.Archived++
				continue
			}
			switch {
			case r.IsFork:
				row.Forks++
			case r.Visibility == "public":
				row.OwnPublic++
			default:
				row.Private++
			}
		}
		total.Active += row.Active
		total.Stale += row.Stale
		total.Archived += row.Archived
		total.Total += row.Total
		total.OwnPublic += row.OwnPublic
		total.Private += row.Private
		total.Forks += row.Forks
		rows = append(rows, row)
	}
	return rows, total
}

// statsLines renders the languages and the most-starred repositories, both
// over the repositories not archived, as one line each.
func statsLines(repos []Repository, names namer) (string, string) {
	counts := map[string]int{}
	var live []Repository
	for _, r := range repos {
		if r.IsArchived {
			continue
		}
		live = append(live, r)
		if r.PrimaryLang != "" {
			counts[r.PrimaryLang]++
		}
	}
	type lang struct {
		name  string
		count int
	}
	var langs []lang
	for n, c := range counts {
		langs = append(langs, lang{n, c})
	}
	sort.Slice(langs, func(i, j int) bool {
		if langs[i].count != langs[j].count {
			return langs[i].count > langs[j].count
		}
		return langs[i].name < langs[j].name
	})
	var parts []string
	for _, l := range langs {
		parts = append(parts, fmt.Sprintf("%s %d", l.name, l.count))
	}

	sort.Slice(live, func(i, j int) bool {
		if live[i].Stars != live[j].Stars {
			return live[i].Stars > live[j].Stars
		}
		return live[i].FullName < live[j].FullName
	})
	var stars []string
	for i, r := range live {
		if i == 10 || r.Stars == 0 {
			break
		}
		stars = append(stars, fmt.Sprintf("%s %d", names.name(r.FullName), r.Stars))
	}
	return strings.Join(parts, " · "), strings.Join(stars, " · ")
}

// changeBullets condenses a diff into a few lines, the most important
// first. The full diff goes into a folded section below them.
func changeBullets(d Diff, names namer) []string {
	var out []string
	for _, e := range d.NewOrgs {
		out = append(out, fmt.Sprintf("🏢 **Now tracked:** %s (%s, not counted as new below)", e.FullName, e.Note))
	}
	for _, e := range d.DroppedOrgs {
		out = append(out, fmt.Sprintf("🏢 **No longer tracked:** %s (%s)", e.FullName, e.Note))
	}
	if np := d.NewlyPublic(); len(np) > 0 {
		out = append(out, fmt.Sprintf("🆕 **%s:** %s", plural(len(np), "new public repo", "new public repos"), names.list(np)))
	} else {
		out = append(out, "🆕 **No new public repos**")
	}

	add := func(icon, label string, items []string) {
		if len(items) > 0 {
			out = append(out, fmt.Sprintf("%s %s: %s", icon, label, names.list(items)))
		}
	}
	withNotes := func(es []DiffEntry) []string {
		var s []string
		for _, e := range es {
			if e.Note != "" {
				s = append(s, fmt.Sprintf("%s (%s)", e.FullName, e.Note))
			} else {
				s = append(s, e.FullName)
			}
		}
		return s
	}
	suffixed := func(items []string, suffix string) []string {
		var s []string
		for _, n := range items {
			s = append(s, n+" ("+suffix+")")
		}
		return s
	}

	add("❌", "Checks failed", append(suffixed(d.SecretsVulnFlippedToFailure, "secrets/vuln"), suffixed(d.LicenseFlippedToFailure, "license")...))
	add("➖", "Left the compliance workflow", d.ComplianceRemoved)
	add("⚖️", "License removed", withNotes(d.LicenseRemoved))
	add("➕", "Joined the compliance workflow", d.ComplianceAdded)
	add("✅", "Checks green again", append(suffixed(d.SecretsVulnFlippedToSuccess, "secrets/vuln"), suffixed(d.LicenseFlippedToSuccess, "license")...))
	add("⚖️", "License added or changed", append(withNotes(d.LicenseAdded), withNotes(d.LicenseChanged)...))

	var private, others, forks []string
	for _, e := range d.VisibilityChanged {
		if !strings.HasSuffix(e.Note, "-> public") {
			private = append(private, e.FullName)
		}
	}
	for _, e := range d.Added {
		switch {
		case strings.HasSuffix(e.Note, "archived"):
		case strings.Contains(e.Note, "fork"):
			forks = append(forks, e.FullName)
		case e.Note != "public":
			others = append(others, e.FullName)
		}
	}
	add("🔒", "Made private", private)
	add("➕", "New private repos", others)
	add("🍴", "New forks", forks)
	if len(d.Archived) > 3 {
		out = append(out, fmt.Sprintf("🗄️ Archived: %d repos", len(d.Archived)))
	} else {
		add("🗄️", "Archived", d.Archived)
	}
	add("📤", "Unarchived", d.Unarchived)
	add("💤", "Became stale", d.BecameStale)
	add("🌱", "Active again", d.BecameActive)
	add("🗑️", "Gone (deleted or excluded)", d.Removed)
	return out
}

// renderCheckCell renders one check as a short, linked cell: "✅ 9 h".
func renderCheckCell(c ComplianceCheck, now time.Time) string {
	var text string
	switch c.Status {
	case "no_run":
		return "– never"
	case "in_progress":
		text = "⏳ running"
	default:
		emoji := "✅"
		if c.Status == "failure" {
			emoji = "❌"
		}
		age := "—"
		if c.CompletedAt != nil {
			age = shortAge(now.Sub(*c.CompletedAt))
		}
		text = emoji + " " + age
	}
	if c.URL == "" {
		return text
	}
	return fmt.Sprintf("[%s](%s)", text, c.URL)
}

// shortAge renders a duration for a table cell: "40 min", "9 h", "3 d".
func shortAge(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
	}
}

// humanDuration renders a duration for running text: "9 hours", "10 days".
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute", "minutes")
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour", "hours")
	case d < 14*24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day", "days")
	default:
		return plural(int(d/(7*24*time.Hour)), "week", "weeks")
	}
}

// ownerCell names the likely owner: from CODEOWNERS as is, otherwise the
// most frequent recent committer, marked as such.
func ownerCell(r Repository) string {
	if r.LikelyOwner == "" {
		return "–"
	}
	owner := "@" + strings.TrimPrefix(r.LikelyOwner, "@")
	if r.LikelyOwnerSource == "codeowners" {
		return owner
	}
	return owner + " (committer)"
}

// Kinds of archive candidates, from archiveHint.
const (
	hintFork    = "fork"
	hintArchive = "archive"
	hintRecent  = "recent"
)

// archiveHint sorts a stale repository into the kind of decision it needs.
// Forks get their own kind because the question turns on upstream
// activity. Repositories without activity for two years are to be
// archived; stars decide only how (see archiveSuggestion). Those stale
// for less than that may still be maintained: ask first.
func archiveHint(r Repository, now time.Time) string {
	switch {
	case r.IsFork:
		return hintFork
	case now.Sub(r.LastActivity()) >= archiveAfter:
		return hintArchive
	default:
		return hintRecent
	}
}

// archiveSuggestion says what to do with a stale repository.
func archiveSuggestion(r Repository, now time.Time) string {
	switch archiveHint(r, now) {
	case hintFork:
		return "Fork: check whether upstream still matters"
	case hintRecent:
		return "Ask the owner whether it is still maintained"
	}
	switch {
	case r.Visibility != "public":
		return "Tell the last committer, then archive"
	case r.Stars >= popularStars:
		return "Announce, note it in the README, then archive"
	default:
		return "Announce, then archive"
	}
}

// announcementAnswered reports whether someone answered the announcement
// of the repository's archival, or closed it: a decision is needed before
// archiving.
func announcementAnswered(r Repository) bool {
	return r.ArchivalIssue != nil && (len(r.ArchivalIssue.Replies) > 0 || r.ArchivalIssue.Closed)
}

// answerNote says how an announcement was answered: "reply from alice",
// "announcement closed". Names are in backticks, not mentions.
func answerNote(r Repository) string {
	if len(r.ArchivalIssue.Replies) == 0 {
		return "announcement closed"
	}
	return plural(len(r.ArchivalIssue.Replies), "reply", "replies") + " from `" + strings.Join(r.ArchivalIssue.Replies, "`, `") + "`"
}

// repoStatus returns the unified lifecycle state for a repo. Archived
// overrides everything (a repo is archived even if it was pushed just
// before). IsFork is metadata, not a status.
func repoStatus(r Repository, staleCutoff time.Time) string {
	if r.IsArchived {
		return "archived"
	}
	if r.LastActivity().Before(staleCutoff) {
		return "stale"
	}
	return "active"
}

// ownPublic reports whether a repository is in the program's goal: public
// and not a fork. Forks carry someone else's code, whose findings we cannot
// fix; private repositories publish nothing.
func ownPublic(r Repository) bool {
	return r.Visibility == "public" && !r.IsFork
}

// snapshotDate returns the most plausible "as of" date for a slice of repos,
// i.e. the first non-zero CollectedAt encountered.
func snapshotDate(repos []Repository) time.Time {
	for _, r := range repos {
		if !r.CollectedAt.IsZero() {
			return r.CollectedAt
		}
	}
	return time.Time{}
}

// stripDiffHeader removes the leading "## Diff: ..." line of a rendered
// diff, which the report replaces with its own heading.
func stripDiffHeader(md string) string {
	if !strings.HasPrefix(md, "## Diff:") {
		return md
	}
	if i := strings.Index(md, "\n"); i >= 0 {
		return strings.TrimLeft(md[i+1:], "\n")
	}
	return md
}

// namer shortens "<org>/<repo>" to "<repo>" where no other organization has
// a repository of that name, and links repositories.
type namer struct {
	count map[string]int
}

func newNamer(repos []Repository) namer {
	n := namer{count: map[string]int{}}
	for _, r := range repos {
		n.count[r.Name]++
	}
	return n
}

func (n namer) name(fullName string) string {
	_, short, found := strings.Cut(fullName, "/")
	if !found || n.count[short] > 1 {
		return fullName
	}
	return short
}

func (n namer) link(r Repository) string {
	return fmt.Sprintf("[%s](%s)", n.name(r.FullName), r.URL)
}

// links joins repository links, naming at most listLimit of them.
func (n namer) links(repos []Repository) string {
	var s []string
	for i, r := range repos {
		if i == listLimit {
			s = append(s, fmt.Sprintf("and %d more", len(repos)-listLimit))
			break
		}
		s = append(s, n.link(r))
	}
	return strings.Join(s, ", ")
}

// list joins full names, each optionally followed by " (note)", shortened
// and naming at most listLimit of them.
func (n namer) list(items []string) string {
	var s []string
	for i, it := range items {
		if i == listLimit {
			s = append(s, fmt.Sprintf("and %d more", len(items)-listLimit))
			break
		}
		name, note, hasNote := strings.Cut(it, " (")
		if hasNote {
			s = append(s, n.name(name)+" ("+note)
		} else {
			s = append(s, n.name(name))
		}
	}
	return strings.Join(s, ", ")
}

func sortedByName(repos []Repository) []Repository {
	out := append([]Repository(nil), repos...)
	sort.Slice(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
