BIN      := bin/portero
PKG      := ./...
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)

.PHONY: all build test test-pg pg-up test-browser vet fmt fmt-check lint lint-fix vuln cover cover-check fuzz tidy-check smoke smoke-browser hooks clean help

LINT     := go tool golangci-lint

all: fmt-check lint vuln test build ## verifica formato, lint, vulnerabilidades, tests y compila

build: ## compila la CLI en bin/
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/portero

test: ## tests unitarios (sin red)
	go test -race -count=1 $(PKG)

PG_TEST_DSN ?= postgres://portero:portero@127.0.0.1:55432/portero?sslmode=disable

pg-up: ## levanta un Postgres local para desarrollo y tests (docker, puerto 55432)
	@docker start portero-pg 2>/dev/null || docker run -d --name portero-pg -p 127.0.0.1:55432:5432 \
		-e POSTGRES_USER=portero -e POSTGRES_PASSWORD=portero -e POSTGRES_DB=portero postgres:17
	@echo "export PORTERO_PG_TEST_DSN='$(PG_TEST_DSN)'"

test-pg: ## tests incluyendo los de Postgres (requiere make pg-up)
	PORTERO_PG_TEST_DSN='$(PG_TEST_DSN)' go test -race -count=1 $(PKG)

test-browser: ## test de integración del fetcher browser (requiere Chrome)
	PORTERO_BROWSER_TEST=1 go test -count=1 ./internal/adapters/fetcher/browser/

vet: ## go vet
	go vet $(PKG)

fmt: ## formatea (gofumpt + goimports vía golangci-lint)
	$(LINT) fmt ./...

fmt-check: ## falla si hay archivos sin formatear
	$(LINT) fmt --diff ./...

lint: ## golangci-lint (versión fijada en go.mod; ver .golangci.yml)
	$(LINT) run ./...

lint-fix: ## aplica los fixes automáticos del linter
	$(LINT) run --fix ./...

vuln: ## govulncheck sobre el código y las dependencias
	go tool govulncheck ./...

cover: ## cobertura total (incluye paquetes cubiertos indirectamente)
	go test -coverpkg=$(PKG) -coverprofile=coverage.out $(PKG) && go tool cover -func=coverage.out | tail -1

cover-check: ## falla si la cobertura total baja de COVER_MIN (default 78)
	./scripts/cover-check.sh

fuzz: ## corre cada fuzzer FUZZTIME (default 10s)
	./scripts/fuzz.sh

tidy-check: ## falla si go.mod/go.sum no están ordenados
	go mod tidy -diff

smoke: build ## prueba real: 2 páginas de deptos en alquiler en Palermo (fetcher http)
	$(BIN) search --operation alquiler --type departamentos --location palermo --pages 2 --fetcher http --format jsonl -o out/smoke_http.jsonl

smoke-browser: build ## prueba real con Chrome headless
	$(BIN) search --location palermo --pages 1 --fetcher browser --format jsonl -o out/smoke_browser.jsonl

hooks: ## instala el hook de pre-commit (fmt-check + lint)
	git config core.hooksPath scripts/githooks

clean: ## borra binarios y salidas
	rm -rf bin out coverage.out

help: ## esta ayuda
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'
