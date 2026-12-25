package helmfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// A .gotmpl state file is a Go template that Helmfile renders, a part at a
// time, before it reads the YAML the render gives. The kind never renders
// it. It parses the part with text/template's own parser, the one Helmfile
// renders with, and reads a skeleton of it: the part's text with every
// action blanked, and a mark in the place of each action that prints
// something. What the template computes is then not literal, and what it
// may write that the skeleton does not show makes the part open:
//
//   - a scalar that holds an action's mark is not literal, and so is every
//     value on a line inside an if, with or range block, which may be
//     written once, many times or not at all;
//   - a block, and an action that prints where a key or an item would
//     stand, make the part open: a release, a key or a value the kind does
//     not find there may still be in the render, so the kind refuses to
//     say there is none;
//   - an action that prints where a key or an item would stand, an else
//     branch with text in it, which the skeleton leaves out, and a
//     template call make the part wide open: every value of it is not
//     literal, since the render may hold another of the same name;
//   - so does any other action that prints, and it makes the part open,
//     unless its pipeline ends in quote or toJson, which print one line:
//     what an action prints may hold a line end, as toYaml, nindent or a
//     value with a newline gives, and write keys and releases the
//     skeleton does not show (the owner's rule for #94).
//
// A trim marker, {{- or -}}, takes white space out of the render, which
// the skeleton keeps so that its lines are the file's lines. The kind reads
// the render's own text too, with the marks, and refuses a part where the
// two read as different YAML: a trim that joins two lines.

// mark opens and closes an action's mark in a skeleton. They are private
// use characters, which YAML takes in any scalar.
const (
	markOpen  = ""
	markClose = ""
)

// skeleton is a .gotmpl part as the kind reads it.
type skeleton struct {
	docs []*core.Node
	// actions are the actions that print, by their mark's number, as the
	// template writes them.
	actions []string
	// blocks are the line spans of the part, in the file's lines, inside
	// an if, with or range block.
	blocks []lineSpan
	open   bool
	wide   bool
}

// lineSpan is the lines from first to last, both held.
type lineSpan struct{ first, last int }

// templated reports whether text holds an action's mark.
func templated(text string) bool { return strings.Contains(text, markOpen) }

// inBlock reports whether line lies inside a block of the part.
func (sk *skeleton) inBlock(line int) bool {
	for _, b := range sk.blocks {
		if b.first <= line && line <= b.last {
			return true
		}
	}
	return false
}

// written is text with each action's mark replaced by the action as the
// template writes it.
func (sk *skeleton) written(text string) string {
	for {
		i := strings.Index(text, markOpen)
		if i < 0 {
			return text
		}
		j := strings.Index(text[i:], markClose)
		if j < 0 {
			return text
		}
		n, err := strconv.Atoi(text[i+len(markOpen) : i+j])
		action := ""
		if err == nil && n < len(sk.actions) {
			action = sk.actions[n]
		}
		text = text[:i] + action + text[i+j+len(markClose):]
	}
}

// skeletonBuilder walks a part's parse tree.
type skeletonBuilder struct {
	src string
	// kept is, for each byte of src, whether it is text the render keeps:
	// text outside every else branch.
	kept []bool
	// marks are the marks to write, by the byte of src they stand at: the
	// {{ of an action that prints.
	marks  map[int]string
	render strings.Builder
	sk     *skeleton
}

// readTemplate reads part, a .gotmpl part that starts at line first of
// file, into its skeleton.
func readTemplate(file string, first int, part string) (*skeleton, error) {
	t := parse.New(file)
	t.Mode = parse.SkipFuncCheck
	if _, err := t.Parse(part, "", "", map[string]*parse.Tree{}); err != nil {
		return nil, fmt.Errorf("%s:%d: Helmfile cannot parse the part as a Go template: %w", file, first, err)
	}
	b := &skeletonBuilder{src: part, kept: make([]bool, len(part)), marks: map[int]string{}, sk: &skeleton{}}
	b.list(t.Root, true)
	lines, err := b.parse(b.lines(), first)
	if err != nil {
		return nil, fmt.Errorf("%s:%d: the part's YAML around its template is not YAML the kind reads: %w", file, first, err)
	}
	rendered, err := yaml.Parse([]byte(b.render.String()))
	if err != nil || !sameDocs(lines, rendered) {
		return nil, fmt.Errorf("%s:%d: a trim marker, {{- or -}}, joins lines of the part, which the kind does not read", file, first)
	}
	b.sk.docs = lines
	b.placed()
	for i := range b.sk.blocks {
		b.sk.blocks[i].first += first - 1
		b.sk.blocks[i].last += first - 1
	}
	return b.sk, nil
}

