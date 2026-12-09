package playbook

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// cond is one compiled condition: `field op value`.
type cond struct {
	src   string
	field string
	op    string
	value any // float64, bool or string
}

var condRe = regexp.MustCompile(`^\s*([a-z_][a-z0-9_]*)\s*(==|!=|>=|<=|>|<|contains)\s*(.+?)\s*$`)

func parseCond(s string) (cond, error) {
	m := condRe.FindStringSubmatch(s)
	if m == nil {
		return cond{}, fmt.Errorf("bad condition %q: want `field op value`, op one of == != > >= < <= contains", s)
	}
	c := cond{src: s, field: m[1], op: m[2]}
	raw := m[3]
	switch {
	case raw == "true" || raw == "false":
		c.value = raw == "true"
	case len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\''):
		uq, err := strconv.Unquote(`"` + raw[1:len(raw)-1] + `"`)
		if err != nil || raw[len(raw)-1] != raw[0] {
			return cond{}, fmt.Errorf("bad string literal in %q", s)
		}
		c.value = uq
	default:
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			c.value = f
		} else {
			c.value = raw
		}
	}
	switch c.op {
	case ">", ">=", "<", "<=":
		if _, ok := c.value.(float64); !ok {
			return cond{}, fmt.Errorf("%q: %s needs a number", s, c.op)
		}
	case "contains":
		if _, ok := c.value.(string); !ok {
			return cond{}, fmt.Errorf("%q: contains needs a string", s)
		}
	}
	return c, nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint32:
		return float64(n), true
	}
	return 0, false
}

// eval reports whether the record satisfies c. A missing field never matches.
func (c cond) eval(fields map[string]any) bool {
	v, ok := fields[c.field]
	if !ok || v == nil {
		return false
	}
	switch want := c.value.(type) {
	case float64:
		got, ok := toFloat(v)
		if !ok {
			return false
		}
		switch c.op {
		case "==":
			return got == want
		case "!=":
			return got != want
		case ">":
			return got > want
		case ">=":
			return got >= want
		case "<":
			return got < want
		case "<=":
			return got <= want
		}
	case bool:
		got, ok := v.(bool)
		if !ok {
			return false
		}
		switch c.op {
		case "==":
			return got == want
		case "!=":
			return got != want
		}
	case string:
		got := fmt.Sprint(v)
		switch c.op {
		case "==":
			return got == want
		case "!=":
			return got != want
		case "contains":
			return strings.Contains(strings.ToLower(got), strings.ToLower(want))
		}
	}
	return false
}
