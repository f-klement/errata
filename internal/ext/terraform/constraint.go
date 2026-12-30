package terraform

import (
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// shortComparator is one comparator of a version constraint whose version
// has one or two numbers and nothing else, such as = 1.2 or ~> 1: the
// blanks, the operator, the blanks, a v, the version and the blanks, as
// Terraform's two readers of constraints write one. A comparator of any
// other version does not match.
var shortComparator = regexp.MustCompile(`^(\s*)(=|!=|>=|<=|>|<|~>)?(\s*)(v?)([0-9]+(?:\.[0-9]+)?)(\s*)$`)

// The two readers of a constraint. Terraform reads a provider's version
// and constraints with apparentlymart/go-versions and required_version
// and a module call's version with hashicorp/go-version.
const (
	providerReader = iota
	coreReader
)

// writtenOut is a version or a constraint, text, as Terraform reads it,
// written so that errata's semver reads it alike, and false when it may
// not. Both readers compare 1.2 as 1.2.0 (measured with Terraform 1.14.9:
// a provider constraint of 1.2, = 1.2 and <= 1.2 each installs 1.2.0 of
// 1.2.0, 1.2.5 and 1.3.0, and required_version = "1.14" refuses 1.14.9),
// where errata reads a version of one or two numbers as every release it
// starts. So such a version, bare or after =, <= or >, is written out to
// three numbers; after >=, <, != and ~> it reads alike either way. A
// pessimistic ~> of one number is RubyGems' ~> under go-versions (~> 1
// installs 1.9.0 of 1.9.0 and 2.0.0), and a lower bound alone under
// go-version (constraintPessimistic in go-version 1.9.0 compares no
// number before the last one written, and required_version = "~> 0"
// accepts 1.14.9), so under coreReader it is not literal.
func writtenOut(text string, reader int) (string, bool) {
	parts := strings.Split(text, ",")
	for i, p := range parts {
		m := shortComparator.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		switch m[2] {
		case "", "=", "<=", ">":
			parts[i] = m[1] + m[2] + m[3] + m[4] + threeNumbers(m[5]) + m[6]
		case "~>":
			if reader == coreReader && !strings.Contains(m[5], ".") {
				return text, false
			}
		}
	}
	return strings.Join(parts, ","), true
}

// threeNumbers is v, a version of one or two numbers, with zeros added up
// to three.
func threeNumbers(v string) string {
	for strings.Count(v, ".") < 2 {
		v += ".0"
	}
	return v
}

// versions is vals, each a version or a constraint the reader reads, with
// each literal one written out (writtenOut), or marked not literal where
// errata may read it otherwise.
func versions(vals []wire.Value, reader int) []wire.Value {
	for i, v := range vals {
		if v.NotLiteral || v.Text == nil {
			continue
		}
		text, ok := writtenOut(*v.Text, reader)
		vals[i].Text, vals[i].NotLiteral = &text, !ok
	}
	return vals
}
