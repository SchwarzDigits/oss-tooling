// Package config provides loaders for optional repo-level configuration files
// that influence what the inventory tool collects and reports.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Inventory is the parsed shape of config/inventory.yml. All fields are
// optional: an empty Orgs list means "no default — caller must supply orgs
// via CLI flag", a nil Excludes excludes nothing, and an empty Keep keeps
// every stale repository in the archive candidates.
type Inventory struct {
	Orgs     []string
	Excludes *Excludes
	// Keep maps "<org>/<repo>" to the reason it stays unarchived although
	// it is stale. The report lists these apart from the archive candidates.
	Keep map[string]string
	// ArchiveAnnounced maps "<org>/<repo>" to the date its archival was
	// announced for. Until then the report shows it as announced; after
	// that it asks for the archival.
	ArchiveAnnounced map[string]time.Time
	// LicensesApproved maps "<org>/<repo>" to the license ID approved for
	// it, as GitHub reports it, e.g. "GPL-3.0" or "NOASSERTION".
	LicensesApproved map[string]string
	// ProtectionExempt maps "<org>/<repo>" to the reason `osstool protect`
	// leaves its default branch without the baseline ruleset.
	ProtectionExempt map[string]string
}

type inventoryFile struct {
	Orgs             []string          `yaml:"orgs"`
	Excludes         []string          `yaml:"excludes"`
	Keep             map[string]string `yaml:"keep"`
	ArchiveAnnounced map[string]string `yaml:"archive_announced"`
	LicensesApproved map[string]string `yaml:"licenses_approved"`
	ProtectionExempt map[string]string `yaml:"protection_exempt"`
}

// LoadInventory reads and parses an inventory YAML file. A missing file
// returns an error wrapping fs.ErrNotExist; callers that prefer to proceed
// without config should use LoadInventoryOrEmpty.
func LoadInventory(path string) (*Inventory, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw inventoryFile
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	for repo, reason := range raw.Keep {
		if strings.Count(repo, "/") != 1 || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("parse %q: keep entry %q needs the form <org>/<repo>: <reason>", path, repo)
		}
	}
	announced := map[string]time.Time{}
	for repo, date := range raw.ArchiveAnnounced {
		d, err := time.Parse("2006-01-02", date)
		if strings.Count(repo, "/") != 1 || err != nil {
			return nil, fmt.Errorf("parse %q: archive_announced entry %q needs the form <org>/<repo>: YYYY-MM-DD", path, repo)
		}
		if _, kept := raw.Keep[repo]; kept {
			return nil, fmt.Errorf("parse %q: %q is both kept and announced for archival", path, repo)
		}
		announced[repo] = d
	}
	for repo, id := range raw.LicensesApproved {
		if strings.Count(repo, "/") != 1 || strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("parse %q: licenses_approved entry %q needs the form <org>/<repo>: <license ID>", path, repo)
		}
	}
	for repo, reason := range raw.ProtectionExempt {
		if strings.Count(repo, "/") != 1 || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("parse %q: protection_exempt entry %q needs the form <org>/<repo>: <reason>", path, repo)
		}
	}
	return &Inventory{
		Orgs:             raw.Orgs,
		Excludes:         NewExcludes(raw.Excludes),
		Keep:             raw.Keep,
		ArchiveAnnounced: announced,
		LicensesApproved: raw.LicensesApproved,
		ProtectionExempt: raw.ProtectionExempt,
	}, nil
}

// LoadInventoryOrEmpty wraps LoadInventory with the policy "missing file is
// fine". A missing file logs at INFO and returns an empty config; any other
// parse error logs at WARN and also returns an empty config. This keeps the
// CLI usable in environments that haven't seeded the file (fresh clones,
// one-off invocations).
func LoadInventoryOrEmpty(path string, logger *slog.Logger) *Inventory {
	if logger == nil {
		logger = slog.Default()
	}
	cfg, err := LoadInventory(path)
	if err == nil {
		return cfg
	}
	if errors.Is(err, fs.ErrNotExist) {
		logger.Info("inventory config not found, proceeding with defaults", "path", path)
		return &Inventory{Excludes: NewExcludes(nil)}
	}
	logger.Warn("inventory config unreadable, proceeding with defaults", "path", path, "err", err)
	return &Inventory{Excludes: NewExcludes(nil)}
}
