package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	gogithub "github.com/google/go-github/v66/github"
)

// Ruleset is a repository ruleset as the REST API returns it. Conditions,
// bypass actors and rules stay raw: go-github's rule decoder panics on rule
// types it does not know, and an update has to keep the rules of a ruleset
// as they are.
type Ruleset struct {
	ID           int64             `json:"id,omitempty"`
	Name         string            `json:"name"`
	Target       string            `json:"target,omitempty"`
	SourceType   string            `json:"source_type,omitempty"`
	Enforcement  string            `json:"enforcement"`
	BypassActors json.RawMessage   `json:"bypass_actors,omitempty"`
	Conditions   json.RawMessage   `json:"conditions,omitempty"`
	Rules        []json.RawMessage `json:"rules,omitempty"`
}

// RepoRulesetByName returns the repository's own ruleset with this name, or
// nil when it has none. Rulesets of the organization do not count. The list
// endpoint leaves out the rules, so the ruleset is fetched once more.
func RepoRulesetByName(ctx context.Context, c *gogithub.Client, owner, repo, name string) (*Ruleset, error) {
	list, err := WithRetry(ctx, func(ctx context.Context) ([]Ruleset, error) {
		var list []Ruleset
		err := do(ctx, c, http.MethodGet, fmt.Sprintf("repos/%s/%s/rulesets?includes_parents=false&per_page=100", owner, repo), nil, &list)
		return list, err
	})
	if err != nil {
		return nil, err
	}
	for _, rs := range list {
		if rs.Name != name || (rs.SourceType != "" && rs.SourceType != "Repository") {
			continue
		}
		return WithRetry(ctx, func(ctx context.Context) (*Ruleset, error) {
			var full Ruleset
			err := do(ctx, c, http.MethodGet, fmt.Sprintf("repos/%s/%s/rulesets/%d", owner, repo, rs.ID), nil, &full)
			return &full, err
		})
	}
	return nil, nil
}

// CreateRepoRuleset creates a ruleset in the repository. It is not retried:
// a retry after a lost answer would fail on the name, which must be unique.
func CreateRepoRuleset(ctx context.Context, c *gogithub.Client, owner, repo string, rs Ruleset) error {
	return do(ctx, c, http.MethodPost, fmt.Sprintf("repos/%s/%s/rulesets", owner, repo), rs, nil)
}

// UpdateRepoRuleset changes the given fields of a repository ruleset, e.g.
// {"enforcement": "active"}. Fields left out stay as they are.
func UpdateRepoRuleset(ctx context.Context, c *gogithub.Client, owner, repo string, id int64, fields map[string]any) error {
	return do(ctx, c, http.MethodPut, fmt.Sprintf("repos/%s/%s/rulesets/%d", owner, repo, id), fields, nil)
}

func do(ctx context.Context, c *gogithub.Client, method, path string, body, out any) error {
	req, err := c.NewRequest(method, path, body)
	if err != nil {
		return err
	}
	_, err = c.Do(ctx, req, out)
	return err
}
