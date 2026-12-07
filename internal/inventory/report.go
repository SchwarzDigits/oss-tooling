package inventory

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"
)

//go:embed report.tmpl
var reportTemplate string

// reportData is the rendered model passed to the template.
type reportData struct {
	GeneratedAt time.Time
	InputDir    string

	HasDiff      bool
	DiffMarkdown string

	StatusComplianceAdoption   string
	StatusComplianceByOrg      string
	StatusComplianceDelta      string
	StatusLicense              string
	StatusLicenseDelta         string
	StatusSecretsVulnSummary   string
	StatusLicenseChecksSummary string
	StatusActiveCount          int
	StatusActiveDelta          string
	HasActiveCountDelta        bool
	StatusNewSincePrev         int
	StatusNewlyPublicSincePrev int
	StatusArchivedSincePrev    int
	StatusSecurityPolicy       string
	StatusBranchProtection     string

	Orgs   []orgRow
	Totals totalRow

	Compliance      []complianceRow
	ComplianceCount int

	MissingLicensePublic []missingLicenseRow
	MigrationPriority    []migrationPriorityRow
	ArchiveCandidates    []archiveRow
	Kept                 []keptRow

	Languages []langRow
	TopStars  []topStarRow
}

type orgRow struct {
	Name           string
	Active         int
	Stale          int
	Archived       int
	Total          int
	OwnPublic      int
	WithLicense    int
	UsesCompliance int
}

type totalRow struct {
	Active         int
	Stale          int
	Archived       int
	Total          int
	OwnPublic      int
	WithLicense    int
	UsesCompliance int
}

type complianceRow struct {
	FullName        string
	URL             string // repo URL — currently unused in the rendered table but kept for future drill-downs
	SecretsVulnCell string // pre-rendered markdown cell, e.g. "[✅ 2 hours ago](url)" or "– never"
	LicenseCell     string

	// Sort keys (not rendered).
	hasFailure         bool
	hasInProgress      bool
	licenseCompletedAt time.Time // zero for no_run / in_progress; used as an "oldest license first" tie-break
}

type missingLicenseRow struct {
	Org        string
	Name       string
	URL        string
	PushedAt   time.Time
	OwnerLabel string
}

type migrationPriorityRow struct {
	Org        string
	Name       string
	URL        string
	Stars      int
	PushedAt   time.Time
	Status     string // "active" | "stale" — archived repos are filtered out of this section
	OwnerLabel string
}

type archiveRow struct {
	Org      string
	Name     string
	URL      string
	Stars    int
	Forks    int
	PushedAt time.Time
	Hint     string
}

type keptRow struct {
	Org      string
	Name     string
	URL      string
	PushedAt time.Time
	Reason   string
}

type langRow struct {
	Name  string
	Count int
}

type topStarRow struct {
	Org   string
	Name  string
	Stars int
	Forks int
}

// ReportOptions holds the optional inputs of GenerateReport.
type ReportOptions struct {
	// DiffFrom is a previous snapshot (file or directory). When set, a
	// "Changes since previous snapshot" section is rendered near the top.
	DiffFrom string
	// Keep maps "<org>/<repo>" to the reason a stale repository stays
	// unarchived. Those repositories leave the archive candidates and are
	// listed with their reason instead.
	Keep map[string]string
}

