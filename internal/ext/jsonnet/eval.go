package jsonnet

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	gojsonnet "github.com/google/go-jsonnet"
	"github.com/google/go-jsonnet/ast"

	"github.com/f-klement/errata/internal/ext/evaltree"
)

// maxStack is the deepest jsonnet's own call stack goes, the jsonnet
// command's default (--max-stack 500), so a file that needs more fails in
// both.
const maxStack = 500

// newVM is the one VM an evaluation runs on. Every VM the package makes
// comes from here: go-jsonnet's MakeVM starts with a FileImporter, which
// reads any path of the machine, and this replaces it with im before
// anything evaluates. It registers no native function and writes
// std.trace to nowhere. TestEveryVMIsMadeByNewVM holds the package to it.
func newVM(im *importer, s spec) *gojsonnet.VM {
	vm := gojsonnet.MakeVM()
	vm.Importer(im)
	vm.SetTraceOut(io.Discard)
	vm.MaxStack = maxStack
	vm.ErrorFormatter = &brief{}
	for _, kv := range s.extVars {
		vm.ExtVar(kv.Key, kv.Value)
	}
	return vm
}

// rootCode is the code of the evaluation's root: the entry's file,
// called with the entry's top-level arguments when its top level is a
// function, as the jsonnet command calls it with --tla-str. One whose
// entry gives no tla is not read at all: the pipeline may pass arguments
// errata does not know.
func rootCode(entry string, s spec) string {
	var b strings.Builder
	b.WriteString("local f = import " + quote(entry) + ";\n")
	b.WriteString("if std.type(f) != \"function\" then f\n")
	if !s.tlaSet {
		b.WriteString("else error " + quote("the top level of "+entry+" is a function, called with the arguments the pipeline passes: give them in tla, or tla: {} for none") + "\n")
		return b.String()
	}
	b.WriteString("else f(")
	for i, kv := range s.tla {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(kv.Key + "=" + quote(kv.Value))
	}
	b.WriteString(")\n")
	return b.String()
}

// quote is s as a Jsonnet string literal: JSON's double-quoted form, which
// Jsonnet reads alike.
func quote(s string) string {
	out, _ := json.Marshal(s) //nolint:errchkjson // a string always marshals
	return string(out)
}

// brief formats an evaluation's error as one line, where it stands and
// what jsonnet said, without the stack trace the jsonnet command prints.
type brief struct{}

// Format is err's message, after the place go-jsonnet gives it.
func (*brief) Format(err error) string {
	var rt gojsonnet.RuntimeError
	if errors.As(err, &rt) {
		for _, f := range rt.StackTrace {
			if at := place(f.Loc); at != "" {
				return at + ": " + rt.Msg
			}
		}
		return rt.Msg
	}
	// A static error is the importer's: every file is parsed, and
	// refused if it does not parse, before it evaluates (guard.go).
	return err.Error()
}

// SetMaxStackTraceSize keeps nothing: brief prints no stack trace.
func (*brief) SetMaxStackTraceSize(int) {}

// SetColorFormatter keeps nothing: brief prints no color.
func (*brief) SetColorFormatter(gojsonnet.ColorFormatter) {}

// place is where loc stands, file:line as go-jsonnet counts it, or "" for
// the selection's own code.
func place(loc ast.LocationRange) string {
	name := loc.FileName
	if name == "" || name == rootName || name == selection || !loc.Begin.IsSet() {
		return ""
	}
	return name + ":" + strconv.Itoa(loc.Begin.Line)
}

// selection is the name the selection's snippets are evaluated under.
const selection = "<errata selection>"

// evaluator evaluates the snippets of one selection on one VM, whose
// import cache keeps each file's value once.
type evaluator struct {
	vm      *gojsonnet.VM
	evals   int // the snippets evaluated, for the tests
	printed int // the bytes they printed, for the tests
}

// eval is the JSON jsonnet prints for expr, written over r, the root.
func (e *evaluator) eval(expr string) (string, error) {
	e.evals++
	out, err := e.vm.EvaluateAnonymousSnippet(selection, "local r = import "+quote(rootName)+";\n"+expr)
	if err != nil {
		return "", errors.New(strings.TrimSpace(err.Error()))
	}
	e.printed += len(out)
	return out, nil
}

// maxBatch is the most bytes of the expressions one snippet describes, a
// variable so a test can lower it:
// a selection describes the places of one step in snippets of at most
// this size, so a step over many places costs a few evaluations, and no
// snippet grows with the whole selection.
var maxBatch = 1 << 20

// describer is the Jsonnet function a snippet describes each place with:
// its type as std.type names it, and its visible fields, its length or
// its value. It evaluates what std.type of the place does and no more,
// besides a scalar's own value: a container's fields or items stay
// unevaluated. A string of more than 4096 characters it describes as
// null, so a batch prints no long string that the selection may only
// type, such as a filter's child that is no object; Text reads such a
// string alone, when it is asked for.
const describer = "local d(v) = local t = std.type(v); [t, if t == \"object\" then std.objectFields(v) else if t == \"array\" then std.length(v) else if t == \"function\" then null else if t == \"string\" && std.length(v) > 4096 then null else v];\n"

