# oss-tooling

Tooling for the Schwarz Digits open-source compliance program.

This repository contains the command-line tools and GitHub Actions workflows
that we use to maintain transparency, license compliance, and security
hygiene across our open-source organizations on GitHub
(`SchwarzDigits`, `SchwarzIT`, `siegelkern`).

## Status

Early development. The first focus is a repository inventory tool that
enumerates our open-source repositories and records their metadata,
license status, and key compliance signals.

## Components

| Component | Description |
|-----------|-------------|
| `cmd/osstool` | Command-line entry point |
| `internal/inventory` | Repository enumeration and metadata collection |
| `internal/github` | GitHub API client (GraphQL-first) |
| `internal/protect` | Baseline protection of default branches |
| `internal/archive` | Archival announcements and due archivals |

More components will be added over time.

## Usage

The tool is intended to run via GitHub Actions for production runs and
locally for development. Local execution requires Go 1.23+ and a GitHub
personal access token in `GITHUB_TOKEN`.

```bash
make build
export GITHUB_TOKEN=ghp_xxx

# Collect repositories using the orgs listed in config/inventory.yml
# (copy config/inventory.example.yml to start one)
./bin/osstool inventory run

# Or override the config and pass orgs on the command line
./bin/osstool inventory run --orgs SchwarzDigits,SchwarzIT

# Generate a Markdown summary from the latest output
./bin/osstool inventory report

# Generate a report that also calls out what changed since a previous
# snapshot (file or directory of per-org JSON files):
./bin/osstool inventory report \
  --input ./output/latest \
  --diff-from ./output/2026-04-30 \
  --output ./output/summary.md

# List the repos that became public since a previous snapshot, as
# issues to open (JSON: repo, title, Markdown body with a checklist)
./bin/osstool inventory public-alerts \
  --from ./output/2026-04-30 \
  --to ./output/latest

# Compare two snapshots directly and emit a Markdown diff
./bin/osstool inventory diff \
  --from ./output/2026-04-30 \
  --to ./output/latest \
  --output ./output/diff.md
```

Output layout:

```
output/
├── 2026-04-30/
│   ├── SchwarzDigits.json
│   └── SchwarzIT.json
└── latest/
    ├── SchwarzDigits.json
    └── SchwarzIT.json
output/summary.md   # produced by `inventory report`
```

The nightly run lives in the private `oss-inventory` repository
(`.github/workflows/inventory.yml` there), as do the protection and
archival runs: their data names private repositories, and their GitHub
App may change every repository. That repository belongs to the
organization `schwarzdigits-ospo`, which holds only the program's own
private repositories, so that their Actions minutes do not compete with
any team's. It collects one organization per job
with that app, scoped down to read access, and writes the snapshot, the
report and its issues to `oss-inventory` with the workflow's own token;
no personal token is involved. It keeps every snapshot and report of the
last 30 days and, from before, the first of each month; the git history
keeps the rest. `reports/latest.md` is always the newest report.

Lookup warnings about private repositories are logged at debug level, so
that a run in a public repository, a local one shared for help say,
does not name them.

The per-repo JSON schema includes a `compliance_checks` object (with
`secrets_vuln` and `license` sub-objects, each carrying `status`,
`completed_at`, and `url`) and a likely-owner hint (`likely_owner`,
`likely_owner_source`). All optional fields use `omitempty`, so older
snapshots that predate a field still parse cleanly; missing fields
default to zero values.

Snapshots written by earlier versions of this tool used five flat
`last_compliance_run_*` fields instead of `compliance_checks`. The
diff command silently skips per-check transitions when one side of
the comparison lacks `compliance_checks` — a one-time silent
boundary on the upgrade.

### Configuration

`osstool` reads `config/inventory.yml` by default; `--config <path>`
points it elsewhere. The file says which orgs are scanned, which repos
are excluded, and holds the decisions the report takes into account.
This repository has no real configuration, only
[`config/inventory.example.yml`](config/inventory.example.yml): a real
one belongs in the repository that runs the tool, because its decisions
may name private repositories. For Schwarz Digits that is the private
`oss-inventory` repository; its history up to 2026-12-14 is in this
repository's history of `config/inventory.yml`.

```yaml
orgs:
  - example-org
excludes:
  - "*/.github"                      # any-org pattern
  - example-org/compliance-workflows # exact org/name pattern
keep:
  example-org/geodata: Data published once a year.
archive_announced:
  example-org/old-library: 2027-01-15
licenses_approved:
  example-org/server: AGPL-3.0
protection_exempt:
  example-org/mirror: Force-pushed by the mirror job.
```

`orgs` are the default list scanned by `osstool inventory run`; the
`--orgs` CLI flag overrides them. `excludes` lists repos that aren't
meaningful subjects of compliance reporting (the central workflow
definition, data-only repos, the org `.github` repo). Two pattern forms
are supported: `<org>/<name>` for an exact match and `*/<name>` to match
a name across any org. Comparisons are case-sensitive.

The CLI works without the file present — a missing config is logged and
treated as "no defaults", in which case `--orgs` becomes mandatory.

