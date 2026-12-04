package msbuild

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// node is an element of a project file, with what MSBuild reads of it.
type node struct {
	name  string // its local name
	line  int    // the line of its <
	attrs []attr
	kids  []*node
	// text is its value as MSBuild reads a property's: the text, or the
	// one CDATA section, it holds, its references read, or "" when it holds
	// white space alone. plain is false for an element that holds anything
	// else, such as an element, a comment, or text beside a CDATA section,
	// whose value MSBuild reads as XML.
	text  string
	plain bool
}

// attr is an attribute: its name, its value with its references read, its
// line, and whether the file writes it with no tab, CR or LF, which XML
// reads as a space where a reference keeps them.
type attr struct {
	name, value string
	line        int
	plain       bool
}

// get is the attribute name of n, matched in exact case as MSBuild
// matches its attributes, and whether n has it. The parser has refused a
// file that writes one of them in another case.
func (n *node) get(name string) (attr, bool) {
	for _, a := range n.attrs {
		if a.name == name {
			return a, true
		}
	}
	return attr{}, false
}

// msbuildSpace is the namespace of a project file before SDK-style ones,
// which write none.
const msbuildSpace = "http://schemas.microsoft.com/developer/msbuild/2003"

// bytesPerNode is how many bytes of max_bytes allow one node of a project
// file, an element or an attribute, as the xml kind allows one for every 3:
// a .csproj or a .props holds one for every 16 to 34.
const bytesPerNode = 3

// maxDepth is the deepest a file nests elements. MSBuild's own files nest
// fewer than 10; the evaluation walks the tree by recursion.
const maxDepth = 1000

// parser builds a file's tree from encoding/xml's tokens, as the xml kind
// reads XML: UTF-8 only, a byte order mark skipped, no DTD read, and lines
// counted with lineend.
type parser struct {
	data []byte
	open []*node
	// shapes are the open elements' shapes, which decide the attributes
	// each child takes.
	shapes []*shape
	root   *node
	nodes  int64
	limit  int64
	// parts counts the tokens inside each open element: one run of text or
	// one CDATA section is a plain value, and anything more is not.
	parts []int
	// seen are the children of each open element that its shape's last or
	// once names, which decide where a later child may stand.
	seen [][]string
}

// parseFile reads data, the bytes of path, into its root element, which
// must be MSBuild's Project, refusing more than maxBytes/bytesPerNode
// nodes.
func parseFile(path string, data []byte, maxBytes int64) (*node, error) {
	if bytes.HasPrefix(data, []byte("\xff\xfe")) || bytes.HasPrefix(data, []byte("\xfe\xff")) {
		return nil, fmt.Errorf("%s: the file is UTF-16; errata reads XML in UTF-8 only", path)
	}
	p := &parser{data: data, limit: maxBytes / bytesPerNode}
	if err := p.read(); err != nil {
		return nil, fmt.Errorf("%s:%w", path, err)
	}
	return p.root, nil
}

// read decodes the file a token at a time.
func (p *parser) read() error {
	d := xml.NewDecoder(bytes.NewReader(p.data))
	d.CharsetReader = func(label string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("the file declares the encoding %s, and errata reads project files in UTF-8 only", label)
	}
	for {
		off := int(d.InputOffset())
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return p.finish()
		}
		if err != nil {
			return fmt.Errorf("%d: %w", lineend.Line(p.data, int(d.InputOffset())), err)
		}
		if err := p.token(tok, off, int(d.InputOffset())); err != nil {
			return err
		}
	}
}

// finish refuses a file with no root element.
func (p *parser) finish() error {
	if p.root == nil {
		return errors.New("1: the file holds no root element")
	}
	return nil
}

// token adds one token, which the file holds from byte off to end.
func (p *parser) token(tok xml.Token, off, end int) error {
	line := lineend.Line(p.data, off)
	switch t := tok.(type) {
	case xml.StartElement:
		return p.start(t, line, p.data[off:end])
	case xml.EndElement:
		p.end()
	case xml.CharData:
		return p.chars(t, p.data[off:end], line)
	case xml.Directive:
		return fmt.Errorf("%d: a <!%s>, whose DTD errata does not read, and MSBuild takes no project file with one", line, clip(string(t)))
	case xml.ProcInst:
		return p.instruction(t, line)
	default: // a comment, which makes no text of its own
		p.other()
	}
	return nil
}

