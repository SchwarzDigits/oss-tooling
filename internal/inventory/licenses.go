package inventory

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// LicenseClassifications maps SPDX license IDs to their category, as in
// license-classifications.yml of SchwarzDigits/oss-compliance, the file the
// compliance workflow's ORT run uses for dependencies.
type LicenseClassifications map[string]string

// LoadLicenseClassifications reads an ORT license classifications file. A
// license with several categories keeps the first.
func LoadLicenseClassifications(path string) (LicenseClassifications, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Categorizations []struct {
			ID         string   `yaml:"id"`
			Categories []string `yaml:"categories"`
		} `yaml:"categorizations"`
	}
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	out := LicenseClassifications{}
	for _, c := range raw.Categorizations {
		if c.ID != "" && len(c.Categories) > 0 {
			out[c.ID] = c.Categories[0]
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("parse %q: no license categorizations", path)
	}
	return out, nil
}

// category returns the category of a license as GitHub reports it. GitHub
// says "GPL-3.0" where SPDX, and the classifications, say "GPL-3.0-only"
// or "GPL-3.0-or-later"; both variants share a category.
func (c LicenseClassifications) category(spdx string) string {
	for _, id := range []string{spdx, spdx + "-only", spdx + "-or-later"} {
		if cat, ok := c[id]; ok {
			return cat
		}
	}
	return ""
}

// Outcomes of licenseVerdict.
const (
	licenseOK           = "ok"           // permissive, public domain, or approved
	licenseNeedApproval = "approval"     // copyleft, other or unclassified, not approved
	licenseForbidden    = "forbidden"    // forbidden by the classifications
	licenseUnrecognized = "unrecognized" // GitHub cannot tell which license it is
	licenseMissing      = "missing"      // no license at all
)

// licenseVerdict decides whether a repository's own license is fine.
// Permissive and public-domain licenses are; a forbidden one never is.
// Anything else, a license GitHub does not recognize included, needs an
// approval recorded for this repository and this exact license, so that a
// later change of license asks again.
func licenseVerdict(r Repository, classes LicenseClassifications, approved map[string]string) string {
	if !r.HasLicense {
		return licenseMissing
	}
	switch classes.category(r.LicenseSPDXID) {
	case "permissive", "public-domain":
		return licenseOK
	case "forbidden":
		return licenseForbidden
	}
	// An approval names the exact ID GitHub reports, "NOASSERTION" for a
	// license text it does not recognize included.
	if id := approved[r.FullName]; id != "" && id == r.LicenseSPDXID {
		return licenseOK
	}
	if r.LicenseSPDXID == "" || r.LicenseSPDXID == "NOASSERTION" || r.LicenseSPDXID == "OTHER" {
		return licenseUnrecognized
	}
	return licenseNeedApproval
}
