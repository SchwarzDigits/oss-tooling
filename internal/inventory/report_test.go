package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGenerateReport_FromFixtures(t *testing.T) {
	t.Parallel()

	out := filepath.Join(t.TempDir(), "summary.md")
	if err := GenerateReport("testdata", out, ReportOptions{}); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	got := string(body)

	// The title and the one-line summary carry the snapshot's date, not
	// the wall clock, and the whole situation.
	mustContain(t, got, "# OSS inventory · 1 May 2026\n")
	mustContain(t, got, "> **6 things to do** · 2 of 3 compliance checks need attention\n")

	// Sections in reading order.
	order := []string{"## To do", "## Status", "## Compliance checks", "## Next to onboard", "## Archive candidates",
		"<summary>Inventory: all repositories, languages, stars</summary>", "<summary>How to read this report</summary>"}
	last := -1
	for _, h := range order {
		i := strings.Index(got, h)
		if i < 0 || i < last {
			t.Errorf("section %q missing or out of order", h)
		}
		last = i
	}
	// Without --diff-from there are no changes to show.
	mustNotContain(t, got, "## Since")

	// To do: most urgent first, each with a next step.
	todo := sliceBetween(got, "## To do", "## Status")
	for _, want := range []string{
		"1. ❌ **2 repos with compliance checks that need attention**\\\n   [compliance-but-no-security](https://github.com/SchwarzDigits/compliance-but-no-security) (license failed), [newly-onboarded](https://github.com/SchwarzIT/newly-onboarded) (license never ran)\\\n   → Open the run",
		"2. ⚖️ **1 public repo without a LICENSE**",
		"3. 🔓 **2 repos without a protected default branch (SchwarzDigits)**",
		"4. 📄 **2 repos without a security policy (SchwarzDigits)**",
		"5. 🗄️ **Archive: 1 repo without activity for over two years**\\\n   [ancient-stuff]",
		"6. 🗄️ **Still needed? 1 stale fork**\\\n   [fork-of-something]",
	} {
		if !strings.Contains(todo, want) {
			t.Errorf("To do lacks %q:\n%s", want, todo)
		}
	}

	// Status: one column per organization, traffic lights per cell.
	mustContain(t, got, "| | SchwarzDigits | SchwarzIT | All |")
	mustContain(t, got, "| Compliance workflow | 🟡 2 / 3 | 🟡 1 / 2 | 3 / 5 |")
	mustContain(t, got, "| Compliance checks green | 🟡 1 / 2 | 🔴 0 / 1 | 1 / 3 |")

	// Checks need attention, so the table is open, problems first.
	mustContain(t, got, "❌ **2 of 3 repos need attention.**")
	mustContain(t, got, "<details open>\n<summary>Per repo</summary>")
	checks := sliceBetween(got, "<summary>Per repo</summary>", "</details>")
	if strings.Index(checks, "newly-onboarded") > strings.Index(checks, "oss-tooling") ||
		strings.Index(checks, "compliance-but-no-security") > strings.Index(checks, "oss-tooling") {
		t.Errorf("repos needing attention should come first:\n%s", checks)
	}
	mustContain(t, got, "| [compliance-but-no-security](https://github.com/SchwarzDigits/compliance-but-no-security) | [✅ 36 h](https://github.com/SchwarzDigits/compliance-but-no-security/actions/runs/56) | [❌ 8 d](https://github.com/SchwarzDigits/compliance-but-no-security/actions/runs/55) |")

	// Next to onboard: most stars first, owners without the CO suffix,
	// committers marked; the fork is left out and said so.
	onboard := sliceBetween(got, "## Next to onboard", "## Archive candidates")
	if !strings.Contains(onboard, "| [SchwarzIT/platform-cli](https://github.com/SchwarzIT/platform-cli) | 88 | 🟢 6 days | @platform-cli-team |") ||
		!strings.Contains(onboard, "@bob (committer)") || strings.Contains(onboard, "fork-of-something") {
		t.Errorf("unexpected onboarding section:\n%s", onboard)
	}
	mustContain(t, onboard, "Not listed: 1 fork (out of scope)")

	// Archive candidates: oldest first, with a suggestion.
	mustContain(t, got, "| [SchwarzIT/fork-of-something](https://github.com/SchwarzIT/fork-of-something) | 🔴 Jun 2021 | 0 | Fork: check whether upstream still matters |")
	mustContain(t, got, "| [SchwarzDigits/ancient-stuff](https://github.com/SchwarzDigits/ancient-stuff) | 🔴 Mar 2022 | 2 | Announce, then archive |")

	mustContain(t, got, "| **All** | **5** | **2** | **0** | **7** | **6** | **0** | **1** |")
	mustContain(t, got, "**Most stars:** platform-cli 88 · oss-tooling 12")
}

