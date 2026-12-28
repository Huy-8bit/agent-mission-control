VERSION ?= dev
LDFLAGS := -s -w -X missioncontrol/internal/version.Version=$(VERSION)
TEST_DB := amc-test-pg

.PHONY: help
help: ## Show the targets
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

.PHONY: setup install up down
setup: ## Start the server in Docker, build the tools and enroll this machine
	./scripts/setup.sh
install: tools ## Make the amc command available in every terminal
	./scripts/install.sh
up: ## Build and start PostgreSQL and the server
	docker compose up -d --build --wait
down: ## Stop them. The data stays.
	docker compose down

.PHONY: build web tools
build: web tools ## Build everything into bin/
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/amc-server ./cmd/server
tools: ## Build the collector and the CLI into bin/
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/amc-collector ./cmd/collector
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/amc ./cmd/cli
web: apps/web/node_modules ## Build the web app into the server
	cd apps/web && npm run build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R apps/web/dist/. internal/webui/dist/
apps/web/node_modules: apps/web/package-lock.json
	cd apps/web && npm ci --no-audit --no-fund
	@touch $@

.PHONY: check lint test test-web test-plugins test-db test-db-stop e2e bench
check: ## All checks that a change must pass
	$(MAKE) -j4 lint test test-web test-plugins
lint: ## Formatting and static checks
	@test -z "$$(gofmt -l cmd internal providers integrations migrations tests)" || { gofmt -l cmd internal providers integrations migrations tests; exit 1; }
	go vet ./...
test: test-db ## Go tests, with a real PostgreSQL
	AMC_REQUIRE_DB=1 go test -race ./...
test-web: apps/web/node_modules ## Type check, lint and test the web app
	cd apps/web && npm run typecheck && npm run lint && npm test
test-plugins: ## Test the sample plugins against fake services on this machine
	PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s plugins/tests
test-db: ## Start a throwaway PostgreSQL for tests on port 55437
	@docker start $(TEST_DB) >/dev/null 2>&1 || docker run -d --name $(TEST_DB) -e POSTGRES_USER=amc -e POSTGRES_PASSWORD=amc -e POSTGRES_DB=amc_test \
	  --tmpfs /var/lib/postgresql/data:size=2g -p 127.0.0.1:55437:5432 postgres:17-alpine -c fsync=off -c max_connections=200 >/dev/null
	@until docker exec $(TEST_DB) pg_isready -q -h 127.0.0.1 -U amc; do sleep 0.3; done
test-db-stop: ## Remove it
	docker rm -f $(TEST_DB)
e2e: test-db ## The real programs together, with the simulated provider
	AMC_REQUIRE_DB=1 go test -race -count=1 ./tests/e2e
bench: test-db ## Measure ingestion and queries
	go run ./tests/bench