// instruction adds a processing instruction t at line to the open element,
// or refuses one inside an element that takes only elements, as MSBuild
// does (MSB4067, naming the instruction's target). The XML declaration
// stands before the root, inside no element.
func (p *parser) instruction(t xml.ProcInst, line int) error {
	if len(p.open) > 0 && !p.shapes[len(p.shapes)-1].text {
		return p.onlyElements(line, "a processing instruction <?"+clip(t.Target)+"?>")
	}
	p.other()
	return nil
}

// onlyElements is MSBuild's refusal of what, at line, inside the open
// element, whose shape takes only elements: text, a CDATA section or a
// processing instruction.
func (p *parser) onlyElements(line int, what string) error {
	return fmt.Errorf("%d: <%s> holds %s, and MSBuild takes only elements there (MSB4067)", line, clip(p.open[len(p.open)-1].name), what)
}

// start opens an element at line, whose start tag is tag.
func (p *parser) start(t xml.StartElement, line int, tag []byte) error {
	s, err := p.admit(t, line)
	if err != nil {
		return err
	}
	if p.nodes += int64(1 + len(t.Attr)); p.nodes > p.limit {
		return fmt.Errorf("%d: the file holds more than %d elements and attributes, one for every %d bytes of max_bytes; set max_bytes higher", line, p.limit, bytesPerNode)
	}
	n := &node{name: t.Name.Local, line: line, plain: true, attrs: attrsOf(t.Attr, tag, line)}
	switch {
	case len(p.open) > 0:
		top := p.open[len(p.open)-1]
		top.kids = append(top.kids, n)
		p.other()
	case p.root != nil:
		return fmt.Errorf("%d: a second root element, <%s>, which XML refuses", line, clip(t.Name.Local))
	case t.Name.Local != "Project":
		return fmt.Errorf("%d: the root element is <%s>, and an MSBuild file's is <Project>", line, clip(t.Name.Local))
	default:
		p.root = n
	}
	p.open = append(p.open, n)
	p.shapes = append(p.shapes, s)
	p.parts = append(p.parts, 0)
	p.seen = append(p.seen, nil)
	return nil
}

// end closes the open element, whose end tag the decoder has matched.
func (p *parser) end() {
	n := p.open[len(p.open)-1]
	if strings.TrimLeft(n.text, " \t\r\n") == "" && p.parts[len(p.parts)-1] <= 1 && n.plain {
		n.text = ""
	}
	p.open = p.open[:len(p.open)-1]
	p.shapes = p.shapes[:len(p.shapes)-1]
	p.parts = p.parts[:len(p.parts)-1]
	p.seen = p.seen[:len(p.seen)-1]
}

// chars adds text or a CDATA section, raw in the file from line, to the
// open element. A second part, such as text beside a CDATA section, makes
// the element's value one MSBuild reads as XML. Inside an element that
// takes only elements, MSBuild passes over text that is white space alone,
// as .NET's char.IsWhiteSpace reads it once its references are read, a
// no-break space too, and refuses other text and any CDATA section, even
// one of white space (MSB4067).
func (p *parser) chars(t xml.CharData, raw []byte, line int) error {
	if len(p.open) == 0 {
		return nil
	}
	if !p.shapes[len(p.shapes)-1].text {
		return p.elementsOnly(t, raw, line)
	}
	n := p.open[len(p.open)-1]
	p.parts[len(p.parts)-1]++
	if p.parts[len(p.parts)-1] > 1 {
		n.plain = false
	}
	// Past the first part the element is no property's plain value, so its
	// text is not kept: a Project of many children would copy it each time.
	if p.parts[len(p.parts)-1] == 1 {
		n.text = string(t)
	}
	return nil
}

// elementsOnly refuses t, raw in the file from line, inside an element
// that takes only elements, unless it is text of white space alone.
func (p *parser) elementsOnly(t xml.CharData, raw []byte, line int) error {
	if bytes.HasPrefix(raw, []byte("<![CDATA[")) {
		return p.onlyElements(line, "a CDATA section")
	}
	if rest := bytes.TrimFunc(t, unicode.IsSpace); len(rest) > 0 {
		at := bytes.TrimLeftFunc(raw, unicode.IsSpace)
		return p.onlyElements(line+lineend.Count(raw, 0, len(raw)-len(at)), "the text "+strconv.Quote(clip(string(rest))))
	}
	return nil
}

