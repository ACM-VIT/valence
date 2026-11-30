# ADR 0002 · Interfaces for replaceable services

## Status

Accepted

## Context

Valence starts with PostgreSQL and local files. Later phases can change queue, cache, blob storage, or judge implementations as load and operational needs change. The application also needs test doubles that run without external services.

## Decision

Keep Go interfaces for the queue, blob store, cache, event bus, judge provider, session store, and configuration source. Wire implementations at service startup. Start with the implementations that current flows need, including PostgreSQL for sessions and jobs and the filesystem for blobs. Keep in-memory implementations or fakes available for tests.

## Consequences

Test doubles should keep the observable behavior of the interface that their callers use. PostgreSQL and filesystem integration tests still cover database transactions, file handling, and other behavior that depends on the real implementation. Add a new backend when a concrete product or operational requirement calls for it.
