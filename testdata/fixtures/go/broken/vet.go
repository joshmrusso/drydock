package broken

// Record has a malformed struct tag. Fault (vet, structtag): go vet reports it, and so does
// golangci-lint's default govet linter. go test's vet subset does not include structtag, so the
// package's tests still run.
type Record struct {
	Name string `json:name`
}