// TestArchiveHint exercises the four-level triage logic with explicit
// (now, pushed_at) values so the assertions don't drift with the wall clock.
func TestArchiveHint(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		repo Repository
		want string
	}{
		{
			name: "fork beats every other rule",
			repo: Repository{IsFork: true, Stars: 100, PushedAt: now.AddDate(-3, 0, 0)},
			want: hintFork,
		},
		{
			name: "two years without activity -> archive, stars or not",
			repo: Repository{Stars: 50, PushedAt: now.AddDate(-3, 0, 0)},
			want: hintArchive,
		},
		{
			name: "12-24 month range -> ask first",
			repo: Repository{Stars: 2, PushedAt: now.AddDate(0, -18, 0)},
			want: hintRecent,
		},
		{
			name: "exactly at 24-month boundary rolls into archive",
			repo: Repository{Stars: 2, PushedAt: now.Add(-730 * 24 * time.Hour)},
			want: hintArchive,
		},
		{
			name: "bot pushes do not count",
			repo: Repository{Stars: 2, PushedAt: now.AddDate(0, 0, -1), LastCommitAt: now.AddDate(0, 0, -1), LastHumanCommitAt: now.AddDate(-3, 0, 0)},
			want: hintArchive,
		},
		{
			name: "a release counts",
			repo: Repository{Stars: 2, PushedAt: now.AddDate(0, 0, -1), LastCommitAt: now.AddDate(0, 0, -1), LastHumanCommitAt: now.AddDate(-3, 0, 0), LatestReleaseAt: now.AddDate(0, -18, 0)},
			want: hintRecent,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := archiveHint(tc.repo, now)
			if got != tc.want {
				t.Errorf("archiveHint(%+v, %v) = %q, want %q", tc.repo, now, got, tc.want)
			}
		})
	}
}