// node is a place of the evaluated value, as the expression that reaches
// it from the root, and what a snippet told of it: its type, and its
// visible fields, its length or its text. A long string's text is read
// only when Text is asked for it.
type node struct {
	e         *evaluator
	expr      string
	described bool
	long      bool
	typ       string
	fields    []string
	length    int
	text      string
}

var (
	_ evaltree.Node          = (*node)(nil)
	_ evaltree.Batcher       = (*node)(nil)
	_ evaltree.NumberEqualer = (*node)(nil)
)

// root is the evaluated value's top.
func (e *evaluator) root() *node { return &node{e: e, expr: "r"} }

// Prepare describes the nodes not yet described, as many in one snippet
// as maxBatch allows, in their order, so an error is the first node's
// that fails, as one by one.
func (n *node) Prepare(nodes []evaltree.Node) error {
	var batch []*node
	size := 0
	for _, x := range nodes {
		m := x.(*node)
		if m.described {
			continue
		}
		if size+len(m.expr) > maxBatch && len(batch) > 0 {
			if err := n.e.describe(batch); err != nil {
				return err
			}
			batch, size = nil, 0
		}
		batch = append(batch, m)
		size += len(m.expr)
	}
	if len(batch) == 0 {
		return nil
	}
	return n.e.describe(batch)
}

// describe evaluates the description of each of nodes in one snippet.
func (e *evaluator) describe(nodes []*node) error {
	var b strings.Builder
	b.WriteString(describer + "[")
	for i, m := range nodes {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("d(" + m.expr + ")")
	}
	b.WriteString("]")
	out, err := e.eval(b.String())
	if err != nil {
		return err
	}
	var got [][2]json.RawMessage
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != len(nodes) {
		return fmt.Errorf("the description of %d values printed %.200s", len(nodes), out)
	}
	for i, m := range nodes {
		if err := m.take(got[i]); err != nil {
			return err
		}
	}
	return nil
}

// take is n described by d, a type and what follows it.
func (n *node) take(d [2]json.RawMessage) error {
	if err := json.Unmarshal(d[0], &n.typ); err != nil {
		return fmt.Errorf("std.type printed %s: %w", d[0], err)
	}
	var err error
	switch n.typ {
	case "object":
		err = json.Unmarshal(d[1], &n.fields)
	case "array":
		err = json.Unmarshal(d[1], &n.length)
	case "string":
		n.long = string(d[1]) == "null"
		err = json.Unmarshal(d[1], &n.text)
	default:
		n.text = string(d[1])
	}
	if err != nil {
		return fmt.Errorf("jsonnet printed %.200s for a %s: %w", d[1], n.typ, err)
	}
	n.described = true
	return nil
}

// load describes n, unless a batch did.
func (n *node) load() error {
	if n.described {
		return nil
	}
	return n.e.describe([]*node{n})
}

// Kind is what the node is. A function is no value the tool prints.
func (n *node) Kind() (evaltree.Kind, error) {
	if err := n.load(); err != nil {
		return 0, err
	}
	switch n.typ {
	case "object":
		return evaltree.Object, nil
	case "array":
		return evaltree.Array, nil
	case "string":
		return evaltree.String, nil
	case "number":
		return evaltree.Number, nil
	case "boolean":
		return evaltree.Boolean, nil
	case "null":
		return evaltree.Null, nil
	}
	return 0, errors.New("the path reaches a function, which jsonnet does not print")
}

// Fields are the object's visible fields, in the order the jsonnet
// command prints them, which std.objectFields gives.
func (n *node) Fields() ([]string, error) {
	if err := n.load(); err != nil {
		return nil, err
	}
	return n.fields, nil
}

// Field is the object's visible field name: a hidden one jsonnet does not
// print.
func (n *node) Field(name string) (evaltree.Node, bool, error) {
	if err := n.load(); err != nil {
		return nil, false, err
	}
	if !slices.Contains(n.fields, name) {
		return nil, false, nil
	}
	return &node{e: n.e, expr: n.expr + "[" + quote(name) + "]"}, true, nil
}

// Len is the list's length.
func (n *node) Len() (int, error) {
	if err := n.load(); err != nil {
		return 0, err
	}
	return n.length, nil
}

// Item is the list's item i.
func (n *node) Item(i int) evaltree.Node {
	return &node{e: n.e, expr: n.expr + "[" + strconv.Itoa(i) + "]"}
}

// Text is the scalar as the jsonnet command prints it, a string without
// its quotes. A long string, which the description left out, it reads
// alone.
func (n *node) Text() (string, error) {
	if err := n.load(); err != nil {
		return "", err
	}
	if n.long {
		out, err := n.e.eval(n.expr)
		if err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(out), &n.text); err != nil {
			return "", fmt.Errorf("jsonnet printed %.200s for a string: %w", out, err)
		}
		n.long = false
	}
	return n.text, nil
}

// SameNumber reports whether the number equals the literal lit as
// jsonnet's own == compares them, as doubles: 0.1 equals the 0.1 jsonnet
// prints as 0.10000000000000001, and an integer past 2^53 equals each
// literal that rounds to the same double. The text jsonnet prints, with
// %.17g or %.0f, reads back as the double it printed.
func (n *node) SameNumber(lit string) (bool, error) {
	if err := n.load(); err != nil {
		return false, err
	}
	return sameNumber(lit, n.text), nil
}
