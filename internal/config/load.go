package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// Load reads and validates <repoRoot>/drydock.yaml. Every returned error wraps ErrConfig; all
// validation problems are reported together via errors.Join, each with file:line:col.
func Load(repoRoot string) (Config, error) {
	path := filepath.Join(repoRoot, FileName)
	data, err := os.ReadFile(path) //nolint:gosec // reading the repo's own config file is the point
	if err != nil {
		return Config{}, fmt.Errorf("%w: read %s: %w", ErrConfig, path, err)
	}
	return Parse(path, data)
}

// Parse validates drydock.yaml content. name is used in error positions.
func Parse(name string, data []byte) (Config, error) {
	file, err := parser.ParseBytes(data, 0, parser.AllowDuplicateMapKey())
	if err != nil {
		return Config{}, syntaxError(name, err)
	}
	v := &validator{file: name}
	raw := v.document(file)
	if len(v.errs) > 0 {
		sortErrors(v.errs)
		return Config{}, errors.Join(v.errs...)
	}

	cfg := Config{Preset: raw.preset, Caps: raw.caps}
	var base []Check
	if raw.preset != PresetNone {
		p, ok := LookupPreset(raw.preset)
		if !ok { // registry changed since validation
			return Config{}, &Error{File: name, Msg: fmt.Sprintf("preset: unknown preset %q", raw.preset)}
		}
		base = p.Checks
	}
	cfg.Checks = mergeChecks(base, raw.checks)
	return cfg, nil
}

func syntaxError(name string, err error) error {
	var ye yaml.Error
	if errors.As(err, &ye) && ye.GetToken() != nil {
		pos := ye.GetToken().Position
		return &Error{File: name, Line: pos.Line, Column: pos.Column, Msg: "invalid YAML: " + ye.GetMessage()}
	}
	return &Error{File: name, Msg: "invalid YAML: " + err.Error()}
}

type rawConfig struct {
	preset string
	checks []Check
	caps   Caps
}

type validator struct {
	file string
	errs []error
}

func (v *validator) errorf(n ast.Node, format string, args ...any) {
	e := &Error{File: v.file, Msg: fmt.Sprintf(format, args...)}
	if tok := startToken(n); tok != nil && tok.Position != nil {
		e.Line, e.Column = tok.Position.Line, tok.Position.Column
	}
	v.errs = append(v.errs, e)
}

func (v *validator) document(f *ast.File) rawConfig {
	raw := rawConfig{preset: DefaultPreset, caps: DefaultCaps()}
	var docs []*ast.DocumentNode
	for _, d := range f.Docs {
		if d != nil && !isEmpty(d.Body) {
			docs = append(docs, d)
		}
	}
	if len(docs) == 0 {
		return raw
	}
	if len(docs) > 1 {
		v.errorf(docs[1].Body, "multiple YAML documents are not allowed")
	}
	m := v.mapping(docs[0].Body, "top level")
	if m == nil {
		return raw
	}
	v.fields(m, "", func(key string, val ast.Node) bool {
		switch key {
		case "preset":
			v.preset(val, &raw)
		case "checks":
			raw.checks = v.checks(val)
		case "caps":
			v.caps(val, &raw.caps)
		default:
			return false
		}
		return true
	})
	return raw
}

func (v *validator) preset(n ast.Node, raw *rawConfig) {
	s, ok := v.str(n, "preset")
	if !ok || s == "" {
		return
	}
	raw.preset = s
	if s != PresetNone {
		if _, found := LookupPreset(s); !found {
			v.errorf(n, "preset: unknown preset %q (known: %s)", s, strings.Join(knownPresets(), ", "))
		}
	}
}

