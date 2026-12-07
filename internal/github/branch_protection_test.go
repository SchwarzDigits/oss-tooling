package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetDefaultBranchProtection(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		protected  bool
		rules      string
		rulesCode  int
		rulesBody  string
		wantProt   bool
		wantSource string
		wantErr    string
	}{
		{name: "nothing", rules: `[]`, wantSource: ""},
		{name: "branch rule", protected: true, rules: `[]`, wantProt: true, wantSource: ProtectionBranchRule},
		{name: "ruleset", protected: true, rules: `[{"type":"pull_request","parameters":{}}]`, wantProt: true, wantSource: ProtectionRuleset},
		{name: "rule without parameters", protected: true, rules: `[{"type":"pull_request"}]`, wantProt: true, wantSource: ProtectionRuleset},
		{name: "rules forbidden keeps the branch flag", protected: true, rulesCode: http.StatusForbidden, rulesBody: `{"message":"no"}`, wantProt: true, wantErr: "rules lookup: HTTP 403"},
		{name: "no rulesets on the plan", protected: true, rulesCode: http.StatusForbidden, rulesBody: `{"message":"Upgrade to GitHub Pro or make this repository public to enable this feature."}`, wantProt: true, wantSource: ProtectionBranchRule},
		{name: "no rulesets on the plan, unprotected", rulesCode: http.StatusForbidden, rulesBody: `{"message":"Upgrade to GitHub Pro or make this repository public to enable this feature."}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/repos/o/r/branches/main"):
					_, _ = fmt.Fprintf(w, `{"name":"main","protected":%t}`, tc.protected)
				case strings.HasSuffix(r.URL.Path, "/repos/o/r/rules/branches/main"):
					if tc.rulesCode != 0 {
						w.WriteHeader(tc.rulesCode)
						_, _ = fmt.Fprint(w, tc.rulesBody)
						return
					}
					_, _ = fmt.Fprint(w, tc.rules)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			clients, err := NewClientsWithBaseURL(context.Background(), "t", srv.URL, nil)
			if err != nil {
				t.Fatalf("clients: %v", err)
			}
			got := GetDefaultBranchProtection(context.Background(), clients.REST, "o", "r", "main")
			if got.Protected != tc.wantProt || got.Source != tc.wantSource || got.ErrMessage != tc.wantErr {
				t.Errorf("got %+v, want protected=%t source=%q err=%q", got, tc.wantProt, tc.wantSource, tc.wantErr)
			}
		})
	}

	t.Run("no default branch", func(t *testing.T) {
		t.Parallel()
		got := GetDefaultBranchProtection(context.Background(), nil, "o", "r", "")
		if got.Protected || got.ErrMessage == "" {
			t.Errorf("got %+v", got)
		}
	})
}
