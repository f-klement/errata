package ini

import (
	"errors"
	"math/big"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// The ansible dialect's reader, for a reader of a whole inventory: the
// ansible plugin (internal/ext/ansible) builds ansible's groups and hosts
// from the lines an INI inventory holds, and from the hosts a host pattern
// of a YAML inventory expands to, by the same rules the dialect reads a
// host line with.

// InventoryKind is what one line of an INI inventory is.
type InventoryKind int

const (
	// InventoryHeader is a section header: [group], [group:hosts],
	// [group:vars] or [group:children].
	InventoryHeader InventoryKind = iota
	// InventoryHost is the host of a line in a group's hosts, as written.
	InventoryHost
	// InventoryHostVar is a key=value after a host on its line.
	InventoryHostVar
	// InventoryGroupVar is a key=value of a group's vars.
	InventoryGroupVar
	// InventoryChild is a group a children section names.
	InventoryChild
)

// InventoryLine is one thing an INI inventory states, as the ansible
// dialect reads it: Group is the group of its section, ungrouped before
// the first header; Tag the section's type, "" for a group's hosts; Host
// the host of a host line as written, port and ranges kept; Key and Value
// a variable, Value after Python's literal reading, or a child's name.
// NotLiteral marks a value ansible computes, as the dialect marks it: a
// literal Python writes otherwise (0x10, [1, 2]) or a Jinja2 template, and
// a host with a range or a port.
type InventoryLine struct {
	Kind       InventoryKind
	Group      string
	Tag        string
	Host       string
	Key        string
	Value      string
	Line       int
	NotLiteral bool
}

// ReadInventory reads data as the ansible dialect reads an INI inventory,
// and calls visit with each header, host, variable and child in the
// file's order. It refuses what the dialect refuses, with the line, and a
// file past the dialect's work bound.
func ReadInventory(data []byte, visit func(InventoryLine) error) error {
	notLiteral := ansibleNotLiteral("")
	r := &ansibleReader{section: []byte("ungrouped"), m: core.NewMeter(len(data))}
	r.onHeader = func(n int, name []byte, tag string) error {
		return visit(InventoryLine{Kind: InventoryHeader, Group: string(name), Tag: tag, Line: n})
	}
	r.visit = func(e *core.Entry) error {
		return visit(inventoryLine(e, r.tag, notLiteral(e)))
	}
	return eachPyLine(data, r.m, r.line)
}

// inventoryLine is the line an entry of the dialect states, in a section
// of type tag.
func inventoryLine(e *core.Entry, tag string, notLiteral bool) InventoryLine {
	group, _, _ := ansibleSection(e.Section)
	l := InventoryLine{Group: string(group), Tag: tag, Host: string(e.Host), Key: string(e.Key), Value: string(e.Value), Line: e.Line, NotLiteral: notLiteral}
	switch {
	case tag == "vars":
		l.Kind = InventoryGroupVar
	case tag == "children":
		l.Kind = InventoryChild
	case e.Kind == core.EntryName:
		l.Kind = InventoryHost
	default:
		l.Kind = InventoryHostVar
	}
	return l
}

// ErrTooManyHosts is the error of a host pattern whose ranges expand to
// more hosts than ExpandHost was asked to make.
var ErrTooManyHosts = errors.New("expands to more hosts than errata reads")

// ExpandHost is the hosts ansible reads from host, a host pattern of an
// inventory, as its inventory plugins' _expand_hostpattern reads one: the
// port parse_address takes off, as written, "" for none, and each host
// expand_hostname_range makes of what is left, in its order. With ini it
// refuses what the ini plugin refuses besides: a pattern that ends in :
// with no port, and ---. It refuses a range ansible refuses, and a pattern
// of more than most hosts (ErrTooManyHosts). A range of no host makes no
// host.
func ExpandHost(host string, ini bool, most int) (hosts []string, port string, err error) {
	m := core.NewMeter(len(host) + most*len(host))
	if ini {
		if _, err := checkHost([]byte(host), m); err != nil {
			return nil, "", err
		}
	}
	pattern, port, err := takePort(host, m)
	if err != nil {
		return nil, "", err
	}
	e := &expansion{most: most}
	if err := e.expand(pattern, 0); err != nil {
		return nil, "", err
	}
	return e.hosts, port, nil
}

// takePort is host and no port, or host without the port parse_address
// takes off and that port, as written: [address]:port gives up its
// brackets and port, and then name:port its port, when what is left is
// an address or a host name, ranges allowed.
func takePort(host string, m *core.Meter) (pattern, port string, err error) {
	if !hasPort([]byte(host)) {
		return host, "", nil
	}
	a := []byte(host)
	if i := portStart(a); len(a) > 2 && a[0] == '[' && i > 2 && a[i-1] == ']' {
		a, port = a[1:i-1], host[i+1:]
	}
	if b := withoutNamePort(a); len(b) < len(a) {
		a, port = b, string(a[len(b)+1:])
	}
	valid, err := addressOf(m, a)
	if err != nil || !valid {
		return host, "", err
	}
	return string(a), port, nil
}

// expansion is ExpandHost's walk of a pattern's ranges: the hosts made so
// far, and the most it makes.
type expansion struct {
	hosts []string
	most  int
}

// expand appends the hosts line expands to, as expand_hostname_range
// does: line split at its first [ and its first ], the range between
// expanded, and each host that makes expanded again. depth counts the
// ranges above, which core.MaxDepth bounds as Python's recursion does.
func (e *expansion) expand(line string, depth int) error {
	if !strings.Contains(line, "[") {
		return e.add(line)
	}
	if depth == core.MaxDepth {
		return errors.New("more ranges than errata reads in one host")
	}
	head, nrange, tail, err := splitHost(line)
	if err != nil {
		return err
	}
	r, err := parseRange(nrange)
	if err != nil {
		return err
	}
	return r.each(e.most, func(v string) error { return e.expand(head+v+tail, depth+1) })
}

// add adds one host, or refuses it as past the most.
func (e *expansion) add(host string) error {
	if len(e.hosts) == e.most {
		return ErrTooManyHosts
	}
	e.hosts = append(e.hosts, host)
	return nil
}

// splitHost splits line at its first [ and its first ], in whichever
// order they stand, into the head, the range and the tail, as
// line.replace('[', '|', 1).replace(']', '|', 1).split('|') does, and
// refuses a line that does not split into three.
func splitHost(line string) (head, nrange, tail string, err error) {
	parts := strings.Split(strings.Replace(strings.Replace(line, "[", "|", 1), "]", "|", 1), "|")
	if len(parts) != 3 {
		return "", "", "", errors.New("its brackets do not split it into a head, a range and a tail")
	}
	return parts[0], parts[1], parts[2], nil
}

// each calls f with each value of r, in order, as expand_hostname_range
// writes it: a letter, or an integer, filled with zeros to the width a
// begin written with a leading zero sets. It stops at f's first error, and
// after most+1 values: each value expands the same tail, so past most
// values either f has refused one as past the most hosts, or every value
// makes no host and the rest make none either.
func (r rangeSpec) each(most int, f func(string) error) error {
	if r.alpha {
		return r.eachLetter(f)
	}
	b, e, s := r.bigBounds3()
	stop := new(big.Int).Add(e, smallInts[2]) // range(b, e+1, s)
	for x, n := new(big.Int).Set(b), 0; n <= most && before(x, stop, s); x, n = x.Add(x, s), n+1 {
		if err := f(zfill(x.String(), r.width)); err != nil {
			return err
		}
	}
	return nil
}

// eachLetter calls f with each letter of r, a range of letters, which
// at most 52 make.
func (r rangeSpec) eachLetter(f func(string) error) error {
	for k := r.ib; r.step > 0 && k <= r.ie; k += r.step {
		if err := f(asciiLetters[k : k+1]); err != nil {
			return err
		}
	}
	return nil
}

// before reports whether x comes before stop walking by s, as range()
// tests a value: below it for a positive step, above it for a negative.
func before(x, stop, s *big.Int) bool {
	return s.Sign() > 0 && x.Cmp(stop) < 0 || s.Sign() < 0 && x.Cmp(stop) > 0
}

// bigBounds3 is r's begin, end and step as big.Int, from its int64 form
// when it has one.
func (r rangeSpec) bigBounds3() (b, e, s *big.Int) {
	if r.small {
		return big.NewInt(r.b64), big.NewInt(r.e64), big.NewInt(r.s64)
	}
	return r.b, r.e, r.s
}

// PortValue is the text of port, a port ExpandHost returns, as ansible
// holds it once int() reads it, and whether that is port as written: ASCII
// digits with no leading zero. A port of other decimal digits of Unicode,
// which int() reads too, is returned as written and not literal.
func PortValue(port string) (text string, literal bool) {
	for i := range len(port) {
		if !isDigit(port[i]) {
			return port, false
		}
	}
	t := strings.TrimLeft(port, "0")
	if t == "" {
		t = "0"
	}
	return t, t == port
}
