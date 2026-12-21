// Package semver разбирает версии вида 1.2.3 или 1.2.3-beta и простые ограничения (>=1.0.0, ^1.2.0 ...).
package semver

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var versionRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$`)

type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

func Parse(s string) (Version, error) {
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("версия %q должна иметь вид MAJOR.MINOR.PATCH, например 1.2.3", s)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return Version{major, minor, patch, m[4]}, nil
}

// Compare возвращает -1, 0 или 1. Предрелиз (1.0.0-beta) меньше релиза 1.0.0.
func (v Version) Compare(o Version) int {
	for _, p := range [][2]int{{v.Major, o.Major}, {v.Minor, o.Minor}, {v.Patch, o.Patch}} {
		if p[0] != p[1] {
			if p[0] < p[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case v.Pre == o.Pre:
		return 0
	case v.Pre == "":
		return 1
	case o.Pre == "":
		return -1
	case v.Pre < o.Pre:
		return -1
	default:
		return 1
	}
}

// Constraint — ограничение на версию зависимости.
type Constraint struct {
	Any bool
	Op  string // =, >, >=, <, <=, ^, ~
	V   Version
}

var ops = []string{">=", "<=", ">", "<", "=", "^", "~"}

// ParseConstraint понимает "", "*", "1.2.3", ">=1.0.0", "^1.2.0", "~1.2.0" и т.п.
func ParseConstraint(s string) (Constraint, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "*" {
		return Constraint{Any: true}, nil
	}
	op := "="
	for _, o := range ops {
		if strings.HasPrefix(s, o) {
			op = o
			s = strings.TrimSpace(strings.TrimPrefix(s, o))
			break
		}
	}
	v, err := Parse(s)
	if err != nil {
		return Constraint{}, fmt.Errorf("некорректный диапазон версий: %w", err)
	}
	return Constraint{Op: op, V: v}, nil
}

func (c Constraint) Match(v Version) bool {
	if c.Any {
		return true
	}
	cmp := v.Compare(c.V)
	switch c.Op {
	case "=":
		return cmp == 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case "^":
		return cmp >= 0 && v.Major == c.V.Major
	case "~":
		return cmp >= 0 && v.Major == c.V.Major && v.Minor == c.V.Minor
	}
	return false
}
