package inventory

import (
	"testing"
	"time"
)

func TestActivity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 2, 0, 0, 0, time.UTC)
	ago := func(days int) time.Time { return now.Add(-time.Duration(days) * day) }
	cases := []struct {
		name     string
		repo     Repository
		wantLast time.Time
		wantCell string
	}{
		{"old snapshot falls back to the push",
			Repository{PushedAt: ago(10)}, ago(10), "🟢 10 days"},
		{"human commit",
			Repository{PushedAt: ago(1), LastCommitAt: ago(1), LastHumanCommitAt: ago(40)}, ago(40), "🟢 5 weeks"},
		{"release newer than the last human commit",
			Repository{PushedAt: ago(200), LastCommitAt: ago(200), LastHumanCommitAt: ago(400), LatestReleaseAt: ago(200)}, ago(200), "🟡 6 months"},
		{"going stale",
			Repository{PushedAt: ago(300), LastCommitAt: ago(300), LastHumanCommitAt: ago(300)}, ago(300), "🟠 9 months"},
		{"only bots push",
			Repository{PushedAt: ago(2), LastCommitAt: ago(2), LastHumanCommitAt: time.Date(2023, 9, 12, 0, 0, 0, 0, time.UTC)},
			time.Date(2023, 9, 12, 0, 0, 0, 0, time.UTC), "🔴 Sep 2023 🤖"},
		{"bots only in the last 100 commits",
			Repository{PushedAt: ago(2), LastCommitAt: ago(2)}, time.Time{}, "🔴 never 🤖"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.repo.LastActivity(); !got.Equal(tc.wantLast) {
				t.Errorf("LastActivity = %v, want %v", got, tc.wantLast)
			}
			if got := activityCell(tc.repo, now); got != tc.wantCell {
				t.Errorf("activityCell = %q, want %q", got, tc.wantCell)
			}
		})
	}
}

func TestGoingStale(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 2, 0, 0, 0, time.UTC)
	ago := func(days int) time.Time { return now.Add(-time.Duration(days) * day) }
	repo := func(name, vis string, days int) Repository {
		return Repository{FullName: "O/" + name, Name: name, URL: "u/" + name, Visibility: vis,
			PushedAt: ago(days), LastCommitAt: ago(days), LastHumanCommitAt: ago(days)}
	}
	bots := repo("bots", "public", 330)
	bots.PushedAt, bots.LastCommitAt = ago(3), ago(3)
	fork := repo("fork", "public", 300)
	fork.IsFork = true
	repos := []Repository{
		repo("fresh", "public", 100),
		repo("soon", "public", 290),
		repo("private", "private", 350),
		bots,
		fork,
		repo("kept", "public", 300),
		repo("stale", "public", 400),
	}
	names := newNamer(repos)
	got := goingStale(repos, ReportOptions{Keep: map[string]string{"O/kept": "reason"}}, names, now)
	want := "[private](u/private) (11 months, 🔒), [bots](u/bots) (10 months, 🤖), [soon](u/soon) (9 months)"
	if got != want {
		t.Errorf("goingStale =\n%s\nwant\n%s", got, want)
	}
}
