# Statusly tasks. Run `make help` to list them.
# Targets that print TODO are filled in by the tickets that own them.

.DEFAULT_GOAL := help
.PHONY: help test lint fmt build tidy sqlc sqlc-diff migrate dev dev-down dev-logs dev-reset images \
	check check-scripts check-config check-backend check-web

BACKEND := backend
VERSION ?= dev
# sqlc runs through `go run` at this version, so everyone generates the same code.
SQLC_VERSION := v1.31.1
DEV := docker compose -f compose.dev.yml
# Same Caddy image as the stacks, for `make check-config`.
CADDY_IMAGE := caddy:2.11-alpine
CADDY_VALIDATE := docker run --rm -v "$(CURDIR)/Caddyfile:/etc/caddy/Caddyfile:ro"
# Dummy values for the required settings, so compose can render its files.
DUMMY_ENV := POSTGRES_PASSWORD=dummy APP_SECRET_KEY=ZHVtbXktZHVtbXktZHVtbXktZHVtbXktZHVtbXktMDA= PUBLIC_URL=https://status.example.com

help: ## List every target with its description
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-13s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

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

sqlc-diff: ## Fail when the generated store code is out of date
	cd $(BACKEND) && go run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION) diff

migrate: ## Apply the database migrations (needs DATABASE_URL and PGPASSWORD)
	cd $(BACKEND) && go run ./cmd/statusly migrate

dev: ## Start the dev stack with hot reload on http://localhost
	$(DEV) up --build

dev-down: ## Stop the dev stack
	$(DEV) down

dev-logs: ## Follow the dev stack logs
	$(DEV) logs -f

dev-reset: ## Stop the dev stack and delete its volumes, the database included
	$(DEV) down --volumes --remove-orphans

images: ## Build the production images
	@echo "TODO: docker compose build"

check: ## Run exactly what CI runs
	$(MAKE) check-scripts
	$(MAKE) check-config
	$(MAKE) check-backend
	$(MAKE) check-web

check-scripts: ## Run shellcheck on every shell script
	@files="$$(git ls-files '*.sh')"; \
	if [ -n "$$files" ]; then echo "shellcheck $$files"; shellcheck $$files; \
	else echo "shellcheck: no scripts yet"; fi

check-config: ## Validate the compose files and the Caddyfile (needs Docker)
	@for f in $$(git ls-files 'compose*.yml' 'docker-compose*.yml'); do \
		echo "docker compose -f $$f config --quiet"; \
		$(DUMMY_ENV) docker compose -f $$f config --quiet || exit 1; \
	done
	$(CADDY_VALIDATE) $(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
	$(CADDY_VALIDATE) -e SITE_ADDRESS=status.example.com $(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile

check-backend: ## Lint the Go code, check the sqlc output and run the Go tests
	$(MAKE) lint
	$(MAKE) sqlc-diff
	$(MAKE) test

check-web: ## Lint, typecheck and test the web app (run `pnpm install` first)
	pnpm lint
	pnpm typecheck
	pnpm test
