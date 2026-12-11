# Statusly tasks. Run `make help` to list them.
# Targets that print TODO are filled in by the tickets that own them.

.DEFAULT_GOAL := help
.PHONY: help test lint fmt build tidy sqlc migrate dev dev-down dev-logs dev-reset images check

BACKEND := backend
VERSION ?= dev
# sqlc runs through `go run` at this version, so everyone generates the same code.
SQLC_VERSION := v1.31.1

help: ## List every target with its description
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run the Go tests with the race detector
	cd $(BACKEND) && go test -race ./...

lint: ## Lint the Go code with golangci-lint
	cd $(BACKEND) && golangci-lint run

fmt: ## Format the Go code (gofmt and goimports)
	cd $(BACKEND) && golangci-lint fmt

build: ## Build the statusly binary into backend/bin/ (set VERSION to stamp it)
	cd $(BACKEND) && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/statusly ./cmd/statusly

tidy: ## Tidy go.mod and go.sum
	cd $(BACKEND) && go mod tidy

sqlc: ## Generate the store code with the pinned sqlc version
	cd $(BACKEND) && go run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION) generate

migrate: ## Apply the database migrations (needs DATABASE_URL and PGPASSWORD)
	cd $(BACKEND) && go run ./cmd/statusly migrate

dev: ## Start the dev stack with hot reload
	@echo "TODO: docker compose -f compose.dev.yml up --build"

dev-down: ## Stop the dev stack
	@echo "TODO: docker compose -f compose.dev.yml down"

dev-logs: ## Follow the dev stack logs
	@echo "TODO: docker compose -f compose.dev.yml logs -f"

dev-reset: ## Stop the dev stack and delete its volumes
	@echo "TODO: docker compose -f compose.dev.yml down -v"

images: ## Build the production images
	@echo "TODO: docker compose build"

check: ## Run exactly what CI runs
	@echo "TODO: shellcheck, golangci-lint, Go tests, pnpm lint, pnpm typecheck, pnpm test"