// GenerateReport reads OrgInventory JSON files from inputDir and writes a
// Markdown summary to outputPath (atomic tmp+rename). Files that fail to
// parse are skipped with a warning log.
func GenerateReport(inputDir, outputPath string, opts ReportOptions) error {
	diffFromPath := opts.DiffFrom
	logger := slog.Default()

	matches, err := filepath.Glob(filepath.Join(inputDir, "*.json"))
	if err != nil {
		return fmt.Errorf("glob %q: %w", inputDir, err)
	}
	sort.Strings(matches)

	var allRepos []Repository
	orgIndex := make(map[string]int)
	var orgs []orgRow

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
		if _, seen := orgIndex[inv.Org]; seen {
			logger.Warn("duplicate org file, last one wins", "org", inv.Org, "path", path)
		}
		orgIndex[inv.Org] = len(orgs)
		orgs = append(orgs, orgRow{Name: inv.Org})
		allRepos = append(allRepos, inv.Repositories...)
	}

	now := time.Now().UTC()
	data := reportData{
		GeneratedAt: now,
		InputDir:    inputDir,
	}

	var prevRepos []Repository
	if diffFromPath != "" {
		fromRepos, fromDate, err := LoadSnapshot(diffFromPath)
		if err != nil {
			logger.Warn("diff-from snapshot unreadable, omitting diff section", "path", diffFromPath, "err", err)
		} else {
			prevRepos = fromRepos
			toDate := snapshotDate(allRepos)
			diff := ComputeDiff(fromRepos, allRepos, fromDate, toDate)
			data.HasDiff = true
			data.DiffMarkdown = strings.TrimRight(stripDiffHeader(RenderDiffMarkdown(diff)), "\n") + "\n"
			data.StatusNewSincePrev = len(diff.Added)
			data.StatusNewlyPublicSincePrev = len(diff.NewlyPublic())
			data.StatusArchivedSincePrev = len(diff.Archived)
		}
	}

	staleCutoff := now.Add(-365 * 24 * time.Hour)

	// Roll up per-org and total counts in a single pass. Status
	// (active/stale/archived) is computed via repoStatus and used for both
	// the per-org table and the active-denominator percentages in the
	// status header.
	langCounts := map[string]int{}
	// The status header covers own public repositories only, see
	// ownPublic. "scoped" counts are over those that are active.
	var scopedActive, scopedCompliance, scopedLicense, scopedSecurity, scopedProtected int
	var ownPublicAll, ownPublicLicense int
	scopedByOrg := map[string][2]int{} // org -> {with compliance workflow, active}
	for _, r := range allRepos {
		idx, ok := orgIndex[r.Org]
		if !ok {
			orgIndex[r.Org] = len(orgs)
			orgs = append(orgs, orgRow{Name: r.Org})
			idx = orgIndex[r.Org]
		}
		row := &orgs[idx]
		row.Total++
		data.Totals.Total++
		status := repoStatus(r, staleCutoff)
		switch status {
		case "active":
			row.Active++
			data.Totals.Active++
		case "stale":
			row.Stale++
			data.Totals.Stale++
		case "archived":
			row.Archived++
			data.Totals.Archived++
		}
		if r.HasLicense {
			row.WithLicense++
			data.Totals.WithLicense++
		}
		if r.UsesComplianceWorkflow {
			row.UsesCompliance++
			data.Totals.UsesCompliance++
		}
		if ownPublic(r) && status != "archived" {
			row.OwnPublic++
			data.Totals.OwnPublic++
			ownPublicAll++
			if r.HasLicense {
				ownPublicLicense++
			}
			if status == "active" {
				scopedActive++
				c := scopedByOrg[r.Org]
				c[1]++
				if r.UsesComplianceWorkflow {
					scopedCompliance++
					c[0]++
				}
				scopedByOrg[r.Org] = c
				if r.HasLicense {
					scopedLicense++
				}
				if r.HasSecurity {
					scopedSecurity++
				}
				if r.DefaultBranchProtected {
					scopedProtected++
				}
			}
		}
		if lang := r.PrimaryLang; lang != "" && status != "archived" {
			langCounts[lang]++
		}
	}
	data.Orgs = orgs
	data.StatusActiveCount = scopedActive

	// Status-header percentages use active own public repos as the
	// denominator: stale repos can't realistically be onboarded, and
	// private repos and forks are outside the program's goal.
	data.StatusComplianceAdoption = formatActiveRatio(scopedCompliance, scopedActive)
	var byOrg []string
	for _, o := range orgs {
		if c, ok := scopedByOrg[o.Name]; ok {
			byOrg = append(byOrg, fmt.Sprintf("%s %d / %d", o.Name, c[0], c[1]))
		}
	}
	data.StatusComplianceByOrg = strings.Join(byOrg, ", ")
	data.StatusLicense = formatActiveAndOverall(scopedLicense, scopedActive, ownPublicLicense, ownPublicAll)
	data.StatusSecurityPolicy = formatActiveRatio(scopedSecurity, scopedActive)
	data.StatusBranchProtection = formatActiveRatio(scopedProtected, scopedActive)

	if data.HasDiff {
		data.StatusComplianceDelta = formatDelta(
			countActiveCompliance(allRepos, staleCutoff) - countActiveCompliance(prevRepos, staleCutoff))
		data.StatusLicenseDelta = formatDelta(
			countActiveLicense(allRepos, staleCutoff) - countActiveLicense(prevRepos, staleCutoff))

		prevActive := countActive(prevRepos, staleCutoff)
		if delta := data.StatusActiveCount - prevActive; delta != 0 {
			data.HasActiveCountDelta = true
			data.StatusActiveDelta = formatDelta(delta)
		}
	}

	var secretsVulnChecks, licenseChecks []ComplianceCheck
	for _, r := range allRepos {
		if !r.UsesComplianceWorkflow || r.IsArchived {
			continue
		}
		checks := r.ComplianceChecks
		if checks == nil {
			// Workflow flag is set but enrichment returned no data (API
			// failure, fixture omission). Render an empty row so the gap
			// stays visible rather than silently dropping the repo.
			checks = &ComplianceChecks{
				SecretsVuln: ComplianceCheck{Status: "no_run"},
				License:     ComplianceCheck{Status: "no_run"},
			}
		}
		row := complianceRow{
			FullName:        r.FullName,
			URL:             r.URL,
			SecretsVulnCell: renderCheckCell(checks.SecretsVuln, now),
			LicenseCell:     renderCheckCell(checks.License, now),
			hasFailure:      checks.SecretsVuln.Status == "failure" || checks.License.Status == "failure",
			hasInProgress:   checks.SecretsVuln.Status == "in_progress" || checks.License.Status == "in_progress",
		}
		if checks.License.CompletedAt != nil {
			row.licenseCompletedAt = *checks.License.CompletedAt
		}
		data.Compliance = append(data.Compliance, row)
		data.ComplianceCount++
		secretsVulnChecks = append(secretsVulnChecks, checks.SecretsVuln)
		licenseChecks = append(licenseChecks, checks.License)
	}

	// Sort: anything needing attention floats up. Failures > in-progress >
	// oldest license check > alphabetical. Stable sort preserves alpha
	// order within a tier.
	sort.SliceStable(data.Compliance, func(i, j int) bool {
		a, b := data.Compliance[i], data.Compliance[j]
		if a.hasFailure != b.hasFailure {
			return a.hasFailure
		}
		if a.hasInProgress != b.hasInProgress {
			return a.hasInProgress
		}
		if !a.licenseCompletedAt.Equal(b.licenseCompletedAt) {
			return a.licenseCompletedAt.Before(b.licenseCompletedAt)
		}
		return a.FullName < b.FullName
	})

	data.StatusSecretsVulnSummary = formatChecksSummary(secretsVulnChecks, now, false)
	data.StatusLicenseChecksSummary = formatChecksSummary(licenseChecks, now, true)

	for _, r := range allRepos {
		if r.HasLicense || r.Visibility != "public" || r.IsArchived {
			continue
		}
		data.MissingLicensePublic = append(data.MissingLicensePublic, missingLicenseRow{
			Org:        r.Org,
			Name:       r.Name,
			URL:        r.URL,
			PushedAt:   r.PushedAt,
			OwnerLabel: ownerLabel(r),
		})
	}
	sort.Slice(data.MissingLicensePublic, func(i, j int) bool {
		return data.MissingLicensePublic[i].PushedAt.After(data.MissingLicensePublic[j].PushedAt)
	})

	for _, r := range allRepos {
		if r.UsesComplianceWorkflow || r.IsArchived || r.Visibility != "public" {
			continue
		}
		// Status here is "active" or "stale" only — archived repos were
		// dropped above; the unified status helper would otherwise also
		// return "archived".
		data.MigrationPriority = append(data.MigrationPriority, migrationPriorityRow{
			Org:        r.Org,
			Name:       r.Name,
			URL:        r.URL,
			Stars:      r.Stars,
			PushedAt:   r.PushedAt,
			Status:     repoStatus(r, staleCutoff),
			OwnerLabel: ownerLabel(r),
		})
	}
	sort.Slice(data.MigrationPriority, func(i, j int) bool {
		a, b := data.MigrationPriority[i], data.MigrationPriority[j]
		if a.Stars != b.Stars {
			return a.Stars > b.Stars
		}
		return a.PushedAt.After(b.PushedAt)
	})

	for _, r := range allRepos {
		if repoStatus(r, staleCutoff) != "stale" {
			continue
		}
		if reason, ok := opts.Keep[r.FullName]; ok {
			data.Kept = append(data.Kept, keptRow{
				Org:      r.Org,
				Name:     r.Name,
				URL:      r.URL,
				PushedAt: r.PushedAt,
				Reason:   reason,
			})
			continue
		}
		data.ArchiveCandidates = append(data.ArchiveCandidates, archiveRow{
			Org:      r.Org,
			Name:     r.Name,
			URL:      r.URL,
			Stars:    r.Stars,
			Forks:    r.Forks,
			PushedAt: r.PushedAt,
			Hint:     archiveHint(r, now),
		})
	}
	sort.Slice(data.ArchiveCandidates, func(i, j int) bool {
		return data.ArchiveCandidates[i].PushedAt.Before(data.ArchiveCandidates[j].PushedAt)
	})
	sort.Slice(data.Kept, func(i, j int) bool {
		return data.Kept[i].Org+"/"+data.Kept[i].Name < data.Kept[j].Org+"/"+data.Kept[j].Name
	})

	for name, count := range langCounts {
		data.Languages = append(data.Languages, langRow{Name: name, Count: count})
	}
	sort.Slice(data.Languages, func(i, j int) bool {
		if data.Languages[i].Count != data.Languages[j].Count {
			return data.Languages[i].Count > data.Languages[j].Count
		}
		return data.Languages[i].Name < data.Languages[j].Name
	})

	starSorted := make([]Repository, 0, len(allRepos))
	for _, r := range allRepos {
		if !r.IsArchived {
			starSorted = append(starSorted, r)
		}
	}
	sort.Slice(starSorted, func(i, j int) bool {
		if starSorted[i].Stars != starSorted[j].Stars {
			return starSorted[i].Stars > starSorted[j].Stars
		}
		return starSorted[i].FullName < starSorted[j].FullName
	})
	limit := 20
	if len(starSorted) < limit {
		limit = len(starSorted)
	}
	for i := 0; i < limit; i++ {
		r := starSorted[i]
		data.TopStars = append(data.TopStars, topStarRow{
			Org:   r.Org,
			Name:  r.Name,
			Stars: r.Stars,
			Forks: r.Forks,
		})
	}

	tmpl, err := template.New("report").Parse(reportTemplate)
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

