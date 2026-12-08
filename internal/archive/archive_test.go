package archive

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
	"github.com/SchwarzDigits/oss-tooling/internal/inventory"
)

func TestBody(t *testing.T) {
	t.Parallel()

	date := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	commit := time.Date(2024, 9, 16, 0, 0, 0, 0, time.UTC)
	popular := inventory.Repository{Visibility: "public", Stars: 214, OpenIssues: 15, OpenPRs: 10,
		LikelyOwner: "@SchwarzIT/go-template", LikelyOwnerSource: "codeowners",
		LastCommitAt: commit, LastHumanCommitAt: commit}
	got := Body(popular, date)
	for _, want := range []string{
		"Hi @SchwarzIT/go-template,\n\n",
		"cleaning up inactive public repositories. This repository has had no commits since 2024-09-16, so we plan to **archive it on 2027-01-15**.",
		"Clones, links and raw file URLs keep working",
		"With 214 stars, 15 open issues and 10 open pull requests, this is one of our more visible repositories. Do you want to (a) keep maintaining it, in which case we would also connect it to our central compliance checks, or (b) archive it with a note in the README",
		"please comment here before 2027-01-15",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("popular body lacks %q:\n%s", want, got)
		}
	}

	small := inventory.Repository{Visibility: "public", Stars: 6, LikelyOwner: "Asmeili", UsesComplianceWorkflow: true,
		LastCommitAt: commit, LastHumanCommitAt: commit, LatestReleaseAt: commit.AddDate(-1, 0, 0)}
	got = Body(small, date)
	for _, want := range []string{
		"Hi @Asmeili,",
		"no commits since 2024-09-16 and no release since 2023-09-16",
		"Is it still maintained? If so, please comment here before 2027-01-15 and we will keep it active. Otherwise",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("small body lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "compliance checks") {
		t.Errorf("a repo with the workflow needs no connecting:\n%s", got)
	}

	private := inventory.Repository{Visibility: "private", Stars: 100, LastCommitAt: commit, LastHumanCommitAt: commit}
	got = Body(private, date)
	for _, want := range []string{"Hi,\n\n", "cleaning up inactive repositories.", "keeps the repository and its history", "Is it still maintained?"} {
		if !strings.Contains(got, want) {
			t.Errorf("private body lacks %q:\n%s", want, got)
		}
	}
	if Title(date) != "Planned archival of this repository on 2027-01-15" {
		t.Errorf("Title = %q", Title(date))
	}
}

// fakeGitHub serves repositories with announcements and records writes.
type fakeGitHub struct {
	mu     sync.Mutex
	writes []string
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	issue := func(n int, state string, comments int) string {
		return `[{"number":` + itoa(n) + `,"title":"Planned archival of this repository on 2027-01-15","state":"` + state +
			`","comments":` + itoa(comments) + `,"html_url":"u/` + itoa(n) + `","user":{"login":"committee"}},` +
			`{"number":99,"title":"Something else","state":"open","user":{"login":"x"}}]`
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.writes = append(f.writes, r.Method+" "+strings.TrimPrefix(p, "/")+" "+strings.TrimSpace(string(body)))
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{}`)
			return
		}
		switch {
		case strings.HasSuffix(p, "/repos/o/gone"):
			_, _ = io.WriteString(w, `{"archived":true}`)
		case strings.HasPrefix(p, "/repos/o/") && strings.Count(p, "/") == 3:
			_, _ = io.WriteString(w, `{"archived":false}`)
		case strings.HasSuffix(p, "/repos/o/silent/issues"):
			_, _ = io.WriteString(w, issue(1, "open", 1))
		case strings.HasSuffix(p, "/repos/o/silent/issues/1/comments"):
			_, _ = io.WriteString(w, `[{"user":{"login":"committee"}},{"user":{"login":"dependabot[bot]","type":"Bot"}}]`)
		case strings.HasSuffix(p, "/repos/o/objected/issues"):
			_, _ = io.WriteString(w, issue(2, "open", 2))
		case strings.HasSuffix(p, "/repos/o/objected/issues/2/comments"):
			_, _ = io.WriteString(w, `[{"user":{"login":"alice"}},{"user":{"login":"alice"}}]`)
		case strings.HasSuffix(p, "/repos/o/closed/issues"):
			_, _ = io.WriteString(w, issue(3, "closed", 0))
		case strings.HasSuffix(p, "/repos/o/unannounced/issues"):
			_, _ = io.WriteString(w, `[]`)
		default:
			t.Errorf("unexpected GET %s", p)
			http.NotFound(w, r)
		}
	})
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestDue(t *testing.T) {
	t.Parallel()

	past := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	announced := map[string]time.Time{
		"o/silent": past, "o/objected": past, "o/closed": past, "o/unannounced": past, "o/gone": past,
		"o/later":     past.AddDate(0, 2, 0),
		"other/thing": past,
	}
	now := past.Add(26 * time.Hour)

	for _, dryRun := range []bool{true, false} {
		fake := &fakeGitHub{}
		srv := httptest.NewServer(fake.handler(t))
		clients, err := gh.NewClientsWithBaseURL(context.Background(), "t", srv.URL, nil)
		if err != nil {
			t.Fatalf("clients: %v", err)
		}
		a := &Archiver{REST: clients.REST, DryRun: dryRun, Now: now}
		results := a.Due(context.Background(), "O", announced)
		srv.Close()

		got := map[string]string{}
		for _, r := range results {
			if r.Err != nil {
				t.Errorf("%s: %v", r.Repo, r.Err)
			}
			got[r.Repo] = r.Outcome
		}
		silent := OutcomeArchived
		if dryRun {
			silent = OutcomeWould
		}
		want := map[string]string{
			"o/silent": silent, "o/objected": OutcomeAnswered, "o/closed": OutcomeAnswered,
			"o/unannounced": OutcomeNoIssue, "o/gone": OutcomeDone, "o/later": OutcomeNotDue,
		}
		if len(got) != len(want) {
			t.Errorf("dry run %t: got %v, want %v", dryRun, got, want)
		}
		for repo, o := range want {
			if got[repo] != o {
				t.Errorf("dry run %t: %s = %q, want %q", dryRun, repo, got[repo], o)
			}
		}

		if dryRun {
			if len(fake.writes) != 0 {
				t.Errorf("dry run wrote %v", fake.writes)
			}
			continue
		}
		if len(fake.writes) != 3 ||
			!strings.HasPrefix(fake.writes[0], "POST repos/o/silent/issues/1/comments") ||
			!strings.Contains(fake.writes[1], `PATCH repos/o/silent/issues/1 {"state":"closed","state_reason":"completed"}`) ||
			fake.writes[2] != `PATCH repos/o/silent {"archived":true}` {
			t.Errorf("writes = %q, want comment, close, archive in that order", fake.writes)
		}
	}
}
