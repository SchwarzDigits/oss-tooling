package inventory

import (
	"fmt"
	"strings"
	"time"
)

// PublicAlert is the issue to open for a repository that became public.
type PublicAlert struct {
	Repo  string `json:"repo"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// PublicAlertTitle is the title of the alert for a repository. The
// workflow finds earlier alerts by it, so that a second run on the same
// day opens none.
func PublicAlertTitle(fullName string) string {
	return "Became public: " + fullName
}

// PublicAlerts returns one alert per repository that is public in the newer
// snapshot and was not in the older one, as Diff.NewlyPublic sees it: added
// as public, or made public; forks and archived repositories left out.
// Nobody has looked yet at what such a repository publishes.
func PublicAlerts(from, to []Repository, fromDate, toDate time.Time, opts ReportOptions) []PublicAlert {
	newer := map[string]Repository{}
	for _, r := range to {
		newer[r.FullName] = r
	}
	older := map[string]Repository{}
	for _, r := range from {
		older[r.FullName] = r
	}
	var out []PublicAlert
	for _, name := range ComputeDiff(from, to, fromDate, toDate).NewlyPublic() {
		r, ok := newer[name]
		if !ok {
			continue
		}
		before, existed := older[name]
		out = append(out, PublicAlert{Repo: name, Title: PublicAlertTitle(name), Body: publicAlertBody(r, before, existed, toDate, opts)})
	}
	return out
}

func publicAlertBody(r, before Repository, existed bool, toDate time.Time, opts ReportOptions) string {
	var b strings.Builder
	how := "is new and public"
	if existed {
		how = fmt.Sprintf("was %s and is public now", before.Visibility)
	}
	fmt.Fprintf(&b, "[%s](%s) %s, as of the inventory of %s.\n\n", r.FullName, r.URL, how, toDate.Format("2 January 2006"))

	yes := func(ok bool) string {
		if ok {
			return "✅"
		}
		return "❌"
	}
	desc := r.Description
	if desc == "" {
		desc = "–"
	}
	owner := "unknown"
	if r.LikelyOwner != "" {
		// In backticks: a mention would notify someone who may not see
		// this repository.
		owner = "`" + strings.TrimPrefix(r.LikelyOwner, "@") + "`"
		if r.LikelyOwnerSource == "codeowners" {
			owner += " (CODEOWNERS)"
		} else {
			owner += " (most frequent committer)"
		}
	}

	fmt.Fprintln(&b, "| | |")
	fmt.Fprintln(&b, "|---|---|")
	fmt.Fprintf(&b, "| Description | %s |\n", strings.ReplaceAll(desc, "|", "\\|"))
	fmt.Fprintf(&b, "| Owner | %s |\n", owner)
	fmt.Fprintf(&b, "| License | %s |\n", licenseLine(r, opts))
	fmt.Fprintf(&b, "| README | %s |\n", yes(r.HasReadme))
	fmt.Fprintf(&b, "| Security policy | %s |\n", yes(r.HasSecurity))
	fmt.Fprintf(&b, "| Compliance workflow | %s |\n", yes(r.UsesComplianceWorkflow))
	protection := "the nightly protect run adds the baseline"
	if r.DefaultBranchProtected {
		protection = "✅"
	}
	if _, exempt := opts.ProtectionExempt[r.FullName]; exempt && !r.DefaultBranchProtected {
		protection = "❌ exempt from the baseline"
	}
	fmt.Fprintf(&b, "| Protected default branch | %s |\n", protection)

	fmt.Fprint(&b, `
Before closing this issue:

- [ ] The publication was intended, and the owner knows the open-source program.
- [ ] Nothing confidential in the code or its history: no secrets, internal hosts, or customer or personal data.
- [ ] The license is allowed, or approved in `+"`licenses_approved`"+`.
- [ ] The compliance workflow runs in the repository.

_Opened by the nightly inventory. If the publication was a mistake, make the repository private first, then sort out the rest._
`)
	return b.String()
}

// licenseLine renders a repository's license with the verdict of the
// classifications, when there are any.
func licenseLine(r Repository, opts ReportOptions) string {
	if !r.HasLicense {
		return "❌ none"
	}
	name := r.LicenseSPDXID
	if name == "" || name == "NOASSERTION" || name == "OTHER" {
		name = "not recognized by GitHub"
	}
	if opts.Licenses == nil {
		return name
	}
	switch licenseVerdict(r, opts.Licenses, opts.LicensesApproved) {
	case licenseOK:
		return "✅ " + name
	case licenseForbidden:
		return "⛔ " + name + ", forbidden"
	case licenseUnrecognized:
		return "❓ " + name
	default:
		return "⚖️ " + name + ", needs approval"
	}
}