// stripDiffHeader removes the leading "## Diff: ..." line so the report's
// own "## Changes since previous snapshot" header isn't followed immediately
// by another H2 of the same logical section.
func stripDiffHeader(md string) string {
	if !strings.HasPrefix(md, "## Diff:") {
		return md
	}
	if i := strings.Index(md, "\n"); i >= 0 {
		return strings.TrimLeft(md[i+1:], "\n")
	}
	return md
}

// formatRatio renders "n / total repos (p%)". When total is zero, percentage
// shows as "0%" rather than dividing by zero.
func formatRatio(n, total int) string {
	if total == 0 {
		return fmt.Sprintf("%d / %d repos (0%%)", n, total)
	}
	pct := int(math.Round(100 * float64(n) / float64(total)))
	return fmt.Sprintf("%d / %d repos (%d%%)", n, total, pct)
}

// formatActiveRatio is formatRatio specialized to the denominator used in
// the status header, active own public repos. Spelling it out in the
// rendered string is what makes the percentage interpretable to a reader
// who hasn't seen the Status definitions footer yet.
func formatActiveRatio(n, activeTotal int) string {
	if activeTotal == 0 {
		return fmt.Sprintf("%d / %d active own public repos (0%%)", n, activeTotal)
	}
	pct := int(math.Round(100 * float64(n) / float64(activeTotal)))
	return fmt.Sprintf("%d / %d active own public repos (%d%%)", n, activeTotal, pct)
}

