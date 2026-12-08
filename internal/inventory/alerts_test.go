package inventory

import (
	"strings"
	"testing"
	"time"
)

func TestPublicAlerts(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	from := []Repository{
		{Org: "Org", FullName: "Org/opened", Visibility: "private"},
		{Org: "Org", FullName: "Org/same", Visibility: "public"},
	}
	to := []Repository{
		{Org: "Org", FullName: "Org/opened", URL: "u/opened", Visibility: "public", Description: "A | B",
			HasLicense: true, LicenseSPDXID: "GPL-3.0", HasReadme: true, HasSecurity: true,
			LikelyOwner: "alice", LikelyOwnerSource: "codeowners"},
		{Org: "Org", FullName: "Org/same", Visibility: "public"},
		{Org: "Org", FullName: "Org/fresh", URL: "u/fresh", Visibility: "public", DefaultBranchProtected: true,
			HasLicense: true, LicenseSPDXID: "MIT", LikelyOwner: "bob", LikelyOwnerSource: "top_committer_recent"},
		{Org: "Org", FullName: "Org/fork", Visibility: "public", IsFork: true},
	}
	opts := ReportOptions{Licenses: LicenseClassifications{"MIT": "permissive", "GPL-3.0-only": "copyleft"}}
	alerts := PublicAlerts(from, to, day.AddDate(0, 0, -1), day, opts)

	if len(alerts) != 2 || alerts[0].Repo != "Org/fresh" || alerts[1].Repo != "Org/opened" {
		t.Fatalf("alerts = %+v, want Org/fresh and Org/opened", alerts)
	}
	if alerts[1].Title != "Became public: Org/opened" {
		t.Errorf("title = %q", alerts[1].Title)
	}
	opened, fresh := alerts[1].Body, alerts[0].Body
	for _, want := range []string{
		"[Org/opened](u/opened) was private and is public now, as of the inventory of 8 December 2026.",
		"| Description | A \\| B |",
		"| Owner | `alice` (CODEOWNERS) |",
		"| License | ⚖️ GPL-3.0, needs approval |",
		"| README | ✅ |",
		"| Compliance workflow | ❌ |",
		"| Protected default branch | the nightly protect run adds the baseline |",
		"- [ ] Nothing confidential in the code or its history",
	} {
		if !strings.Contains(opened, want) {
			t.Errorf("body lacks %q:\n%s", want, opened)
		}
	}
	for _, want := range []string{
		"[Org/fresh](u/fresh) is new and public",
		"| Owner | `bob` (most frequent committer) |",
		"| License | ✅ MIT |",
		"| Protected default branch | ✅ |",
	} {
		if !strings.Contains(fresh, want) {
			t.Errorf("body lacks %q:\n%s", want, fresh)
		}
	}
	if strings.Contains(opened+fresh, "@") {
		t.Errorf("a body mentions someone:\n%s\n%s", opened, fresh)
	}
}