`licenses_approved` maps `<org>/<repo>` to the license ID approved for
it, as GitHub reports it (`GPL-3.0`, or `NOASSERTION` for a text GitHub
does not recognize). With `--license-classifications`, the report judges
each own public repo's license by the classifications the compliance
workflow uses for dependencies (`license-classifications.yml` of
oss-compliance; the nightly workflow downloads the `v1` version):
permissive and public-domain licenses are fine, forbidden ones never,
anything else needs an approval for that exact license. A change of
license therefore asks again.

`archive_announced` maps `<org>/<repo>` to the date its archival was
announced to the owners for. Until then the report shows the repo as
announced instead of asking for a decision; from that date on it asks to
archive it. A repo can't be both kept and announced.

`protection_exempt` maps `<org>/<repo>` to the reason `osstool protect`
leaves the repo's default branch alone (see below). The report then
lists no unprotected default branch for it.

`keep` maps `<org>/<repo>` to the reason a stale repo stays unarchived.
The report lists those repos with their reason under **Kept on purpose**
instead of among the archive candidates. `inventory report` reads the
same file (`--config`).

Excluded repos are dropped at collection time, so they never appear in
the per-org JSON snapshots or the report. Snapshots taken before a repo
was added to the excludes will still contain it; the diff sub-command
will surface the one-time disappearance as a "Repositories removed" entry.

### Became public

Besides the report, the nightly workflow opens an issue in
`oss-inventory` for every repo that became public since the previous
snapshot, added as public or made public (forks and archived repos left
out): "Became public: <org>/<repo>". It lists what the inventory knows,
owner, license verdict, README, security policy, compliance workflow,
branch protection, and a checklist to work through before closing it.
An issue opens once per repo; if a repo is published again after its
issue was closed, the issue reopens. Owners are named in backticks, not
mentioned, as they may not see the private repository.

### Report sections

The report answers "is there anything to do?" at a glance and folds the
details away (`<details>`), in this order:

1. **Title and summary line:** the snapshot's date, the number of
   to-dos, new public repos and the state of the compliance checks;
   with `--archive-url`, links to the previous report and the data.
2. **To do:** what someone has to decide or change, most urgent first,
   each with the repos concerned and the next step: compliance checks
   that need attention, repos that became public, public repos without
   a LICENSE, licenses that are forbidden, need approval or are not
   recognized, repos without a protected default branch or a security
   policy (per organization), and stale repos by kind of decision.
   Empty means nothing to do.
3. **Status:** one row per measure, one column per organization, with
   ✅ (all), 🟡 (some) or 🔴 (under a quarter).
4. **Since <date>** (with `--diff-from`): the changes in a few lines,
   the full diff folded.
5. **Compliance checks:** one sentence; the table per repo is folded
   when all are green.
6. **Next to onboard:** the five most-starred repos without the
   workflow, with their activity, the rest folded.
7. **Archive candidates**, the repos that turn stale within three
   months, and the repos kept on purpose.
8. Folded: the inventory of all repos, languages and stars, and how to
   read the report.

The status table and most to-dos cover **own public repos**: public and
not a fork, and active, i.e. with activity in the last 12 months. Private repos
publish nothing, and forks carry code whose findings we cannot fix; both
still appear in the inventory and the archive candidates. Compliance
checks count every repo with the workflow. Ages and the stale cutoff are
measured from the time the snapshot was collected.

**Activity** is the newer of the last commit a person made on the
default branch (among the last 100) and the latest release. Bot commits
(Dependabot, Renovate, GitHub Actions, any `[bot]`) and pushes to other
branches do not count: a repo only Dependabot pushes to is not active.
The report grades it 🟢 under 3 months, 🟡 3–9 months, 🟠 9–12 months
(stale soon, listed under the archive candidates as an early warning),
🔴 over 12 months (stale), and marks with 🤖 a repo pushed to well after
its last activity. A stale repo without activity for two years is to be
archived: a public one after an announcement with a deadline, with a
README note first from 25 stars, a private one after a note to the last
committer. Between one and two years, the owners are asked first.
Snapshots taken before these fields existed fall back to the push date.

Archived repos are collected, so that the per-org table counts them and
the diff can tell an archived repo from a deleted one, but they are not
enriched and appear in no other section.

Community health files (`SECURITY`, `CONTRIBUTING`, `CODE_OF_CONDUCT`)
count wherever GitHub looks for them: the repo root, `.github/` and
`docs/`, and otherwise the organization's public `.github` repository.
`community_files_from_org` in the snapshot names the files a repo
inherits.

Default-branch protection is read with endpoints that need read access
only: the branch's `protected` flag and the rules of the active rulesets
for the branch, organization rulesets included. `branch_protection_source`
is `ruleset` or `branch_rule`. Private repos on GitHub Free have no
rulesets; that counts as "no rulesets", not as an error.

With `--diff-from`, the report says what changed since that snapshot.
Repos added as public or made public become a to-do: nobody has reviewed
what they publish yet. The nightly workflow compares with the newest
snapshot of an earlier day.