// formatActiveAndOverall is used for license compliance — legal obligation
// applies regardless of activity, so we surface both the active-only ratio
// (to set realistic targets) and the overall ratio (to keep the absolute
// gap visible).
func formatActiveAndOverall(activeN, activeTotal, overallN, overallTotal int) string {
	active := formatActiveRatio(activeN, activeTotal)
	overallPct := 0
	if overallTotal > 0 {
		overallPct = int(math.Round(100 * float64(overallN) / float64(overallTotal)))
	}
	return fmt.Sprintf("%s — including stale: %d / %d (%d%%)", active, overallN, overallTotal, overallPct)
}

// formatDelta renders "+N" / "-N" / "unchanged" for status-bullet deltas.
func formatDelta(d int) string {
	switch {
	case d > 0:
		return fmt.Sprintf("+%d", d)
	case d < 0:
		return fmt.Sprintf("%d", d)
	default:
		return "unchanged"
	}
}

// countActive returns how many own public repos in the slice are currently
// active (not archived, pushed within staleCutoff). Used for the active-count
// delta in the status header.
func countActive(repos []Repository, staleCutoff time.Time) int {
	n := 0
	for _, r := range repos {
		if ownPublic(r) && repoStatus(r, staleCutoff) == "active" {
			n++
		}
	}
	return n
}

