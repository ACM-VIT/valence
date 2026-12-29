FROM golang:1.26-trixie AS worker-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY gen/ ./gen/
COPY judge/ ./judge/
COPY pkg/ ./pkg/
COPY services/judge-worker/ ./services/judge-worker/
ARG VCS_REF=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-X github.com/ACM-VIT/valence/pkg/version.Commit=$VCS_REF" \
    -o /out/judge-worker ./services/judge-worker/cmd/judge-worker

FROM debian:trixie-slim AS isolate-build
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential ca-certificates git libcap-dev libseccomp-dev libsystemd-dev pkg-config \
    && rm -rf /var/lib/apt/lists/*
RUN git clone --depth 1 --branch v2.7 https://github.com/ioi/isolate.git /src/isolate \
    && test "$(git -C /src/isolate rev-parse HEAD)" = 8f185bb37f3f23e29b33b0c7727c91c13429abe3 \
    && make -C /src/isolate -j"$(nproc)" isolate

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates g++ gcc libcap2 libseccomp2 ncurses-bin python3 util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 judge \
    && useradd --system --uid 10001 --gid judge --no-create-home judge \
    && install -d -m 0755 /var/local/lib/isolate /run/isolate/locks
COPY --from=isolate-build /src/isolate/isolate /usr/local/bin/isolate
COPY --from=isolate-build /src/isolate/isolate-check-environment /usr/local/bin/isolate-check-environment
COPY services/judge-worker/isolate.conf /usr/local/etc/isolate
COPY services/judge-worker/entrypoint.sh /usr/local/bin/judge-entrypoint
COPY --from=worker-build /out/judge-worker /usr/local/bin/judge-worker
RUN chgrp judge /usr/local/bin/isolate && chmod 4750 /usr/local/bin/isolate

EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/judge-entrypoint"]
