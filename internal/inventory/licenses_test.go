package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLicenseVerdict(t *testing.T) {
	t.Parallel()

	classes := LicenseClassifications{
		"MIT":          "permissive",
		"CC0-1.0":      "public-domain",
		"GPL-3.0-only": "copyleft",
		"MPL-2.0":      "copyleft-limited",
		"SSPL-1.0":     "forbidden",
		"CC-BY-4.0":    "documentation",
	}
	approved := map[string]string{
		"O/approved-gpl": "GPL-3.0",
		"O/changed":      "GPL-3.0",
		"O/custom":       "NOASSERTION",
		"O/sspl":         "SSPL-1.0",
	}
	cases := []struct {
		name, repo, spdx string
		hasLicense       bool
		want             string
	}{
		{"no license", "O/x", "", false, licenseMissing},
		{"permissive", "O/x", "MIT", true, licenseOK},
		{"public domain", "O/x", "CC0-1.0", true, licenseOK},
		{"GitHub's short GPL ID is classified", "O/x", "GPL-3.0", true, licenseNeedApproval},
		{"weak copyleft needs approval", "O/x", "MPL-2.0", true, licenseNeedApproval},
		{"documentation needs approval", "O/x", "CC-BY-4.0", true, licenseNeedApproval},
		{"unclassified needs approval", "O/x", "EUPL-1.2", true, licenseNeedApproval},
		{"approved copyleft", "O/approved-gpl", "GPL-3.0", true, licenseOK},
		{"approval of another license does not carry over", "O/changed", "AGPL-3.0", true, licenseNeedApproval},
		{"unrecognized", "O/x", "NOASSERTION", true, licenseUnrecognized},
		{"unrecognized but approved", "O/custom", "NOASSERTION", true, licenseOK},
		{"forbidden stays forbidden even if approved", "O/sspl", "SSPL-1.0", true, licenseForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := Repository{FullName: tc.repo, LicenseSPDXID: tc.spdx, HasLicense: tc.hasLicense}
			if got := licenseVerdict(r, classes, approved); got != tc.want {
				t.Errorf("licenseVerdict(%s, %s) = %q, want %q", tc.repo, tc.spdx, got, tc.want)
			}
		})
	}
}

func TestLoadLicenseClassifications(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "lc.yml")
	body := `categorizations:
  - id: "MIT"
    categories: ["permissive"]
  - id: "GPL-3.0-only"
    categories: [ "copyleft" ]
categories:
  - name: "permissive"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got, err := LoadLicenseClassifications(path)
	if err != nil {
		t.Fatalf("LoadLicenseClassifications: %v", err)
	}
	if got["MIT"] != "permissive" || got.category("GPL-3.0") != "copyleft" || len(got) != 2 {
		t.Errorf("got %v", got)
	}

	if err := os.WriteFile(path, []byte("categories: []\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := LoadLicenseClassifications(path); err == nil {
		t.Errorf("a file without categorizations should be an error")
	}
}
