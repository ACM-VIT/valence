# Judging

How a submission moves from "submitted" to a verdict.

## Submissions and attempts

A **submission** is what a user sent: problem, language and source. It
never changes. An **attempt** is one judging of it. Attempt 1 is created
on submit; a rejudge adds attempt 2 and leaves attempt 1's results in
place. The `submissions` row mirrors its current attempt's status and
verdict, so listing submissions never needs a join.

`test_results` has one row per test per attempt. Judging stops at the
first failing test, so a WA on test 3 has three rows.

## States

```
queued ──▶ leased ──▶ compiling ──▶ running ⇄ checking
              ▲            │           │         │
              │            └───────────┴────┬────┘
              │                             ▼
       retryable_error ◀── (infra error)  finalized
```

| Status | Meaning |
|---|---|
| `queued` | Waiting for a worker. |
| `leased` | A worker took the job and holds its lease. |
| `compiling` | Building the source. |
| `running` | Running test `current_test`. |
| `checking` | Comparing test `current_test`'s output with the answer. |
| `retryable_error` | Infrastructure failed (not the user's code); the job goes back to the queue. |
| `finalized` | Done. `verdict` is set, and nothing changes after this. |

Allowed changes, enforced by `CanTransition` in
`services/api/internal/submissions/status.go`:

- The forward path: `leased → compiling → running → checking`, and `checking → running` for the next test.
- `→ leased` from any unfinished state. A worker that crashes loses its lease, and the next worker restarts the attempt from wherever it stopped.
- `→ retryable_error` or `→ finalized` from any state except `queued`.
- Nothing leaves `finalized`.

Every change also names the status it expects to move *from* and carries
the worker's queue lease token. Moving to `leased` records the token on
the attempt; every later change, including finalizing, must carry the same
token. The expected status alone isn't enough: a worker whose lease expired
can wake up when its replacement has reached that same status again. The
token check refuses it, so only the current lease holder writes to an
attempt. A `queued` attempt has no token, so it can't be finalized.

Moving to `leased` (a claim) also records the queue lease's attempt number,
which only grows. A claim whose number isn't higher than the last one is
refused, so a claim from an expired lease that arrives late can't take the
attempt back from the worker that replaced it.

## Submission limits

The API applies a per-user cooldown before submission database work.
`JUDGE_SUBMIT_COOLDOWN_S` defaults to 5 seconds. The cooldown is kept in
the API process and starts after a request passes basic payload validation.

`JUDGE_MAX_ACTIVE_SUBMISSIONS` defaults to 3 unfinished submissions per
user. PostgreSQL enforces this cap across API processes and restarts. Both
limits return `ResourceExhausted` with a `SubmissionRetryInfo` detail.
When the active cap is reached, the retry delay is a polling hint and a
slot becomes available when a submission is finalized.

## Verdicts

| Verdict | Meaning |
|---|---|
| `AC` | Accepted: every test passed. |
| `WA` | Wrong answer. |
| `TLE` | Time limit exceeded. |
| `MLE` | Memory limit exceeded. |
| `RE` | Runtime error: crashed or exited non-zero. |
| `OLE` | Output limit exceeded. |
| `CE` | Compile error; `compile_output` says why. |
| `IE` | Internal error: judging failed for reasons that aren't the user's fault, after retries. |

`time_ms` and `memory_kib` on the submission are the largest over its tests.

## Reporting results twice

A worker whose connection drops will send its final report again.
Finalizing only changes an attempt that isn't finalized yet, and test
results are inserted with `ON CONFLICT DO NOTHING`, so the second report
changes nothing and the first result stands.

## Internal judge API

Set `JUDGE_SECRET` on the API process to start the worker listener. It binds to
`INTERNAL_ADDR`, which defaults to `127.0.0.1:8081`. When running the worker
health server on the same host, use a different port such as
`INTERNAL_ADDR=127.0.0.1:8082`. Keep the listener on the worker network.

Workers send `Authorization: Bearer <JUDGE_SECRET>` on each `JudgeService`
request. Use the queue's lease token and generation for `ClaimAttempt`, then
send that token with progress and results. Start `progress_sequence` at one
after each claim and increase it for each new progress report. An older or
repeated sequence, a stale lease, or an invalid transition returns
`FailedPrecondition`.

A final report can include each test ordinal once. A repeat final report
from the same lease succeeds and preserves the first result.

Each `ReportResult` test may include a `checker_message` of up to 4096 bytes.
If any message exceeds that limit or contains a NUL character, the server
rejects the entire request with `InvalidArgument` before saving the verdict.

## Worker loop

The [Linux worker](judge-setup.md) leases one `judge` job at a time for
30 seconds and renews it every 10 seconds through the final report.
The payload's `submission_id` identifies the submission. An omitted
`attempt` means the first attempt. Each redelivery gets a new lease
generation and starts its progress sequence over.

After claiming, the worker loads the source, limits, checker and ordered
test hashes. It verifies blob-backed source against its digest. Imports
replace the old tests, so an unavailable revision produces `IE` instead
of using a different revision's tests.

The worker retries infrastructure errors during loading or execution twice.
Each accepted `retryable_error` report increments the attempt's retry count.
A third failure produces `IE`, freeing the user's submission slot. Queue
redelivery alone does not consume a retry. The worker releases retryable
jobs with a five-second delay.

If renewal fails or the worker shuts down, execution is cancelled
and the outstanding lease expires. The worker acknowledges the job only
after the API confirms the final result. If the response or acknowledgment
was lost, a later delivery checks the attempt for an existing final result.
