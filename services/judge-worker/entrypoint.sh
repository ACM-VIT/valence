#!/bin/sh
set -eu

fail() {
    printf 'judge-worker: %s\n' "$*" >&2
    exit 1
}

as_worker() {
    setpriv --reuid=judge --regid=judge --clear-groups "$@"
}

cgroup_mount=/sys/fs/cgroup
if [ "$(stat -f -c %T "$cgroup_mount" 2>/dev/null)" != cgroup2fs ]; then
    fail "cgroups v2 must be mounted at $cgroup_mount"
fi

if [ -n "${ISOLATE_CGROUP_ROOT:-}" ]; then
    sandbox_group=$(realpath -e -- "$ISOLATE_CGROUP_ROOT") ||
        fail "delegated cgroup does not exist: $ISOLATE_CGROUP_ROOT"
    case "$sandbox_group" in
        "$cgroup_mount"/*) ;;
        *) fail "delegated cgroup must be under $cgroup_mount" ;;
    esac
    [ -f "$sandbox_group/cgroup.events" ] ||
        fail "delegated path is not a cgroups v2 group: $sandbox_group"
else
    relative_group=$(sed -n 's/^0:://p' /proc/self/cgroup)
    [ -n "$relative_group" ] || fail "could not determine the container's cgroup"
    container_group="$cgroup_mount${relative_group%/}"
    [ -f "$container_group/cgroup.events" ] ||
        fail "container needs a dedicated cgroups v2 group below the host root"

    worker_group="$container_group/worker"
    sandbox_group="$container_group/isolate"
    mkdir -p "$worker_group" "$sandbox_group" ||
        fail "cannot create cgroups; use a privileged container or configure ISOLATE_CGROUP_ROOT"
    pids=
    while IFS= read -r pid; do
        pids="$pids $pid"
    done < "$container_group/cgroup.procs"
    for pid in $pids; do
        if ! printf '%s\n' "$pid" > "$worker_group/cgroup.procs" && [ -d "/proc/$pid" ]; then
            fail "cannot move process $pid into the worker cgroup"
        fi
    done
    controllers='+cpu +cpuset +memory'
    printf '%s\n' "$controllers" > "$container_group/cgroup.subtree_control" ||
        fail "cannot enable cpu, cpuset, and memory controllers in the container cgroup"
    printf '%s\n' "$controllers" > "$sandbox_group/cgroup.subtree_control" ||
        fail "cannot delegate cpu, cpuset, and memory controllers to isolate"
fi

install -d -m 0755 /run/isolate/locks
printf '%s\n' "$sandbox_group" > /run/isolate/cgroup

# Match box_root in isolate.conf. Allow a dedicated quota-enabled mount
# supplied by the operator when the host kernel lacks tmpfs quotas.
box_root=/var/local/lib/isolate
if ! mountpoint -q "$box_root"; then
    mount -t tmpfs -o size=512m,nr_inodes=32768,mode=0755,nodev,nosuid,usrquota tmpfs "$box_root" ||
        fail "cannot mount quota-enabled tmpfs at $box_root; provide a dedicated filesystem with user quotas"
fi

TERM=dumb isolate-check-environment ||
    fail "isolate-check-environment failed; fix the reported settings on the judge host"

cleanup_smoke_box() {
    as_worker isolate --cg --cleanup >/dev/null ||
        fail "could not clean up the isolate smoke-test box"
}

trap cleanup_smoke_box EXIT
trap 'exit 1' HUP INT TERM
as_worker isolate --cg --quota=1024,64 --init >/dev/null ||
    fail "isolate could not initialize the smoke-test box with a workspace quota"
as_worker isolate --cg --time=1 --wall-time=2 --cg-mem=65536 --run -- /bin/echo hi ||
    fail "isolate could not run the smoke test with CPU, wall-time, and memory limits"
trap - EXIT HUP INT TERM
cleanup_smoke_box

exec setpriv --reuid=judge --regid=judge --clear-groups /usr/local/bin/judge-worker "$@"
