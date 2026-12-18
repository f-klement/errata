package firewall

import (
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// recordFields are the fields of every record, in order. kind, family,
// table, chain, hook, policy and verdict are strings; the others are lists
// of strings, and an empty list matches anything, as a rule that names no
// source matches every source.
var recordFields = []string{"kind", "family", "table", "chain", "hook", "policy", "protocol", "saddr", "daddr", "sport", "dport", "iif", "oif", "verdict", "other"}

// The kinds of a record. A rule record is one rule. A chain record is what
// the chain does to a packet no rule of it decides: its policy for a base
// chain, a return to the caller for any other. An include record stands
// for what an nftables include errata cannot resolve adds, and is never
// literal.
const (
	kindRule    = "rule"
	kindChain   = "chain"
	kindInclude = "include"
)

// record is one record and where it stands: the file and line of its rule,
// its chain's declaration or its include. A list field's entry led by ! is
// a value the rule excludes: ["!10.0.0.0/8"] matches any source outside
// 10.0.0.0/8. notLiteral marks a record that depends on what the files do
// not hold.
type record struct {
	file       string
	line       int
	notLiteral bool
	condition  string // what must hold for the record to be the file's, "" for nothing
	epoch      int    // the nftables command that added the rule, which the chains it jumps to must not follow

	kind, family, table, chain, hook, policy, verdict string

	protocol, saddr, daddr, sport, dport, iif, oif, other []string
}

// key is the name a report gives a record beside its place: the family,
// the table and the chain.
func (r record) key() string {
	return r.family + " " + r.table + " " + r.chain
}

// values is the number of values a record counts toward wire.MaxValues:
// itself, each field and each entry of a list.
func (r record) values() int {
	n := 1 + len(recordFields)
	for _, l := range r.lists() {
		n += len(l)
	}
	return n
}

// lists are the record's list fields, in recordFields' order.
func (r record) lists() [][]string {
	return [][]string{r.protocol, r.saddr, r.daddr, r.sport, r.dport, r.iif, r.oif, r.other}
}

// node is the record as a value's data: a mapping of recordFields, each
// at the record's line.
func (r record) node() *wire.Node {
	scalar := func(s string) wire.Node { return wire.Node{Line: r.line, Scalar: &s} }
	list := func(l []string) wire.Node {
		items := make([]wire.Node, len(l))
		for i, s := range l {
			items[i] = scalar(s)
		}
		return wire.Node{Line: r.line, List: items}
	}
	pairs := []wire.Pair{
		{Key: "kind", Value: scalar(r.kind)},
		{Key: "family", Value: scalar(r.family)},
		{Key: "table", Value: scalar(r.table)},
		{Key: "chain", Value: scalar(r.chain)},
		{Key: "hook", Value: scalar(r.hook)},
		{Key: "policy", Value: scalar(r.policy)},
		{Key: "protocol", Value: list(r.protocol)},
		{Key: "saddr", Value: list(r.saddr)},
		{Key: "daddr", Value: list(r.daddr)},
		{Key: "sport", Value: list(r.sport)},
		{Key: "dport", Value: list(r.dport)},
		{Key: "iif", Value: list(r.iif)},
		{Key: "oif", Value: list(r.oif)},
		{Key: "verdict", Value: scalar(r.verdict)},
		{Key: "other", Value: list(r.other)},
	}
	return &wire.Node{Line: r.line, Map: pairs}
}

// toValues writes recs as the values of an extract reply, refusing more
// than wire.MaxValues of them, each node of a record counted.
func toValues(recs []record) ([]wire.Value, error) {
	values := make([]wire.Value, 0, len(recs))
	count := 0
	for _, r := range recs {
		count += r.values()
		if count > wire.MaxValues {
			return nil, fmt.Errorf("the files hold more than %s values in their records, the most a rule reads", strconv.Itoa(wire.MaxValues))
		}
		key := r.key()
		v := wire.Value{File: r.file, Line: r.line, NotLiteral: r.notLiteral, Key: &key, Data: r.node()}
		if r.condition != "" {
			v.Condition = &r.condition
		}
		values = append(values, v)
	}
	return values, nil
}
