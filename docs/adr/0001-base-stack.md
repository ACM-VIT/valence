# ADR 0001 · Go, React, and PostgreSQL

## Status

Accepted

## Context

Valence needs a web app for contestants, an API for accounts and problems, and a worker process for judging. Contributors need to run the same basic topology on a laptop. The initial project needs a small number of services and repeatable schema changes.

## Decision

Use a React and Vite SPA, a Go API with ConnectRPC, and a separate Go judge-worker entry point. Use PostgreSQL as the source of truth, Goose for migrations, and sqlc with pgx for database access. Use Docker Compose to run the development stack.

## Consequences

The API and worker can be built and deployed independently. Protobuf and SQL changes need regenerated Go and TypeScript artifacts where applicable. The initial stack can run with one database, while worker execution and production deployment can evolve independently.
