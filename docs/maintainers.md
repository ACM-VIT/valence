# Repository setup for maintainers

## Main branch protection

Once the CI workflow has run on a pull request, a repository administrator can import [the ruleset](../.github/rulesets/main.json) under **Settings → Rules → Rulesets**. Confirm that the two check names match the jobs in [CI](../.github/workflows/ci.yml). The rule requires a code owner review and passing checks, and prevents branch deletion and force pushes. The default code owners are the repository administrators listed in [CODEOWNERS](../.github/CODEOWNERS).

## Issue labels

Use `ui`, `backend`, `judge`, and `infra` to identify the component an issue belongs to. GitHub Actions syncs [the label manifest](../.github/labels.json) when it changes on `main`. To apply it manually with a write-enabled GitHub CLI account, run:

```bash
bash .github/scripts/sync-labels.sh ACM-VIT/valence
```

Include acceptance criteria and dependencies when opening issues.
