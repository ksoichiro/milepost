BINARY := bin/fuda
VERSION ?= $(shell git describe --tags --always --dirty)
LDFLAGS := -X github.com/ksoichiro/fuda/internal/cli.Version=$(VERSION)

.PHONY: build test lint ci

build:
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/fuda

test:
	go test ./...

lint:
	go -C tools build -o ../bin/golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint
	bin/golangci-lint run

ci: lint test
