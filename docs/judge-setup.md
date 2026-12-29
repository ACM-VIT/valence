# Judge worker setup

Build the image from the repository root. It includes isolate v2.7, GCC for
C17 and C++17, and Python 3. Isolate v2.7 mounts a private `/dev/shm` for each
sandbox.

```sh
docker build --build-arg VCS_REF="$(git rev-parse --short=12 HEAD)" \
  -f services/judge-worker/Dockerfile -t valence-judge .
```

## Host requirements

Use a dedicated Linux judge host with cgroups v2 and rootful Docker. On Ubuntu
and Fedora, check the running kernel and cgroup setup with the same commands.

```sh
uname -r
stat -f -c %T /sys/fs/cgroup
cat /sys/fs/cgroup/cgroup.controllers
docker info --format '{{.CgroupVersion}} {{.CgroupDriver}}'
```

The filesystem should report `cgroup2fs`, the controller list should include
`cpu`, `cpuset`, and `memory`, and Docker should report cgroup version `2`.
Isolate v2.7 needs a Linux kernel with cgroups v2 and `clone3` support. Use
kernel 5.19 or newer for cgroup memory usage reporting. Reserve UIDs and GIDs
60000–60999 for sandbox users.

The entrypoint mounts a 512 MiB tmpfs with user quotas at
`/var/local/lib/isolate`. The wrapper sets a 128 MiB and 4,096 inode quota
per box. Hosts without kernel tmpfs quota support can bind-mount a dedicated
filesystem with user quotas enabled at that path. Keep the volume private to
one worker. Startup checks that isolate can set a quota on the mounted
filesystem.

## Verify and start

Start the [internal judge API](judging.md#internal-judge-api) with a
shared `JUDGE_SECRET`. Set `JUDGE_API_URL` to the internal listener URL
reachable from the worker, for example `http://api:8082` on a private
Docker network where the API listens on `INTERNAL_ADDR=:8082`. Use the
same migrated PostgreSQL database and blob directory as the API. Both the
API and worker must be able to read blobs created by the API. Local blobs
are owner-readable, so run the API and importer under the same numeric UID
as the worker (10001) or provide equivalent access. Initialize the blob
directory with the API before mounting it read-only.

For a Docker network named `valence`, export `DATABASE_URL`, `JUDGE_SECRET`,
`JUDGE_API_URL` and the absolute host path `BLOB_DIR`, then run

```sh
docker run --rm --privileged --cgroupns=private valence-judge -version
docker run --rm --privileged --cgroupns=private --network valence \
  -p 127.0.0.1:8081:8081 -e DATABASE_URL -e JUDGE_SECRET -e JUDGE_API_URL \
  -e BLOB_DIR=/blobs --mount "type=bind,src=$BLOB_DIR,dst=/blobs,readonly" \
  valence-judge
```

If the API overrides `MAX_CODE_KIB` (default 64), pass the same value
to the worker. The worker needs read access to submissions, attempts,
problems and tests, and permission to lease, update and delete queue jobs.

Both commands run `isolate-check-environment` and then initialize a box, run
`/bin/echo hi` with CPU, wall-time, and cgroup memory limits, and clean the box
up. The first command prints `hi` and the worker version, then exits. The
second starts the worker loop and health server after the probe succeeds.
`/readyz` checks the worker's database connection. The
entrypoint starts as root to set up the cgroup, then runs the worker and the
sandbox probe as `judge`. The isolate binary alone uses setuid to set up a box.

`--cgroupns=private` keeps the container's cgroup view local.
`--cgroupns=host` also works when Docker places the container in a dedicated
cgroup below the host root. The entrypoint creates children under that
container cgroup. To use a cgroup delegated by your service manager, make its
path available through the container's cgroup mount and set
`ISOLATE_CGROUP_ROOT` to that path inside the container. Give each worker its
own delegated subtree, with the three controllers enabled for children.
Running with a delegated cgroup still requires the namespace and mount
privileges isolate uses to create its boxes.

## Test file cache

Set `JUDGE_TEST_CACHE_BYTES` to limit the bytes of test inputs and expected
outputs retained by one worker. The default is 268435456 (256 MiB). The
worker evicts the least recently used files to stay within this limit and
keeps at most 256 file descriptors for cached data.

The worker verifies each file against its SHA-256 blob key before using it.
A file larger than the cache budget is verified and used for the current
test only. Set the budget to `0` to disable retention while keeping verification.

Files live in the worker's temporary directory (`TMPDIR`, usually `/tmp`).
They are unlinked immediately and released when their last reader and the
cache close them. Allow additional space for the current test files, up to
64 MiB each. Restarting the worker clears the cache.

## Test the Go isolate wrapper

The sandbox package tests use a stand-in for the isolate CLI by default. Run
the integration cases with the worker image on a host that meets the
requirements above. The worker entrypoint prepares the cgroup and runs the
tests as the `judge` user.

```sh
(
    test_dir=$(mktemp -d)
    trap 'rm -rf "$test_dir"' EXIT
    CGO_ENABLED=0 go test -c -o "$test_dir/sandbox.test" ./services/judge-worker/internal/sandbox
    docker run --rm --privileged --cgroupns=private \
        -e VALENCE_TEST_ISOLATE=1 \
        --mount "type=bind,src=$test_dir/sandbox.test,dst=/usr/local/bin/judge-worker,readonly" \
        valence-judge -test.v -test.run '^TestIsolateWorkerImage$'
)
```

## Test the C17 reference solution

From the repository root, mount the A + B package read-only. The worker engine
compiles `solutions/ac-main.c` with the registered GCC command and runs the
solution on all five inputs in isolate. Test 04 expects `4000000000`, which
exceeds the signed 32-bit range.

```sh
(
    test_dir=$(mktemp -d)
    trap 'rm -rf "$test_dir"' EXIT
    CGO_ENABLED=0 go test -c -o "$test_dir/engine.test" ./services/judge-worker/internal/engine
    docker run --rm --privileged --cgroupns=private \
        -e VALENCE_TEST_ISOLATE=1 \
        --mount "type=bind,src=$test_dir/engine.test,dst=/usr/local/bin/judge-worker,readonly" \
        --mount "type=bind,src=$PWD/problems/examples/aplusb,dst=/aplusb,readonly" \
        valence-judge -test.v -test.run '^TestC17APlusBInIsolate$'
)
```

## Troubleshooting

| Startup message | What to check |
| --- | --- |
| `cgroups v2 must be mounted` | Boot Ubuntu or Fedora in unified cgroup mode and check that Docker reports version 2. |
| `cannot create cgroups` or `cannot enable ... controllers` | Check that Docker is rootful and the mount is writable. Use the privileged command above or supply a prepared delegated cgroup. Check that the parent exposes all three controllers. |
| `isolate-check-environment failed` | Read the checker output for missing cgroup files or host settings such as swap, SMT, CPU frequency, ASLR, or transparent huge pages. Apply host tuning only on the dedicated judge machine. The entrypoint reports the checks without applying their suggested changes. |
| `isolate could not initialize` or `could not run the smoke test` | Check that setuid is permitted and the runtime allows isolate's namespace, mount, and `clone3` operations. The isolate output above the entrypoint error gives the underlying failure. |

See the [isolate v2.7 manual](https://github.com/ioi/isolate/blob/v2.7/isolate.1.txt)
for the cgroup and kernel requirements.
