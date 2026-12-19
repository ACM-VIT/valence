# Contributing to Valence

Bug fixes, tests, documentation, example problems, and features are welcome. Start with the [issue tracker](https://github.com/ACM-VIT/valence/issues) to see what is planned or already in progress.

## Opening an issue

Search existing issues and pull requests first. If a task already exists, add any useful context there. For a larger feature or a change to a public contract, open an issue so contributors can agree on scope before implementation.

Use a short title that names the action and area. For example, `feat(problems): add sample problems`. Follow the format used in [issue #13](https://github.com/ACM-VIT/valence/issues/13).

```markdown
**What**
Describe the proposed change or the behavior that needs fixing.

**Why**
Explain who needs it or what work it unblocks.

**Tasks**
- [ ] Describe a concrete piece of work.

**Acceptance criteria**
- [ ] Describe an outcome a reviewer can verify.
```

For bugs, add the steps to reproduce, what happened, what you expected, and relevant versions or logs. Remove secrets and personal data from anything you attach. Link any prerequisite issues, for example `Depends on #15`. If you can apply labels, pick the primary area from `ui`, `backend`, `judge`, and `infra`.

## Getting set up

1. Create a branch from `main`. If you are working from a fork, start from an up-to-date copy of upstream `main`.
2. Follow the [README setup](README.md#getting-started) to install the toolchain, start PostgreSQL, apply migrations, and run the services you need.
3. Keep commits focused and use imperative messages such as `fix(api): reject stale judge reports`.

| Area | Where to start |
| --- | --- |
| Web UI | `apps/web/` |
| Public API and admin CLI | `services/api/` |
| Judge worker and shared Go packages | `services/judge-worker/` and `pkg/` |
| RPC contracts, schema, and queries | `proto/valence/v1/`, `db/migrations/`, and `db/queries/` |
| Example problem packages | `problems/examples/` and the [problem format guide](docs/problem-format.md) |

## Checking your changes

Run these checks from the repository root for the areas you changed.

| If you changed | What to run |
| --- | --- |
| Go code | Format the changed files with `gofmt`, then run `go test ./...` and `go vet ./...`. |
| PostgreSQL, queue, or persistence behavior | Follow the [database setup](README.md#2-start-postgres-and-apply-migrations) with a disposable local database. Keep `DATABASE_URL` set when you run the relevant Go tests. PostgreSQL-backed tests skip when it is unset. |
| RPC definitions or SQL queries | Run `make gen` with `sqlc` on `PATH`. Review and include the generated diff under `gen/go/`. |
| Web code | Run `pnpm --filter web lint` and `pnpm --filter web build`. For visible changes, exercise the flow with `pnpm --filter web dev`. |
| Problem packages | Run `make validate`. To check import behavior, point `make seed` at a disposable database and local blob directory. Check the values in `.env` first if the file exists, since `make seed` loads it. |

Keep populated environment files and credentials out of Git.

## Opening a pull request

Push your branch and open a PR against [ACM-VIT/valence `main`](https://github.com/ACM-VIT/valence/tree/main). Keep each PR focused on one change. A draft PR is fine while the work is in progress.

- Describe the behavior that changed and why.
- Use `Fixes #123` when the PR completes the issue. Use a plain issue link for related or partial work.
- List the checks you ran and mention any relevant checks you skipped, including database-backed tests.
- Call out migrations, regenerated code, and environment changes when applicable.
- Attach a screenshot or short recording for visible UI changes when available.