// countActiveCompliance returns how many active own public repos use the central
// compliance workflow. Active-only is what the diff delta should compare,
// since adoption progress is only meaningful among onboardable repos.
func countActiveCompliance(repos []Repository, staleCutoff time.Time) int {
	n := 0
	for _, r := range repos {
		if r.UsesComplianceWorkflow && ownPublic(r) && repoStatus(r, staleCutoff) == "active" {
			n++
		}
	}
	return n
}

// countActiveLicense returns how many active own public repos have a LICENSE file.
func countActiveLicense(repos []Repository, staleCutoff time.Time) int {
	n := 0
	for _, r := range repos {
		if r.HasLicense && ownPublic(r) && repoStatus(r, staleCutoff) == "active" {
			n++
		}
	}
	return n
}

// humanRelative buckets t-now into "X minutes/hours/days/weeks ago".
// Zero times render as "—" so empty cells are visually distinct.
func humanRelative(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Hour:
		m := int(d / time.Minute)
		if m <= 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", m)
	case d < 24*time.Hour:
		h := int(d / time.Hour)
		if h == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", h)
	case d < 14*24*time.Hour:
		days := int(d / (24 * time.Hour))
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	default:
		weeks := int(d / (7 * 24 * time.Hour))
		if weeks == 1 {
			return "1 week ago"
		}
		return fmt.Sprintf("%d weeks ago", weeks)
	}
}

// renderCheckCell produces the per-check Markdown cell for the compliance
// status table: a status emoji, a relative-time suffix (when known), and a
// link to the run page (when known). "– never" is the explicit no_run
// rendering — visually distinct from "❌ failure" so a reader doesn't
// confuse "we didn't get a signal" with "the signal was bad".
func renderCheckCell(c ComplianceCheck, now time.Time) string {
	switch c.Status {
	case "no_run":
		return "– never"
	case "in_progress":
		if c.URL == "" {
			return "⏳ in progress"
		}
		return fmt.Sprintf("[⏳ in progress](%s)", c.URL)
	}
	emoji := "✅"
	if c.Status == "failure" {
		emoji = "❌"
	}
	rel := "—"
	if c.CompletedAt != nil {
		rel = humanRelative(*c.CompletedAt, now)
	}
	if c.URL == "" {
		return fmt.Sprintf("%s %s", emoji, rel)
	}
	return fmt.Sprintf("[%s %s](%s)", emoji, rel, c.URL)
}

