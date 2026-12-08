package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadInventory_OrgsAndExcludes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "inventory.yml")
	body := []byte(`
orgs:
  - SchwarzDigits
  - SchwarzIT
excludes:
  - "*/.github"
  - SchwarzDigits/oss-compliance
`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cfg, err := LoadInventory(path)
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if got, want := cfg.Orgs, []string{"SchwarzDigits", "SchwarzIT"}; !equalStrings(got, want) {
		t.Errorf("Orgs = %v, want %v", got, want)
	}
	if !cfg.Excludes.IsExcluded("SchwarzDigits", ".github") {
		t.Errorf("expected wildcard exclude to match")
	}
	if !cfg.Excludes.IsExcluded("SchwarzDigits", "oss-compliance") {
		t.Errorf("expected exact exclude to match")
	}
	if cfg.Excludes.IsExcluded("SchwarzIT", "platform-cli") {
		t.Errorf("non-listed repo should not match")
	}
}

func TestLoadInventory_Keep(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "inventory.yml")
	body := "keep:\n  SchwarzIT/geofeeds: Data in the RIPE database\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadInventory(path)
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if got := cfg.Keep["SchwarzIT/geofeeds"]; got != "Data in the RIPE database" {
		t.Errorf("Keep[SchwarzIT/geofeeds] = %q", got)
	}

	for _, bad := range []string{"keep:\n  geofeeds: no org\n", "keep:\n  SchwarzIT/geofeeds: \"\"\n"} {
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if _, err := LoadInventory(path); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestLoadInventory_ArchiveAnnounced(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "inventory.yml")
	if err := os.WriteFile(path, []byte("archive_announced:\n  SchwarzIT/go-template: 2027-01-15\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadInventory(path)
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if got := cfg.ArchiveAnnounced["SchwarzIT/go-template"]; got.Format("2006-01-02") != "2027-01-15" {
		t.Errorf("ArchiveAnnounced[SchwarzIT/go-template] = %v", got)
	}

	for _, bad := range []string{
		"archive_announced:\n  go-template: 2027-01-15\n",
		"archive_announced:\n  SchwarzIT/go-template: mid January\n",
		"keep:\n  SchwarzIT/go-template: still used\narchive_announced:\n  SchwarzIT/go-template: 2027-01-15\n",
	} {
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if _, err := LoadInventory(path); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestLoadInventory_LicensesApproved(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "inventory.yml")
	if err := os.WriteFile(path, []byte("licenses_approved:\n  SchwarzDigits/natrium: EUPL-1.2 # approved\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadInventory(path)
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if got := cfg.LicensesApproved["SchwarzDigits/natrium"]; got != "EUPL-1.2" {
		t.Errorf("LicensesApproved[SchwarzDigits/natrium] = %q", got)
	}
	if err := os.WriteFile(path, []byte("licenses_approved:\n  natrium: EUPL-1.2\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := LoadInventory(path); err == nil {
		t.Errorf("expected an error for an entry without organization")
	}
}

func TestLoadInventory_ProtectionExempt(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "inventory.yml")
	if err := os.WriteFile(path, []byte("protection_exempt:\n  SchwarzIT/mirror: force-pushed by the mirror job\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := LoadInventory(path)
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if got := cfg.ProtectionExempt["SchwarzIT/mirror"]; got != "force-pushed by the mirror job" {
		t.Errorf("ProtectionExempt[SchwarzIT/mirror] = %q", got)
	}
	for _, body := range []string{"protection_exempt:\n  mirror: reason\n", "protection_exempt:\n  SchwarzIT/mirror: \"\"\n"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if _, err := LoadInventory(path); err == nil {
			t.Errorf("expected an error for %q", body)
		}
	}
}

func TestLoadInventoryOrEmpty_MissingFile(t *testing.T) {
	t.Parallel()

	cfg := LoadInventoryOrEmpty(filepath.Join(t.TempDir(), "missing.yml"), nil)
	if cfg == nil {
		t.Fatalf("LoadInventoryOrEmpty returned nil")
	}
	if len(cfg.Orgs) != 0 {
		t.Errorf("Orgs should be empty for missing file, got %v", cfg.Orgs)
	}
	if cfg.Excludes == nil || cfg.Excludes.IsExcluded("any", "thing") {
		t.Errorf("Excludes should be a non-matching empty matcher")
	}
}

func TestLoadInventory_PartialFiles(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{"orgs only", "orgs:\n  - Foo\n"},
		{"excludes only", "excludes:\n  - \"*/x\"\n"},
		{"empty file", ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "inventory.yml")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatalf("seed: %v", err)
			}
			cfg, err := LoadInventory(path)
			if err != nil {
				t.Fatalf("LoadInventory: %v", err)
			}
			if cfg == nil {
				t.Fatalf("expected non-nil config")
			}
		})
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
