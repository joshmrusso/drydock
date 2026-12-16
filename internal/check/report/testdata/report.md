# drydock check: 8 failures in 3 checks (6 shown)

## golangci-lint · 3 failures (2 shown)

- `internal/a/a.go:12:3` · errcheck · Error return value of `f.Close` is not checked
- `internal/a/a.go:30:1` · unused · func `helper` is unused
- +1 more not shown

## go-test · 2 failures

- `internal/b/b_test.go:40` · TestParse · TestParse failed
  ```
  b_test.go:40: got "x", want "y"
  --- FAIL: TestParse (0.00s)
  ```
- `internal/c/c_test.go:7` · panic
  ```
  1
  2
  3
  … (truncated)
  ```

## go-vet · 3 failures (2 shown)

- `/usr/lib/go/src/fmt/print.go:5` · outside repo
- `(no file)` · whole-output failure
  ````
  line one

  ```
  … (truncated)
  ````
- +1 more not shown