The central Compliance workflow has three jobs:
`secret-and-vuln-scan`, `decide-ort`, and `license-and-sbom`. Only
the first and third are real compliance checks; `decide-ort` is a
routing job that decides whether ORT (the license analyzer) needs
to run for the current trigger. Because ORT skips on doc-only
pushes, reading just the workflow's top-level `conclusion` would
report green when no license analysis happened — masking real
violations. The inventory therefore tracks each check's most recent
*meaningful* run independently (skipping `conclusion: skipped`)
and surfaces them in separate columns of the **Compliance checks**
table. A license check older than 10 days counts as a problem: the
weekly schedule has stopped.

A check shows `– never` when no meaningful run has occurred within
the lookback window — distinct from `❌ failure`. The lookback uses
two phases: first the latest 30 runs of the Compliance workflow
unfiltered, then (for the license check only, if still empty) one
fallback to the most recent `event=schedule` run. The cron is the
floor on freshness because it forces a full ORT execution every
Sunday. For newly-onboarded repos `– never` is normal until the
schedule fires. If a long-running repo shows `– never` for license,
it means the cron itself is broken or `decide-ort` is failing on
the scheduled trigger — investigate the workflow configuration.

Note on terminology: the **LICENSE** row of the status table tracks
presence of a `LICENSE` file in each repo (static metadata). The
**Licenses (ORT)** column of the compliance checks tracks ORT runtime
analysis of dependency licenses (per-run signal). They share the
word "license" but answer different questions; both are surfaced
because both are required for compliance.

The "Owner" column attributes a repo first to a CODEOWNERS file and
otherwise to the dominant non-bot author in the last 100 commits on the
default branch, with a fallback to commits 101-200 if the first 100 are
bot-only (marked **(committer)**). The
underlying `LikelyOwnerSource` field on the JSON snapshot is one of
`codeowners`, `top_committer_recent`, or empty (renaming the older
`top_committer_90d` value — readers handling old snapshots can treat
any `top_committer_*` value as the same source class).

### Protecting default branches

`osstool protect` gives every public repository of the organizations that
is neither archived nor a fork a repository ruleset named **OSS baseline**.
It blocks force pushes to the default branch and its deletion, and does
nothing else: no required reviews, no required checks. Owners add what
their project needs in rulesets of their own; rules add up, and the
strictest applies. Organization rulesets would do this centrally, but
GitHub offers them on the Team and Enterprise plans only.

```bash
# What would change, with a read-only token
./bin/osstool protect --dry-run

# Apply, with a token that has "Administration: write"
./bin/osstool protect --orgs SchwarzIT
```

The command touches its own ruleset only, found by name:

- a repository without it gets it;
- where an owner disabled it, it applies again, so switching it off to
  force-push or to rename the default branch lasts until the next run;
- where an owner removed one of its two rules, the rule is added back;
  rules, bypass actors and conditions an owner added stay.

A repository that has to go without it, a mirror that is force-pushed for
instance, belongs in `protection_exempt`. Deleting the ruleset is no way
out: the next run creates it again. Private repositories are skipped,
since GitHub Free enforces no rulesets there.

The nightly run lives in the private `oss-inventory` repository and asks
the app for "Administration: write" only. That permission would also
allow deleting repositories, so it stays out of this public repository
and its logs.

### Archiving stale repositories

A repo without activity for two years is announced, then archived:

```bash
# Open the announcement, an issue in the repo addressed to its owner,
# for six weeks from today (or --date); --dry-run prints it instead.
# Use your own token: the announcement comes from a person.
./bin/osstool archive announce --repo SchwarzIT/some-repo --snapshot ./output/latest

# Once the date has passed: archive what nobody answered for.
./bin/osstool archive due --dry-run
```

`announce` words the issue by the repo's visibility and stars (from 25
stars it offers a note in the README pointing to alternatives) and
prints the line for `archive_announced`. The nightly inventory then reads
the announcement of each announced repo, and the report sorts them:
**answered** (someone other than its author commented, or it was
closed) needs a person to read it and either reply or move the repo to
`keep`; **due** asks to run the archival; **archived** asks to remove
the line from the config.

`archive due` archives a repo only when its date has passed and its
announcement is open and unanswered. It comments on the announcement and
closes it first, since an archived repo's issues are read-only. Starting
it is the approval: in `oss-inventory` the workflow *Archive due repos*
runs it only when someone starts it, with the token of the app that also
protects default branches, which needs "Issues: write" for this.

### Make targets

| Target | Description |
|---|---|
| `make build` | Build the binary at `./bin/osstool` |
| `make test` | Run the Go test suite |
| `make vet` | Run `go vet ./...` |
| `make lint` | Run `golangci-lint run` (requires golangci-lint installed locally) |
| `make run-inventory` | Convenience wrapper around `inventory run` with default orgs |
| `make clean` | Remove `bin/` and `output/` |

## Contributing

Contributions are welcome. Please see [CONTRIBUTING.md](https://github.com/SchwarzDigits/.github/blob/main/CONTRIBUTING.md)
in our `.github` repository for general guidelines, including our
Contributor License Agreement.

## License

Apache License 2.0. See [LICENSE](./LICENSE).
