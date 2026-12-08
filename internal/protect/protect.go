// Package protect gives every own public repository a minimal protection of
// its default branch: a repository ruleset that blocks force pushes to it
// and its deletion. Nothing else: no required reviews, no required checks.
// What owners set up themselves stays untouched; rules add up, and the
// strictest one applies.
package protect

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	gogithub "github.com/google/go-github/v66/github"

	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
)

// RulesetName names the ruleset this package manages. It recognizes its own
// ruleset by this name and touches no other.
const RulesetName = "OSS baseline"

// The rule types of the baseline.
var baselineRules = []string{"deletion", "non_fast_forward"}

// Actions, as reported per repository.
const (
	ActionNone     = ""         // the baseline is in place
	ActionCreate   = "create"   // no baseline ruleset yet
	ActionEnable   = "enable"   // the owner disabled it; it applies again
	ActionComplete = "complete" // a baseline rule was removed; it is added back
	ActionExempt   = "exempt"   // exempt in the config, left alone
)

// Result is the outcome for one repository.
type Result struct {
	Repo   string
	Action string
	Err    error
}

// Protector applies the baseline to the repositories of an organization.
type Protector struct {
	REST *gogithub.Client
	// Exempt maps "<org>/<repo>" to the reason it goes without the baseline.
	Exempt map[string]string
	// DryRun reports what would change and changes nothing.
	DryRun bool
}

// Org applies the baseline to every public repository of the organization
// that is neither archived nor a fork. Forks often have to be force-pushed
// to follow upstream; archived repositories are read-only; private ones get
// no rulesets on GitHub Free. Errors are per repository.
func (p *Protector) Org(ctx context.Context, org string) ([]Result, error) {
	repos, err := publicRepos(ctx, p.REST, org)
	if err != nil {
		return nil, fmt.Errorf("list repositories of %s: %w", org, err)
	}
	var results []Result
	for _, name := range repos {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		results = append(results, p.Repo(ctx, org, name))
	}
	return results, nil
}

// Repo applies the baseline to one repository.
func (p *Protector) Repo(ctx context.Context, owner, name string) Result {
	full := owner + "/" + name
	res := Result{Repo: full}
	if p.exempt(full) {
		res.Action = ActionExempt
		return res
	}
	existing, err := gh.RepoRulesetByName(ctx, p.REST, owner, name, RulesetName)
	if err != nil {
		res.Err = fmt.Errorf("read rulesets: %w", err)
		return res
	}
	action, fields := plan(existing)
	res.Action = action
	if action == ActionNone || p.DryRun {
		return res
	}
	switch action {
	case ActionCreate:
		err = gh.CreateRepoRuleset(ctx, p.REST, owner, name, Baseline())
	default:
		err = gh.UpdateRepoRuleset(ctx, p.REST, owner, name, existing.ID, fields)
	}
	if err != nil {
		res.Err = fmt.Errorf("%s ruleset: %w", action, err)
	}
	return res
}

func (p *Protector) exempt(full string) bool {
	for repo := range p.Exempt {
		if strings.EqualFold(repo, full) {
			return true
		}
	}
	return false
}

// Baseline is the ruleset created in a repository that has none.
func Baseline() gh.Ruleset {
	rules := make([]json.RawMessage, 0, len(baselineRules))
	for _, t := range baselineRules {
		rules = append(rules, rule(t))
	}
	return gh.Ruleset{
		Name:         RulesetName,
		Target:       "branch",
		Enforcement:  "active",
		BypassActors: json.RawMessage(`[]`),
		Conditions:   json.RawMessage(`{"ref_name":{"include":["~DEFAULT_BRANCH"],"exclude":[]}}`),
		Rules:        rules,
	}
}

func rule(typ string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"type":%q}`, typ))
}

// plan decides what to change in an existing baseline ruleset, and returns
// the fields to update. It changes no more than it must: an owner's added
// rules, bypass actors and conditions stay.
func plan(existing *gh.Ruleset) (string, map[string]any) {
	if existing == nil {
		return ActionCreate, nil
	}
	fields := map[string]any{}
	action := ActionNone

	present := map[string]bool{}
	for _, r := range existing.Rules {
		var t struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(r, &t) == nil {
			present[t.Type] = true
		}
	}
	rules := append([]json.RawMessage{}, existing.Rules...)
	for _, t := range baselineRules {
		if !present[t] {
			rules = append(rules, rule(t))
		}
	}
	if len(rules) != len(existing.Rules) {
		fields["rules"] = rules
		action = ActionComplete
	}
	if existing.Enforcement != "active" {
		fields["enforcement"] = "active"
		action = ActionEnable
	}
	return action, fields
}

// publicRepos lists the names of the organization's public repositories
// that are neither archived nor forks, sorted.
func publicRepos(ctx context.Context, c *gogithub.Client, org string) ([]string, error) {
	opts := &gogithub.RepositoryListByOrgOptions{Type: "public", ListOptions: gogithub.ListOptions{PerPage: 100}}
	var names []string
	for {
		type page struct {
			repos []*gogithub.Repository
			next  int
		}
		pg, err := gh.WithRetry(ctx, func(ctx context.Context) (page, error) {
			repos, resp, err := c.Repositories.ListByOrg(ctx, org, opts)
			if err != nil {
				return page{}, err
			}
			return page{repos, resp.NextPage}, nil
		})
		if err != nil {
			return nil, err
		}
		for _, r := range pg.repos {
			if r.GetArchived() || r.GetFork() || r.GetPrivate() {
				continue
			}
			names = append(names, r.GetName())
		}
		if pg.next == 0 {
			break
		}
		opts.Page = pg.next
	}
	sort.Strings(names)
	return names, nil
}
