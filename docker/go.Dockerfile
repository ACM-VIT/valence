FROM golang:1.26.8-bookworm AS go
WORKDIR /src

FROM go AS binaries
COPY go.mod go.sum ./
RUN go mod download
COPY gen/go ./gen/go
COPY pkg ./pkg
COPY services ./services
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./services/api/cmd/api ./services/api/cmd/valence-admin ./services/judge-worker/cmd/judge-worker

FROM go AS migration-tool
RUN CGO_ENABLED=0 GOBIN=/out go install github.com/pressly/goose/v3/cmd/goose@v3.28.0

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates && adduser -D valence
WORKDIR /app
USER valence

FROM runtime AS api
COPY --from=binaries /out/api /out/valence-admin /usr/local/bin/
COPY problems/examples ./problems/examples
USER root
RUN mkdir -p /app/blobs && chown valence /app/blobs
USER valence
CMD ["api"]

FROM runtime AS worker
COPY --from=binaries /out/judge-worker /usr/local/bin/
CMD ["judge-worker"]

FROM runtime AS migrate
COPY --from=migration-tool /out/goose /usr/local/bin/
COPY db/migrations ./db/migrations
ENTRYPOINT ["goose", "-dir", "db/migrations"]
CMD ["up"]