// other counts an element, a comment or an instruction inside the open
// element, which leaves its value plain only when it holds nothing else.
func (p *parser) other() {
	if len(p.open) == 0 {
		return
	}
	p.parts[len(p.parts)-1] += 2
	p.open[len(p.open)-1].plain = false
}

// admit refuses an element t, at line, that MSBuild or the parser's bounds
// do not take: one in another namespace, one nested too deep, or one that
// writes an attribute MSBuild refuses there; else its shape.
func (p *parser) admit(t xml.StartElement, line int) (*shape, error) {
	if t.Name.Space != "" && t.Name.Space != msbuildSpace {
		return nil, fmt.Errorf("%d: <%s> is in the namespace %s, and MSBuild reads only its own", line, clip(t.Name.Local), clip(t.Name.Space))
	}
	if len(p.open) == maxDepth {
		return nil, fmt.Errorf("%d: the elements nest more than %d deep", line, maxDepth)
	}
	s := projectShape
	if len(p.shapes) > 0 {
		var err error
		if s, err = p.child(t.Name.Local, line); err != nil {
			return nil, err
		}
	}
	return s, checkAttrs(s, t, line)
}

// child is the shape of the open element's child name, at line, or why
// MSBuild refuses it there: by its name, or by where it stands among its
// siblings. It records the child where its place decides a later one's,
// each name once, so a Target of many OnErrors is read in linear time.
func (p *parser) child(name string, line int) (*shape, error) {
	i := len(p.shapes) - 1
	parent, in := p.shapes[i], clip(p.open[i].name)
	s := parent.kid(name)
	if s == nil {
		return nil, fmt.Errorf("%d: <%s> is no element MSBuild takes inside <%s> (%s)", line, clip(name), in, parent.code(name))
	}
	if why := parent.order(p.seen[i], name); why != "" {
		return nil, fmt.Errorf("%d: <%s> inside <%s> %s", line, clip(name), in, why)
	}
	if (parent.last[name] != "" || parent.once[name] != "") && !slices.Contains(p.seen[i], name) {
		p.seen[i] = append(p.seen[i], name)
	}
	return s, nil
}

// condLabel are the attributes MSBuild takes on most of its elements
// (ValidAttributesOnlyConditionAndLabel, ProjectParser.cs:32, MSBuild
// v18.12.2).
var condLabel = []string{"Condition", "Label"}

// itemAttrs are the attributes MSBuild knows on an item or an item
// definition, in the case it requires them (ProjectParser.cs:37). Their
// attributes of any other name are metadata.
var itemAttrs = []string{"Condition", "Label", "Include", "Exclude", "Remove", "KeepMetadata", "RemoveMetadata", "KeepDuplicates", "Update", "MatchOnMetadata", "MatchOnMetadataOptions"}

// taskAttrs are the attributes MSBuild knows on a task, in the case it
// requires them (XMakeAttributes.IsBadlyCasedSpecialTaskAttribute, called
// at ProjectParser.cs:677). A task's other attributes are its parameters.
var taskAttrs = []string{"Condition", "ContinueOnError", "MSBuildRuntime", "MSBuildArchitecture"}

// How a shape takes attributes besides its own.
const (
	only     = iota // no other: MSBuild refuses one (MSB4066)
	anyAttr         // any, unchecked: the Project, and what MSBuild does not parse
	metadata        // as an item's metadata, unless the name starts with _
	params          // as a task's parameters
)

// shape is what MSBuild's parser takes of an element (ProjectParser.cs):
// attrs, its attributes in exact case; how it takes others; and the shape
// of each child, by name in kids or else other, nil where MSBuild refuses
// any other child (MSB4067). refused names a child MSBuild refuses with
// its own error, which other would take, with that error's code. last
// names a child that only children of its own name may follow, and once a
// child MSBuild takes once at most, each with the code of MSBuild's error.
// text is whether it takes text, a CDATA section or a processing
// instruction among its children: a property, metadata and what MSBuild
// does not parse do, and every other element takes only elements
// (MSB4067).
type shape struct {
	attrs   []string
	rest    int
	kids    map[string]*shape
	other   *shape
	refused map[string]string
	last    map[string]string
	once    map[string]string
	text    bool
}

