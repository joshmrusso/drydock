package parse

import (
	"testing"

	"github.com/joshmrusso/drydock/internal/check/report"
)

type stubParser struct{}

func (stubParser) Parse(in Input) ([]report.Failure, error) {
	return []report.Failure{{Check: in.Check, Message: "stub"}}, nil
}

func TestRegisterAndLookup(t *testing.T) {
	Register("registry-test-stub", stubParser{})
	p, ok := Lookup("registry-test-stub")
	if !ok {
		t.Fatal("Lookup: registered parser not found")
	}
	fs, err := p.Parse(Input{Check: "c"})
	if err != nil || len(fs) != 1 || fs[0].Check != "c" {
		t.Fatalf("Parse = %v, %v", fs, err)
	}
	if _, ok := Lookup("registry-test-missing"); ok {
		t.Error("Lookup: unregistered name found")
	}
}

func TestRegisterPanics(t *testing.T) {
	Register("registry-test-dup", stubParser{})
	tests := []struct {
		name   string
		reg    string
		parser Parser
	}{
		{name: "empty name", reg: "", parser: stubParser{}},
		{name: "nil parser", reg: "registry-test-nil", parser: nil},
		{name: "duplicate", reg: "registry-test-dup", parser: stubParser{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected panic")
				}
			}()
			Register(tt.reg, tt.parser)
		})
	}
}
