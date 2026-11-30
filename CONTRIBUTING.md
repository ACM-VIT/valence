# Contributing to Valence

Start with the [local setup](README.md#getting-started) and the [open issues](https://github.com/ACM-VIT/valence/issues). Comment on an issue before claiming it so a maintainer can confirm scope and dependencies. Issues labeled `good first issue` should describe a small change with a way to verify it.

1. Fork the repository and create a branch from upstream `main`.
2. Reproduce the issue locally or agree on the expected behavior.
3. Keep the change focused, update the relevant tests and documentation, and run the checks in the README.
4. Open a pull request against upstream `main`. Link the issue and say how you verified the change.

Use readable commits such as `feat(api): add problem filtering` or `fix(web): handle an expired session`. Run `make gen` when changing a protobuf contract, SQL query, or migration, and include the generated files in the pull request.

See the [Code of Conduct](CODE_OF_CONDUCT.md) for participation expectations, the [security policy](SECURITY.md) for private reports, and the [ADR template](docs/adr/0000-template.md) for architectural decisions.
