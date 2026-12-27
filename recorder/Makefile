# vnc-mgmt — build & quality automation.
# Tooling (install once): golangci-lint, gofumpt, govulncheck — see CONTRIBUTING/README.

BINARY      := vnc-mgmt
CMD         := ./cmd/vnc-mgmt
GOBIN       := $(shell go env GOPATH)/bin

# Version metadata injected at build time (overridable from CI).
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE        ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS     := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(DATE)

.PHONY: all build test test-race cover lint lint-fix fmt vet vulncheck tidy clean

all: fmt lint test

build: ## Build the binary with version metadata.
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(CMD)

test: ## Run the test suite.
	go test ./...

test-race: ## Run tests with the race detector and shuffled order.
	go test -race -shuffle=on ./...

cover: ## Run tests with coverage and print the total.
	go test -coverprofile=cover.out ./...
	go tool cover -func=cover.out | tail -1

lint: ## Run golangci-lint.
	$(GOBIN)/golangci-lint run ./...

lint-fix: ## Run golangci-lint with autofix.
	$(GOBIN)/golangci-lint run --fix ./...

fmt: ## Format the code (gofumpt via golangci-lint).
	$(GOBIN)/golangci-lint fmt ./...

vet: ## Run go vet.
	go vet ./...

vulncheck: ## Scan for known vulnerabilities in called code paths.
	$(GOBIN)/govulncheck ./...

tidy: ## Tidy go.mod/go.sum.
	go mod tidy

clean: ## Remove build artifacts.
	rm -rf bin cover.out
