VERSION ?= $(shell git describe --tags --always --dirty)

.PHONY: build test lint

build:
	CGO_ENABLED=0 go build -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ ./cmd/...

test:
	CGO_ENABLED=1 go test -race ./...

lint:
	golangci-lint run ./...
