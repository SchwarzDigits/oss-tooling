package github

import (
	"context"
	"fmt"

	"github.com/shurcooL/githubv4"
)

// OrgRepoNode is the per-repository GraphQL node returned by ListOrgRepos.
// Field shapes mirror the GraphQL schema; the inventory package translates
// these into its on-disk Repository struct.
type OrgRepoNode struct {
	Name           string
	NameWithOwner  string
	Description    string
	Visibility     string
	IsArchived     bool
	IsDisabled     bool
	IsFork         bool
	URL            string `graphql:"url"`
	CreatedAt      githubv4.DateTime
	UpdatedAt      githubv4.DateTime
	PushedAt       githubv4.DateTime
	StargazerCount int
	ForkCount      int

	Watchers struct {
		TotalCount int
	}
	Issues struct {
		TotalCount int
	} `graphql:"issues(states: OPEN)"`
	PullRequests struct {
		TotalCount int
	} `graphql:"pullRequests(states: OPEN)"`

	RepositoryTopics struct {
		Nodes []struct {
			Topic struct {
				Name string
			}
		}
	} `graphql:"repositoryTopics(first: 50)"`

	PrimaryLanguage struct {
		Name string
	}

	LicenseInfo struct {
		SpdxID string `graphql:"spdxId"`
		Name   string
	}

	DefaultBranchRef struct {
		Name   string
		Target struct {
			Commit struct {
				Commits30d struct {
					TotalCount int
				} `graphql:"commits30d: history(since: $since30)"`
				Commits90d struct {
					TotalCount int
				} `graphql:"commits90d: history(since: $since90)"`
				Commits365d struct {
					TotalCount int
				} `graphql:"commits365d: history(since: $since365)"`
				Authors90d struct {
					Nodes []struct {
						Author struct {
							User struct {
								Login string
							}
						}
					}
				} `graphql:"authors90d: history(since: $since90, first: 50)"`
				// The last 100 commits, newest first, to find the last
				// one a person made rather than a bot.
				Recent struct {
					Nodes []RecentCommit
				} `graphql:"recent: history(first: 100)"`
			} `graphql:"... on Commit"`
		}
	}

	LatestRelease *struct {
		PublishedAt githubv4.DateTime
	}

	RootTree struct {
		Tree struct {
			Entries []struct {
				Name string
				Type string
			}
		} `graphql:"... on Tree"`
	} `graphql:"rootTree: object(expression: \"HEAD:\")"`

	// GitHub also looks for community health files in .github/ and docs/.
	DotGithubTree struct {
		Tree struct {
			Entries []struct {
				Name string
				Type string
			}
		} `graphql:"... on Tree"`
	} `graphql:"dotGithubTree: object(expression: \"HEAD:.github\")"`

	DocsTree struct {
		Tree struct {
			Entries []struct {
				Name string
				Type string
			}
		} `graphql:"... on Tree"`
	} `graphql:"docsTree: object(expression: \"HEAD:docs\")"`

	Workflows struct {
		Tree struct {
			Entries []struct {
				Name   string
				Object struct {
					Blob struct {
						Text     string
						IsBinary bool
					} `graphql:"... on Blob"`
				}
			}
		} `graphql:"... on Tree"`
	} `graphql:"workflows: object(expression: \"HEAD:.github/workflows\")"`
}

// RecentCommit is one commit of a default branch's recent history.
type RecentCommit struct {
	CommittedDate githubv4.DateTime
	Author        struct {
		Name string
		User struct {
			Login string
		}
	}
}

// IsBot reports whether a bot made the commit: Dependabot, Renovate,
// GitHub Actions or any other "[bot]" account.
func (c RecentCommit) IsBot() bool {
	if c.Author.User.Login != "" {
		return isBot(c.Author.User.Login)
	}
	return isBot(c.Author.Name)
}

// orgReposQuery is the paginated GraphQL query used by ListOrgRepos. It
// fetches up to pageSize non-locked repositories per page, archived ones
// included: the report counts them, and the diff needs them to tell an
// archived repository from a deleted one.
type orgReposQuery struct {
	Organization struct {
		Repositories struct {
			PageInfo struct {
				HasNextPage bool
				EndCursor   githubv4.String
			}
			Nodes []OrgRepoNode
		} `graphql:"repositories(first: $pageSize, after: $cursor, isLocked: false, orderBy: {field: NAME, direction: ASC})"`
	} `graphql:"organization(login: $org)"`
	RateLimit struct {
		Remaining int
		ResetAt   githubv4.DateTime
		Cost      int
	}
}

// ListOrgRepos paginates through every non-locked repository, archived or not,
// owned by org and returns the GraphQL nodes verbatim. Caller is responsible
// for translating to the on-disk Repository struct.
func (c *Clients) ListOrgRepos(ctx context.Context, org string, since30, since90, since365 githubv4.GitTimestamp) ([]OrgRepoNode, error) {
	const pageSize = 25
	var (
		out    []OrgRepoNode
		cursor *githubv4.String
	)

	for {
		vars := map[string]any{
			"org":      githubv4.String(org),
			"cursor":   cursor,
			"pageSize": githubv4.Int(pageSize),
			"since30":  since30,
			"since90":  since90,
			"since365": since365,
		}

		page, err := WithRetry(ctx, func(ctx context.Context) (orgReposQuery, error) {
			var q orgReposQuery
			if err := c.GQL.Query(ctx, &q, vars); err != nil {
				return orgReposQuery{}, err
			}
			return q, nil
		})
		if err != nil {
			return nil, fmt.Errorf("graphql org repos for %q: %w", org, err)
		}

		out = append(out, page.Organization.Repositories.Nodes...)

		if !page.Organization.Repositories.PageInfo.HasNextPage {
			break
		}
		c := page.Organization.Repositories.PageInfo.EndCursor
		cursor = &c
	}

	return out, nil
}
