# Statusly tasks. Run `make help` to list them.
# Targets that print TODO are filled in by the tickets that own them.

.DEFAULT_GOAL := help
.PHONY: help test lint fmt build tidy sqlc migrate dev dev-down dev-logs dev-reset images check

BACKEND := backend

help: ## List every target with its description
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run the Go tests with the race detector
	@echo "TODO: go test -race ./... (needs Go packages, see AAL-289)"

lint: ## Lint the Go code with golangci-lint
	@echo "TODO: golangci-lint run"

fmt: ## Format the Go code
	cd $(BACKEND) && gofmt -w .

build: ## Build the statusly binary into backend/bin/
	@echo "TODO: go build -o bin/statusly ./cmd/statusly (see AAL-289)"

tidy: ## Tidy go.mod and go.sum
	cd $(BACKEND) && go mod tidy

sqlc: ## Generate the store code with the pinned sqlc version
	@echo "TODO: go run github.com/sqlc-dev/sqlc/cmd/sqlc@<version> generate"

migrate: ## Apply the database migrations
	@echo "TODO: statusly migrate"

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
