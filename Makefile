GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)
BIN     := bin/drydock

.PHONY: build test lint fmt check clean

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/drydock

test:
	$(GO) test -race ./...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

# Until task 0001-16 switches this to `drydock check`: autofix formatting, then vet, lint, test.
check: fmt
	$(GO) vet ./...
	golangci-lint run ./...
	$(GO) test -race ./...

clean:
	rm -rf bin
