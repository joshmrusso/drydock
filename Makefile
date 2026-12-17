GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)
BIN     := bin/drydock

.PHONY: build test lint fmt check check-fast clean hooks secrets

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/drydock

test:
	$(GO) test -race ./...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

# Drydock checks itself (drydock.yaml): autofix formatting, then vet, lint, test, and the slow e2e
# tier. On failure the condensed report is printed. `check-fast` skips the slow tier.
check: build
	$(BIN) check --tier all

check-fast: build
	$(BIN) check --tier fast

clean:
	rm -rf bin

# Install the repo's git hooks (pre-push secret/PII scan). Run once per clone. Symlinks into
# .git/hooks rather than setting core.hooksPath, which `drydock doctor` treats as a Beads footprint.
hooks:
	ln -sf ../../scripts/git-hooks/pre-push "$$(git rev-parse --git-common-dir)/hooks/pre-push"

# Scan the working tree and full history for secrets and PII.
secrets:
	gitleaks dir --no-banner --redact --config .gitleaks.toml .
	gitleaks git --no-banner --redact --config .gitleaks.toml .