// TestRenderCheckCell covers the four status branches plus the
// missing-URL and missing-CompletedAt edges so a rendering regression
// in any branch surfaces here rather than only in the integration test.
func TestRenderCheckCell(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	twoHoursAgo := now.Add(-2 * time.Hour)

	cases := []struct {
		name string
		c    ComplianceCheck
		want string
	}{
		{
			name: "success with URL renders as linked emoji + short age",
			c:    ComplianceCheck{Status: "success", CompletedAt: &twoHoursAgo, URL: "https://example/run/1"},
			want: "[✅ 2 h](https://example/run/1)",
		},
		{
			name: "failure with URL renders as linked red emoji + short age",
			c:    ComplianceCheck{Status: "failure", CompletedAt: &twoHoursAgo, URL: "https://example/run/2"},
			want: "[❌ 2 h](https://example/run/2)",
		},
		{
			name: "in_progress with URL is a linked hourglass",
			c:    ComplianceCheck{Status: "in_progress", URL: "https://example/run/3"},
			want: "[⏳ running](https://example/run/3)",
		},
		{
			name: "in_progress without URL is unlinked",
			c:    ComplianceCheck{Status: "in_progress"},
			want: "⏳ running",
		},
		{
			name: "no_run is the bare em-dash phrase, no link",
			c:    ComplianceCheck{Status: "no_run"},
			want: "– never",
		},
		{
			name: "success with nil CompletedAt falls back to em dash",
			c:    ComplianceCheck{Status: "success", URL: "https://example/run/4"},
			want: "[✅ —](https://example/run/4)",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := renderCheckCell(tc.c, now)
			if got != tc.want {
				t.Errorf("renderCheckCell = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRepoStatus exercises the unified active/stale/archived classifier.
// The "archived overrides everything" rule matters because GitHub allows
// archiving a repo that was pushed seconds before — the lifecycle status
// follows the archive flag, not the push timestamp.
func TestRepoStatus(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	cutoff := now.Add(-365 * 24 * time.Hour)

	cases := []struct {
		name string
		repo Repository
		want string
	}{
		{"archived beats recent push", Repository{IsArchived: true, PushedAt: now}, "archived"},
		{"archived beats ancient push", Repository{IsArchived: true, PushedAt: now.AddDate(-5, 0, 0)}, "archived"},
		{"active when pushed inside cutoff", Repository{PushedAt: now.AddDate(0, -1, 0)}, "active"},
		{"active at exact cutoff (just inside)", Repository{PushedAt: cutoff.Add(time.Second)}, "active"},
		{"stale when pushed before cutoff", Repository{PushedAt: now.AddDate(-2, 0, 0)}, "stale"},
		{"fork is metadata, not a status — active fork stays active", Repository{IsFork: true, PushedAt: now}, "active"},
		{"fork is metadata, not a status — stale fork stays stale", Repository{IsFork: true, PushedAt: now.AddDate(-3, 0, 0)}, "stale"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := repoStatus(tc.repo, cutoff)
			if got != tc.want {
				t.Errorf("repoStatus = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGenerateReport_WithDiffFrom verifies that supplying --diff-from injects
// the "Changes since previous snapshot" section and the status-bullet deltas.
func TestGenerateReport_WithDiffFrom(t *testing.T) {
	t.Parallel()

	prevDir := t.TempDir()
	prev := OrgInventory{
		Org:           "SchwarzDigits",
		CollectedAt:   time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		SchemaVersion: 1,
		Repositories: []Repository{{
			Org: "SchwarzDigits", Name: "oss-tooling",
			FullName:   "SchwarzDigits/oss-tooling",
			Visibility: "public",
			URL:        "https://github.com/SchwarzDigits/oss-tooling",
			HasLicense: true, LicenseSPDXID: "Apache-2.0",
			UsesComplianceWorkflow: false,
			PushedAt:               time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC),
			CollectedAt:            time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		}},
	}
	body, _ := json.MarshalIndent(prev, "", "  ")
	if err := os.WriteFile(filepath.Join(prevDir, "SchwarzDigits.json"), body, 0o644); err != nil {
		t.Fatalf("seed prev: %v", err)
	}
	prevIT := OrgInventory{
		Org: "SchwarzIT", CollectedAt: prev.CollectedAt, SchemaVersion: 1,
		Repositories: []Repository{{
			Org: "SchwarzIT", Name: "platform-cli", FullName: "SchwarzIT/platform-cli",
			Visibility: "private", URL: "https://github.com/SchwarzIT/platform-cli",
			PushedAt: prev.CollectedAt, CollectedAt: prev.CollectedAt,
		}},
	}
	body, _ = json.MarshalIndent(prevIT, "", "  ")
	if err := os.WriteFile(filepath.Join(prevDir, "SchwarzIT.json"), body, 0o644); err != nil {
		t.Fatalf("seed prev: %v", err)
	}

	out := filepath.Join(t.TempDir(), "summary.md")
	opts := ReportOptions{DiffFrom: prevDir, ArchiveURL: "https://example.org/archive"}
	if err := GenerateReport("testdata", out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	s := string(got)
	// Everything but oss-tooling is new and public, or was made public:
	// it needs a look. The new fork is no news.
	mustContain(t, s, "> **7 things to do** · 5 new public repos · 2 of 3 compliance checks need attention\\\n"+
		"> Compared with 1 Apr 2026 · [previous report](https://example.org/archive/reports/2026-04-01-summary.md) · [data](https://example.org/archive/data/2026-05-01)\n")
	mustContain(t, s, "2. 🆕 **5 repos became public**")
	mustContain(t, s, "## Since 1 Apr\n\n- 🆕 **5 new public repos:** ancient-stuff, compliance-but-no-security,")
	mustContain(t, s, "- 🍴 New forks: fork-of-something\n")
	if strings.Contains(s, "Now tracked") {
		t.Errorf("no organization is new")
	}
	mustContain(t, s, "- ➕ Joined the compliance workflow: oss-tooling\n")
	mustContain(t, s, "<summary>All changes</summary>\n\n### Became public\n")
}

func TestGenerateReport_NewOrgIsNoNews(t *testing.T) {
	t.Parallel()

	prevDir := t.TempDir()
	prev := OrgInventory{
		Org: "SchwarzDigits", CollectedAt: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), SchemaVersion: 1,
		Repositories: []Repository{{
			Org: "SchwarzDigits", Name: "oss-tooling", FullName: "SchwarzDigits/oss-tooling",
			Visibility: "public", URL: "https://github.com/SchwarzDigits/oss-tooling",
		}},
	}
	body, _ := json.Marshal(prev)
	if err := os.WriteFile(filepath.Join(prevDir, "SchwarzDigits.json"), body, 0o644); err != nil {
		t.Fatalf("seed prev: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	if err := GenerateReport("testdata", out, ReportOptions{DiffFrom: prevDir}); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	s := string(b)
	// SchwarzIT was not tracked on 1 Apr: its repos are not news.
	mustContain(t, s, "- 🏢 **Now tracked:** SchwarzIT (3 repos, not counted as new below)\n- 🆕 **3 new public repos:** ancient-stuff, compliance-but-no-security, lonely-repo\n")
	mustContain(t, s, "### Organizations now tracked\n- SchwarzIT (3 repos)\n")
}

func TestGenerateReport_KeepAndArchived(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	in := t.TempDir()
	inv := OrgInventory{
		Org: "Org", CollectedAt: now, SchemaVersion: 1,
		Repositories: []Repository{
			{Org: "Org", Name: "kept", FullName: "Org/kept", Visibility: "public", HasLicense: true,
				PushedAt: now.AddDate(-3, 0, 0), CollectedAt: now},
			{Org: "Org", Name: "forgotten", FullName: "Org/forgotten", Visibility: "public", HasLicense: true,
				PushedAt: now.AddDate(-3, 0, 0), CollectedAt: now},
			{Org: "Org", Name: "gone-quiet", FullName: "Org/gone-quiet", Visibility: "public", IsArchived: true,
				UsesComplianceWorkflow: true, Stars: 999, PrimaryLang: "Cobol",
				PushedAt: now.AddDate(-3, 0, 0), CollectedAt: now},
			{Org: "Org", Name: "live", FullName: "Org/live", Visibility: "public", HasLicense: true,
				HasSecurity: true, DefaultBranchProtected: true, PushedAt: now, CollectedAt: now},
			{Org: "Org", Name: "a-fork", FullName: "Org/a-fork", Visibility: "public", IsFork: true,
				PushedAt: now, CollectedAt: now},
			{Org: "Org", Name: "secret", FullName: "Org/secret", Visibility: "private",
				PushedAt: now, CollectedAt: now},
		},
	}
	body, _ := json.Marshal(inv)
	if err := os.WriteFile(filepath.Join(in, "Org.json"), body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	opts := ReportOptions{Keep: map[string]string{"Org/kept": "Still referenced by partners"}}
	if err := GenerateReport(in, out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	got := string(b)

	archive := sliceBetween(got, "## Archive candidates", "Kept on purpose")
	if strings.Contains(archive, "[Org/kept]") || !strings.Contains(archive, "[Org/forgotten]") {
		t.Errorf("archive candidates should list forgotten but not kept:\n%s", archive)
	}
	mustContain(t, got, "- [Org/kept](): Still referenced by partners\n")
	if strings.Contains(sliceBetween(got, "## To do", "## Status"), "kept") {
		t.Errorf("a kept repo is no to-do")
	}

	// The archived repo is counted, but nowhere else.
	// The archived repo is counted, but appears nowhere else.
	mustContain(t, got, "| Org | 3 | 2 | 1 | 6 | 3 | 1 | 1 |")
	if n := strings.Count(got, "gone-quiet"); n != 0 {
		t.Errorf("archived repo appears %d times", n)
	}
	mustNotContain(t, got, "Cobol")

	// Only "live" is an active own public repo: the fork and the private
	// repo stay out of the status table.
	mustContain(t, got, "| Compliance workflow | 🔴 0 / 1 | 0 / 1 |")
	mustContain(t, got, "| Security policy | ✅ 1 / 1 | 1 / 1 |")
	mustContain(t, got, "| Protected default branch | ✅ 1 / 1 | 1 / 1 |")
	mustContain(t, got, "| Compliance checks green | – | – |")
	mustContain(t, got, "_No repository uses the central compliance workflow._")
}

func TestGenerateReport_ArchiveAnnounced(t *testing.T) {
	t.Parallel()

	collected := time.Date(2027, 1, 20, 2, 0, 0, 0, time.UTC)
	stale := collected.AddDate(-3, 0, 0)
	in := t.TempDir()
	inv := OrgInventory{Org: "Org", CollectedAt: collected, SchemaVersion: 1, Repositories: []Repository{
		{Org: "Org", Name: "due", FullName: "Org/due", URL: "u/due", Visibility: "public", HasLicense: true, Stars: 50, PushedAt: stale, CollectedAt: collected},
		{Org: "Org", Name: "later", FullName: "Org/later", URL: "u/later", Visibility: "public", HasLicense: true, Stars: 50, PushedAt: stale, CollectedAt: collected},
		{Org: "Org", Name: "undecided", FullName: "Org/undecided", URL: "u/undecided", Visibility: "public", HasLicense: true, Stars: 50, PushedAt: stale, CollectedAt: collected},
	}}
	body, _ := json.Marshal(inv)
	if err := os.WriteFile(filepath.Join(in, "Org.json"), body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	opts := ReportOptions{Announced: map[string]time.Time{
		"Org/due":   time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC),
		"Org/later": time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC),
	}}
	if err := GenerateReport(in, out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	got := string(b)

	todo := sliceBetween(got, "## To do", "## Status")
	mustContain(t, todo, "1. 🗄️ **Archive now: 1 repo past its announced date**\\\n   [due](u/due)\\\n")
	mustContain(t, todo, "2. 🗄️ **Archive: 1 repo without activity for over two years**\\\n   [undecided](u/undecided)\\\n")
	if strings.Contains(todo, "later") {
		t.Errorf("an archival announced for later is no to-do:\n%s", todo)
	}
	mustContain(t, got, "| [Org/due](u/due) | 🔴 Jan 2024 | 50 | ⏰ Announced date passed: archive now |")
	mustContain(t, got, "| [Org/later](u/later) | 🔴 Jan 2024 | 50 | Announced: archive on 1 Mar 2027 |")
	mustContain(t, got, "| [Org/undecided](u/undecided) | 🔴 Jan 2024 | 50 | Announce, note it in the README, then archive |")
}

func TestGenerateReport_ArchiveAnswered(t *testing.T) {
	t.Parallel()

	collected := time.Date(2027, 1, 20, 2, 0, 0, 0, time.UTC)
	stale := collected.AddDate(-3, 0, 0)
	in := t.TempDir()
	inv := OrgInventory{Org: "Org", CollectedAt: collected, SchemaVersion: 1, Repositories: []Repository{
		{Org: "Org", Name: "objected", FullName: "Org/objected", URL: "u/objected", Visibility: "public", HasLicense: true, PushedAt: stale, CollectedAt: collected,
			ArchivalIssue: &ArchivalIssue{URL: "u/objected/issues/1", Replies: []string{"alice"}}},
		{Org: "Org", Name: "closed", FullName: "Org/closed", URL: "u/closed", Visibility: "public", HasLicense: true, PushedAt: stale, CollectedAt: collected,
			ArchivalIssue: &ArchivalIssue{URL: "u/closed/issues/2", Closed: true}},
		{Org: "Org", Name: "silent", FullName: "Org/silent", URL: "u/silent", Visibility: "public", HasLicense: true, PushedAt: stale, CollectedAt: collected,
			ArchivalIssue: &ArchivalIssue{URL: "u/silent/issues/3"}},
		{Org: "Org", Name: "gone", FullName: "Org/gone", URL: "u/gone", Visibility: "public", IsArchived: true, PushedAt: stale, CollectedAt: collected},
	}}
	body, _ := json.Marshal(inv)
	if err := os.WriteFile(filepath.Join(in, "Org.json"), body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	date := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	opts := ReportOptions{Announced: map[string]time.Time{"Org/objected": date, "Org/closed": date, "Org/silent": date, "Org/gone": date}}
	if err := GenerateReport(in, out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	got := string(b)

	todo := sliceBetween(got, "## To do", "## Status")
	mustContain(t, todo, "1. 💬 **2 archival announcements got an answer**\\\n   [closed](u/closed) ([announcement closed](u/closed/issues/2)), [objected](u/objected) ([1 reply from `alice`](u/objected/issues/1))\\\n")
	mustContain(t, todo, "2. 🗄️ **Archive now: 1 repo past its announced date**\\\n   [silent](u/silent)\\\n   → Run the workflow *Archive due repos*")
	mustContain(t, todo, "3. 🧹 **1 archived repo still in `archive_announced`**\\\n   [gone](u/gone)\\\n")
	mustContain(t, got, "| [Org/objected](u/objected) | 🔴 Jan 2024 | 0 | 💬 Announced, 1 reply from `alice`: read it first ([issue](u/objected/issues/1)) |")
	mustContain(t, got, "| [Org/silent](u/silent) | 🔴 Jan 2024 | 0 | ⏰ Announced date passed: archive now ([issue](u/silent/issues/3)) |")
}

func TestGenerateReport_ProtectionExempt(t *testing.T) {
	t.Parallel()

	collected := time.Date(2027, 1, 20, 2, 0, 0, 0, time.UTC)
	recent := collected.AddDate(0, 0, -3)
	in := t.TempDir()
	inv := OrgInventory{Org: "Org", CollectedAt: collected, SchemaVersion: 1, Repositories: []Repository{
		{Org: "Org", Name: "open", FullName: "Org/open", URL: "u/open", Visibility: "public", HasLicense: true, HasSecurity: true, PushedAt: recent, CollectedAt: collected},
		{Org: "Org", Name: "mirror", FullName: "Org/mirror", URL: "u/mirror", Visibility: "public", HasLicense: true, HasSecurity: true, PushedAt: recent, CollectedAt: collected},
	}}
	body, _ := json.Marshal(inv)
	if err := os.WriteFile(filepath.Join(in, "Org.json"), body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	opts := ReportOptions{ProtectionExempt: map[string]string{"Org/mirror": "force-pushed by the mirror job"}}
	if err := GenerateReport(in, out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	todo := sliceBetween(string(b), "## To do", "## Status")
	mustContain(t, todo, "🔓 **1 repo without a protected default branch (Org)**\\\n   [open](u/open)\\\n   → The nightly protect run")
	if strings.Contains(todo, "mirror") {
		t.Errorf("an exempt repo is no to-do:\n%s", todo)
	}
}

func TestGenerateReport_Licenses(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	repo := func(name, spdx string) Repository {
		return Repository{Org: "Org", Name: name, FullName: "Org/" + name, URL: "u/" + name, Visibility: "public",
			HasLicense: true, LicenseSPDXID: spdx, PushedAt: now, CollectedAt: now}
	}
	in := t.TempDir()
	inv := OrgInventory{Org: "Org", CollectedAt: now, SchemaVersion: 1, Repositories: []Repository{
		repo("plain", "Apache-2.0"),
		repo("approved", "EUPL-1.2"),
		repo("copyleft", "GPL-3.0"),
		repo("relicensed", "AGPL-3.0"),
		repo("custom", "NOASSERTION"),
		repo("bad", "SSPL-1.0"),
		func() Repository { r := repo("upstream", "AGPL-3.0"); r.IsFork = true; return r }(),
	}}
	body, _ := json.Marshal(inv)
	if err := os.WriteFile(filepath.Join(in, "Org.json"), body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	opts := ReportOptions{
		Licenses: LicenseClassifications{"Apache-2.0": "permissive", "GPL-3.0-only": "copyleft",
			"AGPL-3.0-only": "copyleft", "SSPL-1.0": "forbidden"},
		LicensesApproved: map[string]string{"Org/approved": "EUPL-1.2", "Org/relicensed": "GPL-3.0"},
	}
	if err := GenerateReport(in, out, opts); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	b, _ := os.ReadFile(out)
	got := string(b)

	todo := sliceBetween(got, "## To do", "## Status")
	mustContain(t, todo, "1. ⛔ **1 repo with a forbidden license**\\\n   [bad](u/bad) (SSPL-1.0)\\\n")
	mustContain(t, todo, "2. ⚖️ **2 repos with a license that needs approval**\\\n   [copyleft](u/copyleft) (GPL-3.0), [relicensed](u/relicensed) (AGPL-3.0, approved was GPL-3.0)\\\n")
	mustContain(t, todo, "3. ❓ **1 repo whose license GitHub does not recognize**\\\n   [custom](u/custom)\\\n")
	licenseTodos := todo[:strings.Index(todo, "4. ")]
	if strings.Contains(licenseTodos, "upstream") || strings.Contains(licenseTodos, "[approved]") || strings.Contains(licenseTodos, "[plain]") {
		t.Errorf("forks, approved and permissive licenses are no to-do:\n%s", licenseTodos)
	}
	mustContain(t, got, "| Allowed LICENSE | 🟡 2 / 6 | 2 / 6 |")
}

func TestGenerateReport_EmptyInput(t *testing.T) {
	t.Parallel()

	in := t.TempDir()
	out := filepath.Join(t.TempDir(), "summary.md")
	if err := GenerateReport(in, out, ReportOptions{}); err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	got := string(body)
	mustContain(t, got, "# OSS inventory · ")
	mustContain(t, got, "> **Nothing to do** · no compliance checks yet\n")
	mustContain(t, got, "✅ Nothing to do.")
}

func TestGenerateReport_SkipsInvalidJSON(t *testing.T) {
	t.Parallel()

	in := t.TempDir()
	if err := os.WriteFile(filepath.Join(in, "bogus.json"), []byte("not json"), 0o644); err != nil {
		t.Fatalf("seed bogus: %v", err)
	}
	out := filepath.Join(t.TempDir(), "summary.md")
	if err := GenerateReport(in, out, ReportOptions{}); err != nil {
		t.Fatalf("GenerateReport should not fail on invalid JSON: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("output file missing: %v", err)
	}
}

func sliceBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i+len(start):], end)
	if j < 0 {
		return ""
	}
	return s[i+len(start) : i+len(start)+j]
}

func mustContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Errorf("expected output to contain %q", needle)
	}
}

func mustNotContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Errorf("expected output NOT to contain %q", needle)
	}
}
