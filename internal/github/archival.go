package github

import (
	"context"
	"strings"

	gogithub "github.com/google/go-github/v66/github"
)

// ArchivalTitlePrefix starts the title of every archival announcement,
// "Planned archival of this repository on 2027-01-15".
const ArchivalTitlePrefix = "Planned archival of this repository"

// ArchivalIssue is the announcement of a repository's archival, an issue in
// the repository itself.
type ArchivalIssue struct {
	Number int
	URL    string
	Author string
	Closed bool
	// Replies lists who commented, apart from the issue's author and bots,
	// in order, each once.
	Replies []string
}

// FindArchivalIssue returns the newest archival announcement of the
// repository, or nil when there is none. It looks at the 100 newest
// issues, open and closed.
func FindArchivalIssue(ctx context.Context, c *gogithub.Client, owner, repo string) (*ArchivalIssue, error) {
	issues, err := WithRetry(ctx, func(ctx context.Context) ([]*gogithub.Issue, error) {
		is, _, err := c.Issues.ListByRepo(ctx, owner, repo, &gogithub.IssueListByRepoOptions{
			State: "all", Sort: "created", Direction: "desc", ListOptions: gogithub.ListOptions{PerPage: 100},
		})
		return is, err
	})
	if err != nil {
		return nil, err
	}
	for _, is := range issues {
		if is.IsPullRequest() || !strings.HasPrefix(is.GetTitle(), ArchivalTitlePrefix) {
			continue
		}
		out := &ArchivalIssue{
			Number: is.GetNumber(),
			URL:    is.GetHTMLURL(),
			Author: is.GetUser().GetLogin(),
			Closed: is.GetState() == "closed",
		}
		if is.GetComments() == 0 {
			return out, nil
		}
		comments, err := WithRetry(ctx, func(ctx context.Context) ([]*gogithub.IssueComment, error) {
			cs, _, err := c.Issues.ListComments(ctx, owner, repo, is.GetNumber(), &gogithub.IssueListCommentsOptions{
				ListOptions: gogithub.ListOptions{PerPage: 100},
			})
			return cs, err
		})
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, cm := range comments {
			login := cm.GetUser().GetLogin()
			if login == "" || strings.EqualFold(login, out.Author) || cm.GetUser().GetType() == "Bot" || seen[login] {
				continue
			}
			seen[login] = true
			out.Replies = append(out.Replies, login)
		}
		return out, nil
	}
	return nil, nil
}

// CloseArchivalIssue comments on the announcement and closes it as done.
func CloseArchivalIssue(ctx context.Context, c *gogithub.Client, owner, repo string, number int, comment string) error {
	if _, _, err := c.Issues.CreateComment(ctx, owner, repo, number, &gogithub.IssueComment{Body: &comment}); err != nil {
		return err
	}
	_, _, err := c.Issues.Edit(ctx, owner, repo, number, &gogithub.IssueRequest{
		State: gogithub.String("closed"), StateReason: gogithub.String("completed"),
	})
	return err
}

// ArchiveRepository archives the repository. It is read-only afterwards,
// its issues included.
func ArchiveRepository(ctx context.Context, c *gogithub.Client, owner, repo string) error {
	_, _, err := c.Repositories.Edit(ctx, owner, repo, &gogithub.Repository{Archived: gogithub.Bool(true)})
	return err
}

// CreateIssue opens an issue and returns its address.
func CreateIssue(ctx context.Context, c *gogithub.Client, owner, repo, title, body string) (string, error) {
	is, _, err := c.Issues.Create(ctx, owner, repo, &gogithub.IssueRequest{Title: &title, Body: &body})
	if err != nil {
		return "", err
	}
	return is.GetHTMLURL(), nil
}