// formatChecksSummary renders a status-header bullet for one check kind:
// "<n> ✅ / <m> ❌ (median age: <d>[, oldest: <d>])" — or "none yet" when
// there are no completed checks at all. no_run and in_progress checks are
// excluded from both counters since neither has a verdict.
//
// Median age spans both successful and failed checks: staleness of the
// signal matters regardless of its verdict. The oldest-age suffix is
// appended only for the license summary (includeOldest=true) since
// staleness of license data is the more pressing operational concern.
func formatChecksSummary(checks []ComplianceCheck, now time.Time, includeOldest bool) string {
	var successes, failures int
	var ages []time.Duration
	for _, c := range checks {
		switch c.Status {
		case "success":
			successes++
		case "failure":
			failures++
		default:
			continue
		}
		if c.CompletedAt != nil {
			ages = append(ages, now.Sub(*c.CompletedAt))
		}
	}
	if successes+failures == 0 {
		return "none yet"
	}
	out := fmt.Sprintf("%d ✅ / %d ❌", successes, failures)
	if len(ages) == 0 {
		return out
	}
	sort.Slice(ages, func(i, j int) bool { return ages[i] < ages[j] })
	median := ages[len(ages)/2]
	out += fmt.Sprintf(" (median age: %s", humanDuration(median))
	if includeOldest {
		out += fmt.Sprintf(", oldest: %s", humanDuration(ages[len(ages)-1]))
	}
	out += ")"
	return out
}

// humanDuration is humanRelative without the "ago" suffix — for situations
// where the value is a span (median age, oldest age) rather than a moment
// in time.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Hour:
		m := int(d / time.Minute)
		if m <= 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", m)
	case d < 24*time.Hour:
		h := int(d / time.Hour)
		if h == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", h)
	case d < 14*24*time.Hour:
		days := int(d / (24 * time.Hour))
		if days == 1 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", days)
	default:
		weeks := int(d / (7 * 24 * time.Hour))
		if weeks == 1 {
			return "1 week"
		}
		return fmt.Sprintf("%d weeks", weeks)
	}
}

// ownerLabel renders the per-repo Likely owner cell. Missing values show as
// "(unowned)". CODEOWNERS values already include a leading "@". Top-committer
// values are GitHub logins without a leading "@", so we prepend one.
//
// Suffix vocabulary is explained in the report's "Status definitions"
// footer:
//
//   - (CO)        — owner came from a CODEOWNERS file
//   - (committer) — owner is the dominant author in the last 100 commits
//
// Any "top_committer_*" source is treated the same way so reports can be
// regenerated against snapshots that predate the rename of "top_committer_90d"
// to "top_committer_recent".
func ownerLabel(r Repository) string {
	if r.LikelyOwner == "" {
		return "(unowned)"
	}
	if r.LikelyOwnerSource == "codeowners" {
		owner := r.LikelyOwner
		if !strings.HasPrefix(owner, "@") {
			owner = "@" + owner
		}
		return fmt.Sprintf("%s (CO)", owner)
	}
	if strings.HasPrefix(r.LikelyOwnerSource, "top_committer_") {
		return fmt.Sprintf("@%s (committer)", strings.TrimPrefix(r.LikelyOwner, "@"))
	}
	return r.LikelyOwner
}

// archiveHint produces the per-row triage suggestion. Forks get a dedicated
// hint because the relevance question turns on upstream activity, not stars.
// "Possibly still active" is a softer label for the 12-24 month range — the
// repo crossed the stale threshold but isn't ancient enough to recommend
// archiving outright.
func archiveHint(r Repository, now time.Time) string {
	if r.IsFork {
		return "Fork — check if upstream still relevant"
	}
	if r.Stars > 5 || r.Forks > 5 {
		return "Decision needed"
	}
	// 730 days ≈ 24 months, matching the existing 365-day stale cutoff idiom.
	if now.Sub(r.PushedAt) >= 730*24*time.Hour {
		return "Archive recommended"
	}
	return "Possibly still active — verify before archiving"
}

// repoStatus returns the unified compliance lifecycle state for a repo.
// Evaluation order matters: archived overrides everything (a repo is
// archived even if it was very recently pushed before being archived).
// IsFork is metadata, not a status — actively maintained forks are
// independent software with their own compliance posture.
func repoStatus(r Repository, staleCutoff time.Time) string {
	if r.IsArchived {
		return "archived"
	}
	if r.PushedAt.Before(staleCutoff) {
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
