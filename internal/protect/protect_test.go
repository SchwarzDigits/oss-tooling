package protect

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	gh "github.com/SchwarzDigits/oss-tooling/internal/github"
)

func TestPlan(t *testing.T) {
	t.Parallel()

	raw := func(types ...string) []json.RawMessage {
		var out []json.RawMessage
		for _, t := range types {
			out = append(out, rule(t))
		}
		return out
	}
	cases := []struct {
		name       string
		existing   *gh.Ruleset
		wantAction string
		wantFields []string
		wantRules  int
	}{
		{name: "none", wantAction: ActionCreate},
		{name: "in place", existing: &gh.Ruleset{Enforcement: "active", Rules: raw("deletion", "non_fast_forward")}},
		{name: "owner added a rule", existing: &gh.Ruleset{Enforcement: "active", Rules: raw("deletion", "non_fast_forward", "pull_request")}},
		{name: "disabled", existing: &gh.Ruleset{Enforcement: "disabled", Rules: raw("deletion", "non_fast_forward")},
			wantAction: ActionEnable, wantFields: []string{"enforcement"}},
		{name: "rule removed", existing: &gh.Ruleset{Enforcement: "active", Rules: raw("deletion", "pull_request")},
			wantAction: ActionComplete, wantFields: []string{"rules"}, wantRules: 3},
		{name: "disabled and emptied", existing: &gh.Ruleset{Enforcement: "disabled"},
			wantAction: ActionEnable, wantFields: []string{"enforcement", "rules"}, wantRules: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			action, fields := plan(tc.existing)
			if action != tc.wantAction {
				t.Errorf("action = %q, want %q", action, tc.wantAction)
			}
			if len(fields) != len(tc.wantFields) {
				t.Errorf("fields = %v, want %v", fields, tc.wantFields)
			}
			for _, f := range tc.wantFields {
				if _, ok := fields[f]; !ok {
					t.Errorf("field %q missing in %v", f, fields)
				}
			}
			if tc.wantRules > 0 {
				if got := len(fields["rules"].([]json.RawMessage)); got != tc.wantRules {
					t.Errorf("rules = %d, want %d", got, tc.wantRules)
				}
			}
		})
	}
}

// fakeGitHub serves an organization's repositories and their rulesets, and
// records the writes.
type fakeGitHub struct {
	mu     sync.Mutex
	writes []string
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/orgs/o/repos"):
			if r.URL.Query().Get("type") != "public" {
				t.Errorf("repos listed with type=%q, want public", r.URL.Query().Get("type"))
			}
			_, _ = io.WriteString(w, `[
				{"name":"fresh"},
				{"name":"disabled"},
				{"name":"fine"},
				{"name":"exempt"},
				{"name":"old","archived":true},
				{"name":"fork","fork":true}
			]`)
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/rulesets"):
			if r.URL.Query().Get("includes_parents") != "false" {
				t.Errorf("rulesets listed without includes_parents=false")
			}
			switch {
			case strings.Contains(path, "/disabled/"):
				_, _ = io.WriteString(w, `[{"id":7,"name":"OSS baseline","source_type":"Repository","enforcement":"disabled"}]`)
			case strings.Contains(path, "/fine/"):
				_, _ = io.WriteString(w, `[{"id":8,"name":"Owner rules","source_type":"Repository","enforcement":"active"},{"id":9,"name":"OSS baseline","source_type":"Repository","enforcement":"active"}]`)
			default:
				_, _ = io.WriteString(w, `[{"id":1,"name":"Owner rules","source_type":"Repository","enforcement":"active"}]`)
			}
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repos/o/disabled/rulesets/7"):
			_, _ = io.WriteString(w, `{"id":7,"name":"OSS baseline","enforcement":"disabled","rules":[{"type":"deletion"},{"type":"non_fast_forward"}]}`)
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repos/o/fine/rulesets/9"):
			_, _ = io.WriteString(w, `{"id":9,"name":"OSS baseline","enforcement":"active","rules":[{"type":"deletion"},{"type":"non_fast_forward"}]}`)
		case r.Method == http.MethodPost || r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.writes = append(f.writes, r.Method+" "+strings.TrimPrefix(path, "/")+" "+string(body))
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, path)
			http.NotFound(w, r)
		}
	})
}

func TestProtectorOrg(t *testing.T) {
	t.Parallel()

	for _, dryRun := range []bool{false, true} {
		fake := &fakeGitHub{}
		srv := httptest.NewServer(fake.handler(t))
		clients, err := gh.NewClientsWithBaseURL(context.Background(), "t", srv.URL, nil)
		if err != nil {
			t.Fatalf("clients: %v", err)
		}
		p := &Protector{REST: clients.REST, DryRun: dryRun, Exempt: map[string]string{"O/Exempt": "mirror"}}
		results, err := p.Org(context.Background(), "o")
		srv.Close()
		if err != nil {
			t.Fatalf("Org: %v", err)
		}

		got := map[string]string{}
		for _, r := range results {
			if r.Err != nil {
				t.Errorf("%s: %v", r.Repo, r.Err)
			}
			got[r.Repo] = r.Action
		}
		want := map[string]string{"o/fresh": ActionCreate, "o/disabled": ActionEnable, "o/fine": ActionNone, "o/exempt": ActionExempt}
		if len(got) != len(want) {
			t.Errorf("dry run %t: results %v, want %v", dryRun, got, want)
		}
		for repo, action := range want {
			if got[repo] != action {
				t.Errorf("dry run %t: %s = %q, want %q", dryRun, repo, got[repo], action)
			}
		}

		if dryRun {
			if len(fake.writes) != 0 {
				t.Errorf("dry run wrote: %v", fake.writes)
			}
			continue
		}
		if len(fake.writes) != 2 {
			t.Fatalf("writes = %v, want a create and an update", fake.writes)
		}
		create, enable := fake.writes[1], fake.writes[0]
		if strings.HasPrefix(fake.writes[0], "POST") {
			create, enable = fake.writes[0], fake.writes[1]
		}
		for _, s := range []string{"POST repos/o/fresh/rulesets", `"name":"OSS baseline"`, `"~DEFAULT_BRANCH"`, `"type":"deletion"`, `"type":"non_fast_forward"`, `"enforcement":"active"`, `"bypass_actors":[]`} {
			if !strings.Contains(create, s) {
				t.Errorf("create %q lacks %q", create, s)
			}
		}
		if want := `PUT repos/o/disabled/rulesets/7 {"enforcement":"active"}`; strings.TrimSpace(enable) != want {
			t.Errorf("update = %q, want %q", enable, want)
		}
	}
}