// parse reads the skeleton's YAML, its lines shifted to the file's: the
// part starts at line first.
func (b *skeletonBuilder) parse(text string, first int) ([]*core.Node, error) {
	docs, err := yaml.Parse([]byte(strings.Repeat("\n", first-1) + text))
	return docs, err
}

// lines is the skeleton with the file's lines: kept text as it is, each
// mark at its action's {{, and of each run of bytes the render drops, the
// white space a trim marker takes as it is and the actions' bytes but
// their line ends left out.
func (b *skeletonBuilder) lines() string {
	var out strings.Builder
	for i := 0; i < len(b.src); {
		if b.kept[i] {
			out.WriteByte(b.src[i])
			i++
			continue
		}
		j := i
		for j < len(b.src) && !b.kept[j] {
			j++
		}
		b.dropped(&out, i, j)
		i = j
	}
	return out.String()
}

// dropped writes the run of src from i to j that the render drops: the
// white space before its first {{ and after its last }}, which a trim
// marker takes and the skeleton keeps, and between them the marks and the
// line ends alone.
func (b *skeletonBuilder) dropped(out *strings.Builder, i, j int) {
	run := b.src[i:j]
	first, last := strings.Index(run, "{{"), strings.LastIndex(run, "}}")
	if first < 0 || last < first {
		out.WriteString(run)
		return
	}
	out.WriteString(run[:first])
	for k := i + first; k < i+last+2; k++ {
		if m, ok := b.marks[k]; ok {
			out.WriteString(m)
		}
		if b.src[k] == '\n' {
			out.WriteByte('\n')
		}
	}
	out.WriteString(run[last+2:])
}

// list walks the nodes of l; kept is whether the render keeps their text,
// false inside an else branch.
func (b *skeletonBuilder) list(l *parse.ListNode, kept bool) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		b.node(n, kept)
	}
}

// node walks n.
func (b *skeletonBuilder) node(n parse.Node, kept bool) {
	if br := branchOf(n); br != nil {
		b.branch(br, kept)
		return
	}
	switch n := n.(type) {
	case *parse.TextNode:
		b.text(n, kept)
	case *parse.ActionNode:
		if len(n.Pipe.Decl) == 0 {
			if kept && !oneLine(n.Pipe) {
				b.sk.open, b.sk.wide = true, true
			}
			b.print(int(n.Pos), n.String(), kept)
		}
	case *parse.TemplateNode:
		b.sk.wide = true
		b.print(int(n.Pos), n.String(), kept)
	}
}

// oneLine reports whether pipe prints one line whatever its input: its
// last command calls quote or toJson, which escape a line end.
func oneLine(pipe *parse.PipeNode) bool {
	last := pipe.Cmds[len(pipe.Cmds)-1]
	id, ok := last.Args[0].(*parse.IdentifierNode)
	return ok && (id.Ident == "quote" || id.Ident == "toJson")
}

// text keeps the bytes of n, text outside every action, when kept holds.
func (b *skeletonBuilder) text(n *parse.TextNode, kept bool) {
	if !kept {
		return
	}
	for i := range n.Text {
		b.kept[int(n.Pos)+i] = true
	}
	b.render.Write(n.Text)
}

// branchOf is the branches of an if, a with or a range, nil for any other
// node.
func branchOf(n parse.Node) *parse.BranchNode {
	switch n := n.(type) {
	case *parse.IfNode:
		return &n.BranchNode
	case *parse.WithNode:
		return &n.BranchNode
	case *parse.RangeNode:
		return &n.BranchNode
	}
	return nil
}

// print adds the mark of an action that prints, at the {{ before pos. An
// action that stands first on its line prints where a key or an item
// would stand, and may print any YAML there: its mark is a comment, which
// placed finds in no scalar, so the part is wide open.
func (b *skeletonBuilder) print(pos int, action string, kept bool) {
	if !kept {
		return
	}
	at := max(strings.LastIndex(b.src[:pos], "{{"), 0)
	m := markOpen + strconv.Itoa(len(b.sk.actions)) + markClose
	b.sk.actions = append(b.sk.actions, action)
	if strings.TrimSpace(b.keptBefore(strings.LastIndexByte(b.src[:at], '\n')+1, at)) == "" {
		m = "#" + m
	}
	b.marks[at] = m
	b.render.WriteString(m)
}

