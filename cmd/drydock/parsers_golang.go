package main

// Registers the Go toolchain parsers (go-test-json, golangci-lint-json, go-vet) for drydock check.
import _ "github.com/joshmrusso/drydock/internal/check/parse/golang"
