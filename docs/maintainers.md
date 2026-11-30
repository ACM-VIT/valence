# Repository setup for maintainers

## Main branch protection

Once the CI workflow has run on a pull request, a repository administrator can import [the ruleset](../.github/rulesets/main.json) under **Settings → Rules → Rulesets**. Confirm that the two check names match the jobs in [CI](../.github/workflows/ci.yml). The rule requires a code owner review and passing checks, and prevents branch deletion and force pushes. The default code owners are the repository administrators listed in [CODEOWNERS](../.github/CODEOWNERS).

## Contributor batch

Add the `hacktoberfest` topic in the upstream repository's About settings. Keep phase, track, and size labels in [the label manifest](../.github/labels.json). GitHub Actions syncs the manifest when it changes on `main`. To apply it manually with a write-enabled GitHub CLI account, run:

```bash
bash .github/scripts/sync-labels.sh ACM-VIT/valence
```

The [open contributor batch](https://github.com/ACM-VIT/valence/issues?q=is%3Aissue+is%3Aopen+label%3Ahacktoberfest) tracks the next work. Include acceptance criteria and dependencies in each issue. Use `good first issue` for a scoped XS or S task once its prerequisites are merged.
