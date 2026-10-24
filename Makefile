BINARY := bin/fuda
VERSION ?= $(shell git describe --tags --always --dirty)
LDFLAGS := -X github.com/ksoichiro/fuda/internal/cli.Version=$(VERSION)

.PHONY: build install test lint ci openapi openapi-check web web-lint web-test

build: web
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/fuda

install:
	go build -ldflags "$(LDFLAGS)" -o $(shell go env GOPATH)/bin/fuda ./cmd/fuda

test:
	go test -race ./...

lint:
	go -C tools build -o ../bin/golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint
	bin/golangci-lint run

ci: lint test web-lint web-test openapi-check

# The Go binary embeds the web build, so build it into internal/webui/dist
# before compiling.
web:
	pnpm --dir web install --frozen-lockfile && pnpm --dir web build

web-lint:
	pnpm --dir web install --frozen-lockfile && pnpm --dir web lint

web-test:
	pnpm --dir web install --frozen-lockfile && pnpm --dir web test

openapi:
	go run ./internal/cmd/openapi -out web/openapi.json
	pnpm --dir web openapi

openapi-check: openapi
	git diff --exit-code -- web/openapi.json web/src/api/schema.d.ts