// branch walks an if, with or range block: its body is kept once and its
// lines marked, and an else branch with text in it makes the part wide
// open.
func (b *skeletonBuilder) branch(n *parse.BranchNode, kept bool) {
	b.sk.open = true
	if kept {
		last := lastPos(n.List, int(n.Pos))
		b.sk.blocks = append(b.sk.blocks, lineSpan{lineAtOff(b.src, int(n.Pos)), lineAtOff(b.src, last)})
	}
	b.list(n.List, kept)
	if n.ElseList != nil {
		if hasText(n.ElseList) {
			b.sk.wide = true
		}
		b.list(n.ElseList, false)
	}
}

// lastPos is the last byte of l, or from when l holds nothing.
func lastPos(l *parse.ListNode, from int) int {
	last := from
	if l == nil {
		return last
	}
	for _, n := range l.Nodes {
		end := int(n.Position())
		switch n := n.(type) {
		case *parse.TextNode:
			end += max(len(n.Text)-1, 0)
		case *parse.IfNode:
			end = max(lastPos(n.List, end), lastPos(n.ElseList, end))
		case *parse.WithNode:
			end = max(lastPos(n.List, end), lastPos(n.ElseList, end))
		case *parse.RangeNode:
			end = max(lastPos(n.List, end), lastPos(n.ElseList, end))
		}
		last = max(last, end)
	}
	return last
}

// hasText reports whether l holds text other than white space, or an
// action that prints, anywhere below it.
func hasText(l *parse.ListNode) bool {
	return l != nil && slices.ContainsFunc(l.Nodes, nodeHasText)
}

// nodeHasText reports whether n is or holds text other than white space,
// or an action that prints.
func nodeHasText(n parse.Node) bool {
	if br := branchOf(n); br != nil {
		return hasText(br.List) || hasText(br.ElseList)
	}
	switch n := n.(type) {
	case *parse.TextNode:
		return strings.TrimSpace(string(n.Text)) != ""
	case *parse.ActionNode:
		return len(n.Pipe.Decl) == 0
	case *parse.TemplateNode:
		return true
	}
	return false
}

// placed makes the part wide open when an action's mark is in no scalar,
// as in a comment, where the action may print lines of YAML.
func (b *skeletonBuilder) placed() {
	inScalar := map[string]bool{}
	for _, d := range b.sk.docs {
		eachScalar(d, func(text string) {
			for rest := text; ; {
				i := strings.Index(rest, markOpen)
				if i < 0 {
					break
				}
				j := strings.Index(rest[i:], markClose)
				if j < 0 {
					break
				}
				inScalar[rest[i:i+j+len(markClose)]] = true
				rest = rest[i+j:]
			}
		})
	}
	for _, m := range b.marks {
		if !inScalar[m] {
			b.sk.open, b.sk.wide = true, true
		}
	}
}

// keptBefore is the kept text of src from start to at.
func (b *skeletonBuilder) keptBefore(start, at int) string {
	var out strings.Builder
	for i := start; i < at; i++ {
		if b.kept[i] {
			out.WriteByte(b.src[i])
		}
	}
	return out.String()
}

// eachScalar calls f with the text of each scalar under n, each key of a
// mapping among them.
func eachScalar(n *core.Node, f func(string)) {
	switch n.Shape {
	case core.Scalar:
		f(n.Text)
	case core.Mapping:
		for i, k := range n.Keys {
			f(k)
			eachScalar(n.Vals[i], f)
		}
	case core.Sequence:
		for _, it := range n.Items {
			eachScalar(it, f)
		}
	}
}

// sameDocs reports whether a and b are the same YAML, their lines aside.
func sameDocs(a, b []*core.Node) bool {
	return slices.EqualFunc(a, b, sameNode)
}

// sameNode reports whether a and b are the same YAML, their lines aside.
func sameNode(a, b *core.Node) bool {
	return sameScalar(a, b) && slices.Equal(a.Keys, b.Keys) && slices.EqualFunc(a.Vals, b.Vals, sameNode) &&
		slices.EqualFunc(a.Items, b.Items, sameNode)
}

// sameScalar reports whether a and b have one shape, type, form and text.
func sameScalar(a, b *core.Node) bool {
	return a.Shape == b.Shape && a.Type == b.Type && a.Form == b.Form && a.NotLiteral == b.NotLiteral && a.Text == b.Text
}

// lineAtOff is the line, counted from 1, that holds byte off of text.
func lineAtOff(text string, off int) int {
	return lineend.Line([]byte(text), min(max(off, 0), len(text)))
}
