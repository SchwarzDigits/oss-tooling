package inventory

import "testing"

func TestComplianceWorkflowRegex(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
		want bool
	}{
		{
			name: "canonical reusable-workflow reference",
			body: "jobs:\n  compliance:\n    uses: SchwarzDigits/oss-compliance/.github/workflows/compliance.yml@main\n",
			want: true,
		},
		{
			name: "canonical reference with extra leading whitespace",
			body: "jobs:\n  compliance:\n      uses:    SchwarzDigits/oss-compliance/.github/workflows/check.yml@v1\n",
			want: true,
		},
		{
			name: "self-reference using relative path inside oss-compliance repo",
			body: "jobs:\n  test:\n    uses: ./.github/workflows/internal.yml\n",
			want: false,
		},
		{
			name: "comment that mentions the org/repo but no uses directive",
			body: "# We rely on SchwarzDigits/oss-compliance for license checks.\njobs:\n  hello: {}\n",
			want: false,
		},
		{
			name: "uses directive with a different repo",
			body: "jobs:\n  x:\n    uses: actions/checkout@v4\n",
			want: false,
		},
		{
			name: "uses directive that mentions oss-compliance only in repo name not path",
			body: "jobs:\n  x:\n    uses: SchwarzDigits/oss-compliance@main\n",
			want: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := complianceWorkflowRE.MatchString(tc.body)
			if got != tc.want {
				t.Fatalf("complianceWorkflowRE.MatchString = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyOrgDefaults(t *testing.T) {
	t.Parallel()

	repos := []Repository{
		{Name: ".github", Visibility: "public", HasSecurity: true, HasCodeOfConduct: true},
		{Name: "own-policy", Visibility: "public", HasSecurity: true},
		{Name: "bare", Visibility: "public"},
	}
	applyOrgDefaults(repos)

	own := repos[1]
	if !own.HasSecurity || !own.HasCodeOfConduct || len(own.CommunityFilesFromOrg) != 1 || own.CommunityFilesFromOrg[0] != communityCodeOfConduct {
		t.Errorf("own-policy: got %+v", own)
	}
	bare := repos[2]
	if !bare.HasSecurity || !bare.HasCodeOfConduct || bare.HasContributing || len(bare.CommunityFilesFromOrg) != 2 {
		t.Errorf("bare: got %+v", bare)
	}
	if len(repos[0].CommunityFilesFromOrg) != 0 {
		t.Errorf(".github itself should inherit nothing: %+v", repos[0])
	}
}

func TestApplyOrgDefaults_PrivateDotGithubIsIgnored(t *testing.T) {
	t.Parallel()

	repos := []Repository{
		{Name: ".github", Visibility: "private", HasSecurity: true},
		{Name: "bare", Visibility: "public"},
	}
	applyOrgDefaults(repos)
	if repos[1].HasSecurity {
		t.Errorf("a private .github repository provides no defaults: %+v", repos[1])
	}
}