// projectShape is the shape of a project file's root, built once.
var projectShape = shapes()

// shapes builds the shapes of MSBuild's elements, from the Project down,
// each with its line in ProjectParser.cs, and each checked against MSBuild
// 18 (.NET SDK 10.0.404): the Project, a When and an Sdk element take any
// attribute, and a task any parameter, with a prefix or not. The Project,
// a Choose, a When, an Otherwise, an ImportGroup, an Import, a UsingTask,
// a task, an Output and an OnError take only the children named here; an
// Sdk element and a parameter take any. A Target takes any other child as
// a task, except an ItemDefinitionGroup (MSB4163), and after an OnError
// only another OnError (MSB4038). A Project takes one ProjectExtensions
// (MSB4079). What MSBuild does not parse is free: ProjectExtensions'
// children, a property's or metadata's XML, and a UsingTask's Task body.
// Text goes only in a property, metadata, a parameter, a Task body, an Sdk
// element, ProjectExtensions and what is free.
func shapes() *shape {
	free := &shape{rest: anyAttr, text: true}
	free.other = free
	leaf := func(attrs ...string) *shape { return &shape{attrs: attrs, other: free, text: true} }
	bare := func(attrs ...string) *shape { return &shape{attrs: attrs} }
	group := func(kid *shape) *shape { return &shape{attrs: condLabel, other: kid} }
	meta := leaf(condLabel...)                                                  // :406
	properties := group(leaf(condLabel...))                                     // :226, :232
	items := group(&shape{attrs: itemAttrs, rest: metadata, other: meta})       // :248, :267
	definitions := group(&shape{attrs: condLabel, rest: metadata, other: meta}) // :737, :756
	task := &shape{attrs: taskAttrs, rest: params, kids: map[string]*shape{
		"Output": bare("Condition", "Label", "TaskParameter", "ItemName", "PropertyName"), // :713
	}}
	target := &shape{attrs: []string{"Condition", "Label", "Name", "Inputs", "Outputs", "KeepDuplicateOutputs", "DependsOnTargets", "BeforeTargets", "AfterTargets", "Returns"}, other: task, kids: map[string]*shape{ // :596
		"PropertyGroup": properties, "ItemGroup": items,
		"OnError": bare("Condition", "Label", "ExecuteTargets"), // :638
	}, refused: map[string]string{"ItemDefinitionGroup": "MSB4163"}, // probed: any other child is a task
		last: map[string]string{"OnError": "MSB4038"}} // :620, :629, :652
	usingTask := &shape{attrs: []string{"Condition", "Label", "TaskName", "AssemblyFile", "AssemblyName", "TaskFactory", "Architecture", "Runtime", "RequiredPlatform", "RequiredRuntime", "Override"}, kids: map[string]*shape{ // :528
		"ParameterGroup": {other: leaf("ParameterType", "Output", "Required")}, // :496, :510
		"Task":           leaf("Evaluate"),                                     // :571
	}}
	imp := bare("Condition", "Label", "Project", "Sdk", "Version", "MinimumVersion") // :474
	branch := map[string]*shape{"PropertyGroup": properties, "ItemGroup": items, "ItemDefinitionGroup": definitions}
	choose := &shape{kids: map[string]*shape{"When": {attrs: condLabel, rest: anyAttr, kids: branch}, "Otherwise": {kids: branch}}} // :807, :855, :871
	branch["Choose"] = choose
	return &shape{attrs: []string{"Sdk"}, rest: anyAttr, kids: map[string]*shape{ // :153, any attribute on Project
		"PropertyGroup": properties, "ItemGroup": items, "ItemDefinitionGroup": definitions,
		"ImportGroup": {attrs: condLabel, kids: map[string]*shape{"Import": imp}}, // :434
		"Import":      imp, "UsingTask": usingTask, "Target": target, "Choose": choose,
		"ProjectExtensions": {other: free, text: true},                                                                      // :927
		"Sdk":               {attrs: []string{"Name", "Version", "MinimumVersion"}, rest: anyAttr, other: free, text: true}, // :939
	}, once: map[string]string{"ProjectExtensions": "MSB4079"}} // :929
}

// kid is the shape of s's child name, nil where s takes none of the name.
func (s *shape) kid(name string) *shape {
	if k, ok := s.kids[name]; ok {
		return k
	}
	if _, ok := s.refused[name]; ok {
		return nil
	}
	return s.other
}

