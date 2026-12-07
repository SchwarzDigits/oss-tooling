package github

import "testing"

func TestRecentCommitIsBot(t *testing.T) {
	t.Parallel()

	commit := func(login, name string) RecentCommit {
		var c RecentCommit
		c.Author.User.Login = login
		c.Author.Name = name
		return c
	}
	cases := []struct {
		c    RecentCommit
		want bool
	}{
		{commit("alice", "Alice"), false},
		{commit("", "Alice without account"), false},
		{commit("dependabot[bot]", "dependabot[bot]"), true},
		{commit("", "github-actions[bot]"), true},
		{commit("renovate", "Renovate"), true},
	}
	for _, tc := range cases {
		if got := tc.c.IsBot(); got != tc.want {
			t.Errorf("IsBot(%+v) = %t, want %t", tc.c.Author, got, tc.want)
		}
	}
}
