package main

import (
	"bytes"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{nil, "Hello, world!\n"},
		{[]string{"-name", "Ada"}, "Hello, Ada!\n"},
	}
	for _, tt := range tests {
		var out, errOut bytes.Buffer
		if code := run(tt.args, &out, &errOut); code != 0 {
			t.Fatalf("run(%q) = %d, stderr %q", tt.args, code, errOut.String())
		}
		if out.String() != tt.want {
			t.Errorf("run(%q) printed %q, want %q", tt.args, out.String(), tt.want)
		}
	}
}
