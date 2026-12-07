package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gogithub "github.com/google/go-github/v66/github"
)

// Sources of default-branch protection, as recorded in BranchProtectionResult.
const (
	// ProtectionRuleset: at least one active ruleset, of the repository or
	// the organization, has rules for the branch.
	ProtectionRuleset = "ruleset"
	// ProtectionBranchRule: GitHub marks the branch protected, and no ruleset
	// applies, so a branch protection rule does.
	ProtectionBranchRule = "branch_rule"
)

// BranchProtectionResult is the fail-soft return from GetDefaultBranchProtection.
// Source names what protects the branch and is empty when nothing does.
// ErrMessage is empty unless a lookup failed.
type BranchProtectionResult struct {
	Protected  bool
	Source     string
	ErrMessage string
}

// GetDefaultBranchProtection reports whether the default branch is protected,
// by a ruleset or a branch protection rule.
//
// It uses two endpoints that need read access only: "Get a branch", whose
// protected flag is set by branch protection rules and rulesets alike, and
// "Get rules for a branch", which returns the rules of every active ruleset
// that applies, including organization rulesets. The endpoint for the branch
// protection rule itself needs admin rights, which an inventory token should
// not have.
//
// It is fail-soft: per-repo errors are returned as data, never as a Go error.
func GetDefaultBranchProtection(ctx context.Context, c *gogithub.Client, owner, repo, branch string) BranchProtectionResult {
	if branch == "" {
		return BranchProtectionResult{ErrMessage: "no default branch"}
	}

	b, err := WithRetry(ctx, func(ctx context.Context) (*gogithub.Branch, error) {
		b, _, err := c.Repositories.GetBranch(ctx, owner, repo, branch, 1)
		return b, err
	})
	if err != nil {
		return BranchProtectionResult{ErrMessage: lookupError("branch", err)}
	}
	protected := b.GetProtected()

	// Decoded by hand: only the rule types matter here, and go-github's
	// RepositoryRule decoder panics on rules it does not expect.
	rules, err := WithRetry(ctx, func(ctx context.Context) ([]branchRule, error) {
		u := fmt.Sprintf("repos/%s/%s/rules/branches/%s", owner, repo, url.PathEscape(branch))
		req, err := c.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		var rules []branchRule
		_, err = c.Do(ctx, req, &rules)
		return rules, err
	})
	if err != nil && !rulesetsUnavailable(err) {
		// The answer from the branch is still worth keeping.
		return BranchProtectionResult{Protected: protected, ErrMessage: lookupError("rules", err)}
	}

	switch {
	case len(rules) > 0:
		return BranchProtectionResult{Protected: true, Source: ProtectionRuleset}
	case protected:
		return BranchProtectionResult{Protected: true, Source: ProtectionBranchRule}
	}
	return BranchProtectionResult{}
}

// branchRule is the part of a rule from "Get rules for a branch" that is used.
type branchRule struct {
	Type string `json:"type"`
}

// rulesetsUnavailable reports whether GitHub refused the rules lookup because
// the plan has no rulesets for this repository: private repositories on
// GitHub Free. No ruleset can apply then, so this is an answer, not an error.
func rulesetsUnavailable(err error) bool {
	var ghErr *gogithub.ErrorResponse
	return errors.As(err, &ghErr) && ghErr.Response != nil &&
		ghErr.Response.StatusCode == http.StatusForbidden &&
		strings.Contains(ghErr.Message, "Upgrade to GitHub Pro")
}

func lookupError(what string, err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "context canceled"
	}
	var ghErr *gogithub.ErrorResponse
	if errors.As(err, &ghErr) && ghErr.Response != nil {
		return fmt.Sprintf("%s lookup: HTTP %d", what, ghErr.Response.StatusCode)
	}
	return fmt.Sprintf("%s lookup: %v", what, err)
}
