SHELL := /bin/bash
.DEFAULT_GOAL := help

# Recipes load .env themselves (instead of `include .env`), so values with
# characters make treats specially, like $ or #, reach the program unchanged.
LOAD_ENV := set -a; [ -f .env ] && . ./.env; set +a

PROBLEMS := $(wildcard problems/examples/*)
GOOSE_VERSION := v3.28.0
SQLC_VERSION := v1.29.0
GOLANGCI_LINT_VERSION := v2.11.3

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: dev
dev: ## Start the development stack and stream its logs
	docker compose up --build

.PHONY: down
down: ## Stop the development stack
	docker compose down

.PHONY: logs
logs: ## Follow development stack logs
	docker compose logs --follow

.PHONY: tools
tools: ## Install the pinned Go development tools
	go install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

.PHONY: fmt
fmt: ## Format Go and web source
	gofmt -w .
	pnpm --filter web format

.PHONY: fmt-check
fmt-check: ## Check Go and web formatting
	@files="$$(gofmt -l .)" || exit; if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi
	pnpm --filter web format:check

.PHONY: lint
lint: ## Lint Go and web source
	golangci-lint run
	pnpm --filter web lint

.PHONY: test
test: ## Run Go tests, including integration tests when DATABASE_URL is set
	$(LOAD_ENV); go test -count=1 ./...

.PHONY: migrate
migrate: ## Apply migrations to DATABASE_URL
	$(LOAD_ENV); goose -dir db/migrations postgres "$${DATABASE_URL:?set DATABASE_URL}" up

.PHONY: validate
validate: ## Check every example problem package without touching the database
	go run ./services/api/cmd/valence-admin problem validate $(PROBLEMS)

.PHONY: seed
seed: ## Import every example problem into DATABASE_URL and the blob store (BLOB_DIR, default .data/blobs)
	$(LOAD_ENV); go run ./services/api/cmd/valence-admin problem import $(PROBLEMS)

.PHONY: seed-dev
seed-dev: ## Import every example problem into the running development stack
	docker compose exec -T api sh -c 'valence-admin problem import /app/problems/examples/*'

.PHONY: gen
gen: ## Regenerate protobuf and sqlc code
	go tool -modfile=tools/go.mod buf lint
	go tool -modfile=tools/go.mod buf generate
	sqlc generate