// code is the code of MSBuild's error for a child name that s refuses.
func (s *shape) code(name string) string {
	if c, ok := s.refused[name]; ok {
		return c
	}
	return "MSB4067"
}

// order is why MSBuild refuses s's child name after seen, the children
// before it that s's last or once names, or "" when it takes it there.
func (s *shape) order(seen []string, name string) string {
	for _, n := range seen {
		if c := s.last[n]; c != "" && n != name {
			return "follows <" + n + ">, which MSBuild takes only after every other child (" + c + ")"
		}
		if c := s.once[n]; c != "" && n == name {
			return "is a second <" + n + ">, and MSBuild takes one (" + c + ")"
		}
	}
	return ""
}

// refuses is why MSBuild refuses the attribute name on an element of
// shape s, or "" when it takes it. A name of s's, or an item's on an item
// definition, written in another case is refused on every shape.
func (s *shape) refuses(name string) string {
	if slices.Contains(s.attrs, name) {
		return ""
	}
	known := s.attrs
	if s.rest == metadata {
		known = itemAttrs
	}
	if k := misnamed(name, known); k != "" {
		return "which MSBuild knows only as " + k + " and refuses in another case"
	}
	switch s.rest {
	case anyAttr, params:
		return ""
	case metadata:
		return metadataName(name)
	}
	return "which MSBuild does not take on this element (MSB4066)"
}

// metadataName is why MSBuild refuses name as an item's or an item
// definition's metadata, or "": an item's own attribute on an item
// definition, a name with a namespace's prefix, which is no element name
// (an xmlns is metadata), and a name that starts with _, which MSBuild reserves
// (ProjectParser.cs:356 to 390).
func metadataName(name string) string {
	switch {
	case slices.Contains(itemAttrs, name):
		return "which MSBuild takes on an item and refuses on an item definition"
	case strings.Contains(name, ":"):
		return "which MSBuild refuses as metadata, since it is no element name"
	case strings.HasPrefix(name, "_"):
		return "which MSBuild refuses as metadata, since it reserves the names that start with _"
	}
	return ""
}

// checkAttrs refuses an element t, of shape s at line, that writes an
// attribute MSBuild refuses there: MSBuild refuses the project, so it has
// no value.
func checkAttrs(s *shape, t xml.StartElement, line int) error {
	for _, a := range t.Attr {
		if why := s.refuses(attrName(a.Name)); why != "" {
			return fmt.Errorf("%d: <%s> writes the attribute %s, %s", line, clip(t.Name.Local), clip(attrName(a.Name)), why)
		}
	}
	return nil
}

// attrName is the attribute's name as MSBuild reads it: with its prefix,
// which encoding/xml gives as the namespace's.
func attrName(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// misnamed is the name of known that name writes in another case, or "".
func misnamed(name string, known []string) string {
	for _, k := range known {
		if name != k && asciiFold(name, k) {
			return k
		}
	}
	return ""
}

// attrsOf are the attributes of a start tag, tag its bytes in data, at the
// line each value starts on. A namespace declaration is no attribute
// MSBuild reads.
func attrsOf(as []xml.Attr, tag []byte, line int) []attr {
	var out []attr
	i := 1
	for _, a := range as {
		var v0, v1 int
		i, v0, v1 = nextAttr(tag, i)
		if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
			continue
		}
		raw := tag[v0:v1]
		out = append(out, attr{
			name: a.Name.Local, value: a.Value,
			line:  line + lineend.Count(tag, 0, v0),
			plain: !bytes.ContainsAny(raw, "\t\r\n"),
		})
	}
	return out
}

// nextAttr finds the attribute after byte i of tag, which the decoder has
// read: a name, =, and a quoted value, with white space around =. It
// returns the byte after the value and the value's span.
func nextAttr(tag []byte, i int) (int, int, int) {
	eq := i + bytes.IndexByte(tag[i:], '=')
	q := eq + 1 + len(tag[eq+1:]) - len(bytes.TrimLeft(tag[eq+1:], " \t\r\n"))
	end := q + 1 + bytes.IndexByte(tag[q+1:], tag[q])
	return end + 1, q + 1, end
}

// clip cuts s to a length a message may quote.
func clip(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}