func knownPresets() []string {
	presetsMu.RLock()
	defer presetsMu.RUnlock()
	names := []string{PresetNone}
	for name := range presets {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (v *validator) checks(n ast.Node) []Check {
	n = v.unwrap(n)
	if n == nil || isNull(n) {
		return nil
	}
	seq, ok := n.(*ast.SequenceNode)
	if !ok {
		v.errorf(n, "checks: must be a list")
		return nil
	}
	var out []Check
	seen := map[string]int{} // name -> line of first definition
	for i, item := range seq.Values {
		ctx := fmt.Sprintf("checks[%d]", i)
		c, nameNode, ok := v.check(item, ctx)
		if !ok {
			continue
		}
		if c.Name != "" {
			if line, dup := seen[c.Name]; dup {
				v.errorf(nameNode, "%s.name: duplicate check name %q (first defined on line %d)", ctx, c.Name, line)
				continue
			}
			seen[c.Name] = lineOf(nameNode)
		}
		out = append(out, c)
	}
	return out
}

func (v *validator) check(n ast.Node, ctx string) (Check, ast.Node, bool) {
	m := v.mapping(n, ctx)
	if m == nil {
		return Check{}, nil, false
	}
	var c Check
	var nameNode ast.Node
	nameBad := false // already reported as not a string
	v.fields(m, ctx, func(key string, val ast.Node) bool {
		field := ctx + "." + key
		switch key {
		case "name":
			nameNode = val
			var ok bool
			if c.Name, ok = v.str(val, field); !ok {
				nameBad = true
			}
		case "fix":
			c.Fix, _ = v.str(val, field)
		case "cmd":
			c.Cmd, _ = v.str(val, field)
		case "parser":
			c.Parser, _ = v.str(val, field)
		case "affected":
			c.Affected, _ = v.str(val, field)
		case "tier":
			if s, ok := v.str(val, field); ok && s != "" {
				switch t := Tier(s); t {
				case TierFast, TierSlow:
					c.Tier = t
				default:
					v.errorf(val, "%s: must be %q or %q, got %q", field, TierFast, TierSlow, s)
				}
			}
		case "needs":
			c.Needs = v.needs(val, field)
		case "timeout":
			if s, ok := v.str(val, field); ok && s != "" {
				d, err := time.ParseDuration(s)
				switch {
				case err != nil:
					v.errorf(val, "%s: invalid duration %q (use e.g. \"90s\" or \"5m\")", field, s)
				case d <= 0:
					v.errorf(val, "%s: must be positive, got %q", field, s)
				default:
					c.Timeout = d
				}
			}
		default:
			return false
		}
		return true
	})
	if !nameBad && (nameNode == nil || c.Name == "") {
		at := nameNode
		if at == nil {
			at = m
		}
		v.errorf(at, "%s.name: required", ctx)
	}
	if strings.TrimSpace(c.Fix) == "" && strings.TrimSpace(c.Cmd) == "" {
		v.errorf(m, "%s: at least one of fix or cmd is required", ctx)
	}
	if nameNode == nil {
		nameNode = m
	}
	return c, nameNode, true
}

func (v *validator) needs(n ast.Node, field string) []Need {
	n = v.unwrap(n)
	if n == nil || isNull(n) {
		return nil
	}
	seq, ok := n.(*ast.SequenceNode)
	if !ok {
		v.errorf(n, "%s: must be a list", field)
		return nil
	}
	var out []Need
	for i, item := range seq.Values {
		f := fmt.Sprintf("%s[%d]", field, i)
		s, ok := v.str(item, f)
		if !ok {
			continue
		}
		switch nd := Need(s); nd {
		case NeedServices, NeedBrowser:
			if !slices.Contains(out, nd) {
				out = append(out, nd)
			}
		default:
			v.errorf(item, "%s: must be %q or %q, got %q", f, NeedServices, NeedBrowser, s)
		}
	}
	return out
}

func (v *validator) caps(n ast.Node, caps *Caps) {
	n = v.unwrap(n)
	if n == nil || isNull(n) {
		return
	}
	m := v.mapping(n, "caps")
	if m == nil {
		return
	}
	v.fields(m, "caps", func(key string, val ast.Node) bool {
		var dst *int
		switch key {
		case "per_check":
			dst = &caps.PerCheck
		case "total":
			dst = &caps.Total
		case "excerpt_lines":
			dst = &caps.ExcerptLines
		case "excerpt_bytes":
			dst = &caps.ExcerptBytes
		default:
			return false
		}
		if i, ok := v.positiveInt(val, "caps."+key); ok {
			*dst = i
		}
		return true
	})
}

// fields walks a mapping, reporting duplicate keys and keys that handle rejects as unknown.
func (v *validator) fields(m *ast.MappingNode, ctx string, handle func(key string, val ast.Node) bool) {
	seen := map[string]bool{}
	for _, mv := range m.Values {
		kn := ast.Node(mv.Key)
		key, ok := keyString(mv.Key)
		where := key
		if ctx != "" {
			where = ctx + "." + key
		}
		if !ok {
			v.errorf(kn, "%s: keys must be plain strings", orTop(ctx))
			continue
		}
		if seen[key] {
			v.errorf(kn, "%s: duplicate key", where)
			continue
		}
		seen[key] = true
		if !handle(key, mv.Value) {
			v.errorf(kn, "%s: unknown key", where)
		}
	}
}

func orTop(ctx string) string {
	if ctx == "" {
		return "top level"
	}
	return ctx
}

func keyString(k ast.MapKeyNode) (string, bool) {
	switch k := k.(type) {
	case *ast.StringNode:
		return k.Value, true
	case nil:
		return "", false
	default:
		if _, isMerge := k.(*ast.MergeKeyNode); isMerge {
			return "", false
		}
		if s, ok := k.(ast.ScalarNode); ok {
			return fmt.Sprint(s.GetValue()), true
		}
		return "", false
	}
}

func (v *validator) mapping(n ast.Node, ctx string) *ast.MappingNode {
	n = v.unwrap(n)
	if n == nil {
		return nil
	}
	m, ok := n.(*ast.MappingNode)
	if !ok {
		v.errorf(n, "%s: must be a mapping", ctx)
		return nil
	}
	return m
}

// str returns a string scalar. Null counts as unset (ok, empty). Other types are errors.
func (v *validator) str(n ast.Node, field string) (string, bool) {
	n = v.unwrap(n)
	switch n := n.(type) {
	case nil, *ast.NullNode:
		return "", true
	case *ast.StringNode:
		return n.Value, true
	case *ast.LiteralNode:
		return n.Value.Value, true
	default:
		v.errorf(n, "%s: must be a string", field)
		return "", false
	}
}

func (v *validator) positiveInt(n ast.Node, field string) (int, bool) {
	n = v.unwrap(n)
	in, ok := n.(*ast.IntegerNode)
	if !ok {
		v.errorf(n, "%s: must be a positive integer", field)
		return 0, false
	}
	var i int64
	switch x := in.Value.(type) {
	case int64:
		i = x
	case uint64:
		i = math.MaxInt64 // out of range; rejected below
		if x <= math.MaxInt32 {
			i = int64(x)
		}
	}
	if i <= 0 || i > math.MaxInt32 {
		v.errorf(n, "%s: must be a positive integer, got %s", field, in.GetToken().Value)
		return 0, false
	}
	return int(i), true
}

// unwrap strips anchors; aliases and tags are rejected to keep drydock.yaml plain.
func (v *validator) unwrap(n ast.Node) ast.Node {
	for {
		switch x := n.(type) {
		case *ast.AnchorNode:
			n = x.Value
		case *ast.AliasNode:
			v.errorf(x, "YAML aliases are not supported")
			return nil
		case *ast.TagNode:
			v.errorf(x, "YAML tags are not supported")
			return nil
		default:
			return n
		}
	}
}

func isNull(n ast.Node) bool {
	_, ok := n.(*ast.NullNode)
	return ok
}

func isEmpty(n ast.Node) bool {
	switch n.(type) {
	case nil, *ast.CommentGroupNode, *ast.CommentNode:
		return true
	}
	return isNull(n)
}

// startToken returns the token where n begins. A mapping's own token is its first ':', so use
// its first key instead.
func startToken(n ast.Node) *token.Token {
	if m, ok := n.(*ast.MappingNode); ok && len(m.Values) > 0 && m.Values[0].Key != nil {
		return m.Values[0].Key.GetToken()
	}
	if n == nil {
		return nil
	}
	return n.GetToken()
}

func lineOf(n ast.Node) int {
	if tok := startToken(n); tok != nil && tok.Position != nil {
		return tok.Position.Line
	}
	return 0
}

// sortErrors orders errors by position so output reads top to bottom.
func sortErrors(errs []error) {
	slices.SortStableFunc(errs, func(a, b error) int {
		var ea, eb *Error
		if !errors.As(a, &ea) || !errors.As(b, &eb) {
			return 0
		}
		if ea.Line != eb.Line {
			return ea.Line - eb.Line
		}
		return ea.Column - eb.Column
	})
}
