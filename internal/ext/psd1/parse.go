package psd1

import (
	"strconv"
	"strings"
	"unicode"
)

// kind is what a node of a data file is.
type kind int

const (
	scalar kind = iota // a string, a number, $true, $false, $null, or a value errata cannot vouch for
	array              // @( ), or a list of values with commas between them
	table              // a hashtable, @{ }
)

// node is one value of a data file. A scalar has its text, the value as
// PowerShell writes it, or what the file wrote when literal is false; an
// array that is not literal keeps where it ends instead, and its text is
// taken only if it is selected, so nested ones are not copied each. An
// array has its items as PowerShell reads them, an @( ) unrolled; a table
// its pairs in the file's order. An array errata cannot vouch for, such
// as an @( ) that unrolls a variable, is a scalar that is not literal.
type node struct {
	kind    kind
	text    string
	literal bool
	quoted  bool // a scalar that is a string
	off     int
	end     int // where an array errata cannot vouch for ends, its text being the file's from off to end
	items   []*node
	pairs   []pair
}

// pair is one key of a hashtable, as PowerShell reads it, and its value.
type pair struct {
	key   string
	off   int
	value *node
}

// maxDepth is the deepest a value nests: hashtables, @( ) and unary
// commas. Real files nest a few levels; the bound keeps the reader's
// recursion small whatever a file holds.
const maxDepth = 512

// parser reads a data file into nodes.
type parser struct {
	scanner
	depth    int
	nodes    int
	maxNodes int
}

// bom is the UTF-8 byte order mark, which may open the file.
const bom = "\xef\xbb\xbf"

// parseFile reads data, a data file: one hashtable, with only space,
// comments, line ends and semicolons around it. It holds at most maxNodes
// values.
func parseFile(data []byte, maxNodes int) (*node, error) {
	p := parser{scanner: scanner{data: data}, maxNodes: maxNodes}
	if p.at(bom) {
		p.pos = len(bom)
	}
	if _, err := p.lines(); err != nil {
		return nil, err
	}
	if !p.at("@{") {
		return nil, p.outside("a data file is one hashtable, @{ }, and the file does not start with one")
	}
	root, err := p.table()
	if err != nil {
		return nil, err
	}
	if _, err := p.separators(); err != nil {
		return nil, err
	}
	if p.pos < len(p.data) {
		return nil, p.outside("the hashtable is followed by more than space and comments")
	}
	return root, nil
}

// outside refuses a file that holds more than its hashtable. It is
// refused as PowerShell refuses it when the file holds no hashtable at
// all; with one, Import-PowerShellDataFile reads the first it finds, and
// a module manifest is refused, so errata declines it.
func (p *parser) outside(why string) error {
	if !strings.Contains(string(p.data), "@{") {
		return refuse(p.pos, "the file holds no hashtable, @{ }")
	}
	return decline(p.pos, why)
}

// count counts one more node at off, refusing one past maxNodes.
func (p *parser) count(off int) error {
	p.nodes++
	if p.nodes > p.maxNodes {
		return decline(off, "the file holds more than "+strconv.Itoa(p.maxNodes)+" values, one for each 8 bytes of max_bytes")
	}
	return nil
}

// enter goes one level deeper at off, refusing past maxDepth.
func (p *parser) enter(off int) error {
	p.depth++
	if p.depth > maxDepth {
		return decline(off, "values nest more than "+strconv.Itoa(maxDepth)+" levels deep")
	}
	return nil
}

// table reads the hashtable at pos, @{ then its pairs, each on a line of
// its own or after a semicolon, then }.
func (p *parser) table() (*node, error) {
	t := &node{kind: table, literal: true, off: p.pos}
	if err := p.enter(p.pos); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	p.pos += 2
	if _, err := p.lines(); err != nil {
		return nil, err
	}
	keys := newKeySet()
	for p.peek() != '}' {
		if p.pos == len(p.data) {
			return nil, refuse(t.off, "the hashtable @{ is not closed by }")
		}
		pr, err := p.pair()
		if err != nil {
			return nil, err
		}
		if err := keys.add(pr.key, pr.off); err != nil {
			return nil, err
		}
		t.pairs = append(t.pairs, pr)
		if err := p.endOfStatement('}', "the pairs of a hashtable are separated by a line end or ;"); err != nil {
			return nil, err
		}
	}
	p.pos++
	return t, p.count(t.off)
}

// endOfStatement reads what follows a pair or a statement: a line end or
// a semicolon, then any more of them, or else close, which ends the
// block.
func (p *parser) endOfStatement(close byte, why string) error {
	if err := p.space(); err != nil {
		return err
	}
	ended, err := p.separators()
	if err != nil {
		return err
	}
	if !ended && p.peek() != close {
		return refuse(p.pos, why)
	}
	return nil
}

// pair reads a key, =, and its value, which may start on a later line.
func (p *parser) pair() (pair, error) {
	off := p.pos
	key, err := p.key()
	if err != nil {
		return pair{}, err
	}
	if err := p.space(); err != nil {
		return pair{}, err
	}
	if p.peek() != '=' {
		return pair{}, refuse(p.pos, "a key is followed by = on its line")
	}
	p.pos++
	if _, err := p.lines(); err != nil {
		return pair{}, err
	}
	v, err := p.value()
	if err != nil {
		return pair{}, err
	}
	return pair{key: key, off: off, value: v}, nil
}

// key reads a key: a name of ASCII letters, digits and _ that does not
// start with a digit, or a string. errata declines a key PowerShell
// computes or that is a number, a variable or a name of other characters.
func (p *parser) key() (string, error) {
	off := p.pos
	switch c := p.peek(); {
	case isNameStart(c):
		p.run(isWordByte)
		return string(p.data[off:p.pos]), p.keyEnd(off)
	case p.opensString():
		return p.quotedKey(off)
	case c != 0 && strings.IndexByte(";=,", c) >= 0:
		return "", refuse(off, "a key is missing before "+strconv.Quote(string(c)))
	}
	return "", decline(off, "errata reads a key written as a name of ASCII letters, digits and _, or as a string in quotes")
}

// isNameStart reports whether c starts a key written without quotes: an
// ASCII letter or _.
func isNameStart(c byte) bool { return c == '_' || c < utf8Self && unicode.IsLetter(rune(c)) }

// opensString reports whether a string or a here-string starts at pos.
func (p *parser) opensString() bool {
	r, _ := p.rune(p.pos)
	return isSingle(r) || isDouble(r) || p.peek() == '@' && p.quoteAfter()
}

// quotedKey reads a key written as a string at off, which PowerShell
// takes as written unless it expands a variable.
func (p *parser) quotedKey(off int) (string, error) {
	v, err := p.stringValue()
	if err != nil {
		return "", err
	}
	if !v.literal {
		return "", decline(off, "the key holds a variable, which PowerShell expands, or a lone surrogate; errata reads a key the file writes whole")
	}
	return v.text, p.keyEnd(off)
}

// utf8Self is the first byte that is not ASCII.
const utf8Self = 0x80

// quoteAfter reports whether a quote follows the @ at pos, opening a
// here-string.
func (p *parser) quoteAfter() bool {
	r, size := p.rune(p.pos + 1)
	return size > 0 && (isSingle(r) || isDouble(r))
}

// keyEnd refuses a key that a character other than a blank, = or a
// comment follows: PowerShell refuses a key such as a-b or a.b.
func (p *parser) keyEnd(off int) error {
	switch c := p.peek(); {
	case isBlank(c) || c == '=' || p.at("<#"):
		return nil
	case c >= utf8Self:
		return decline(off, "a key written without quotes holds ASCII letters, digits and _ alone to errata; quote it")
	case p.pos == len(p.data) || p.newlineAt(p.pos) > 0:
		return refuse(off, "a key is followed by = on its line")
	}
	return refuse(off, "a key is followed by "+strconv.Quote(string(p.data[p.pos:p.pos+1]))+"; quote a key that holds it")
}

// value reads a value: one item, or items with commas between them, which
// make an array. A line end may follow a comma.
func (p *parser) value() (*node, error) {
	first, err := p.unary()
	if err != nil {
		return nil, err
	}
	if err := p.space(); err != nil {
		return nil, err
	}
	if p.peek() != ',' {
		return first, nil
	}
	list := &node{kind: array, literal: true, off: first.off, items: []*node{first}}
	for p.peek() == ',' {
		p.pos++
		if _, err := p.lines(); err != nil {
			return nil, err
		}
		item, err := p.unary()
		if err != nil {
			return nil, err
		}
		list.items = append(list.items, item)
		if err := p.space(); err != nil {
			return nil, err
		}
	}
	return list, p.count(list.off)
}

// unary reads an item: a value, or a comma before one, which makes an
// array of that one value.
func (p *parser) unary() (*node, error) {
	if p.peek() != ',' {
		return p.primary()
	}
	off := p.pos
	if err := p.enter(off); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	p.pos++
	if _, err := p.lines(); err != nil {
		return nil, err
	}
	inner, err := p.unary()
	if err != nil {
		return nil, err
	}
	return &node{kind: array, literal: true, off: off, items: []*node{inner}}, p.count(off)
}

// primary reads one value and checks what follows it.
func (p *parser) primary() (*node, error) {
	n, err := p.operand()
	if err != nil {
		return nil, err
	}
	return n, p.terminated()
}

// operand reads one value at pos.
func (p *parser) operand() (*node, error) {
	off := p.pos
	switch {
	case p.at("@{"):
		return p.table()
	case p.at("@("):
		return p.arrayExpression()
	case p.opensString():
		return p.stringValue()
	case p.peek() == '$':
		return p.variable()
	case p.isNumberStart():
		return p.numberNode(off)
	case p.missing():
		return nil, refuse(off, "a value is missing")
	}
	return nil, p.unread(off)
}

// stringValue reads the string or here-string at pos.
func (p *parser) stringValue() (*node, error) {
	r, _ := p.rune(p.pos)
	switch {
	case p.peek() == '@':
		return p.stringNode(p.hereString())
	case isSingle(r):
		return p.stringNode(p.singleQuoted())
	}
	return p.stringNode(p.doubleQuoted())
}

// numberNode reads the number at off. A backtick right after a number
// joins the two in one word to PowerShell, which it refuses as data, as a
// line continuation after a blank or a string is not.
func (p *parser) numberNode(off int) (*node, error) {
	text, literal, err := p.number()
	if err != nil {
		return nil, err
	}
	if p.peek() == '`' {
		return nil, refuse(p.pos, "a backtick right after a number makes one word of them, which PowerShell does not read as data; put a blank before it")
	}
	return &node{kind: scalar, text: text, literal: literal, off: off}, p.count(off)
}

// missing reports whether pos ends a statement where a value should be:
// the file's end, a line end, or ;, }, ) or =.
func (p *parser) missing() bool {
	return p.pos == len(p.data) || p.newlineAt(p.pos) > 0 || strings.IndexByte(";})=", p.peek()) >= 0
}

// unread declines a value errata does not read, naming what it is.
func (p *parser) unread(off int) error {
	switch c := p.peek(); {
	case c == '(':
		return decline(off, "a value in parentheses is an expression; errata reads a value the file writes whole")
	case c == '[':
		return decline(off, "a value with a type in brackets is converted by PowerShell; errata reads a value the file writes whole")
	case c == '+' || c == '-' || c == '!':
		return decline(off, "a value with an operator is computed by PowerShell; errata reads a value the file writes whole")
	case c >= utf8Self:
		return decline(off, "errata reads ASCII alone outside strings and comments")
	}
	return decline(off, "a word that is not in quotes is a command to PowerShell; errata reads no command, so quote a string")
}

// stringNode is the node of a string read.
func (p *parser) stringNode(s str, err error) (*node, error) {
	if err != nil {
		return nil, err
	}
	return &node{kind: scalar, text: s.text, literal: s.literal, quoted: true, off: s.off}, p.count(s.off)
}

// variable reads the variable at pos: $true, $false and $null in any case
// are their values; any other variable is a value PowerShell looks up,
// which is not literal.
func (p *parser) variable() (*node, error) {
	off := p.pos
	if err := p.variableName(off); err != nil {
		return nil, err
	}
	name := string(p.data[off:p.pos])
	n := &node{kind: scalar, text: name, off: off}
	for _, constant := range []struct{ name, text string }{{"$true", "True"}, {"$false", "False"}, {"$null", ""}} {
		if strings.EqualFold(name, constant.name) {
			n.text, n.literal = constant.text, true
		}
	}
	return n, p.count(off)
}

// variableName reads the $ at off and the name after it: one of ?, $ and
// ^, or a word with a drive or scope before a colon.
func (p *parser) variableName(off int) error {
	p.pos++
	switch c := p.peek(); {
	case c == '?' || c == '$' || c == '^':
		p.pos++
	case isWordByte(c):
		p.run(isWordByte)
		if p.peek() == ':' {
			p.pos++
			if p.run(isWordByte) == "" {
				return decline(off, "a variable's drive or scope is followed by its name")
			}
		}
	case c == ':':
		return refuse(off, "$: is no variable")
	default:
		return decline(off, "errata reads a variable written as $ and a name of ASCII letters, digits and _")
	}
	return nil
}

// terminated refuses a value followed by anything other than a blank, a
// line end, a comment, a line continuation, ;, ,, ) or }: PowerShell
// reads such text as a command or an expression.
func (p *parser) terminated() error {
	switch c := p.peek(); {
	case p.pos == len(p.data) || isBlank(c) || p.newlineAt(p.pos) > 0 || strings.IndexByte(";,)}#`", c) >= 0 || p.at("<#"):
		return nil
	case c >= utf8Self:
		return decline(p.pos, "errata reads ASCII alone outside strings and comments")
	}
	return decline(p.pos, "a value is followed by "+strconv.Quote(string(p.data[p.pos:p.pos+1]))+", which makes an expression or a command to PowerShell; errata reads a value the file writes whole")
}

// arrayExpression reads @( ) at pos: statements, each on a line of its own
// or after a semicolon. Its items are each statement's value, with the
// items of a statement's array taken one level out, as PowerShell runs
// the statements. A statement that is a variable, or an array errata
// cannot vouch for, may hold any number of items, so the array is not
// literal.
func (p *parser) arrayExpression() (*node, error) {
	a := &node{kind: array, literal: true, off: p.pos, items: []*node{}}
	if err := p.enter(p.pos); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	p.pos += 2
	if _, err := p.separators(); err != nil {
		return nil, err
	}
	for p.peek() != ')' {
		if p.pos == len(p.data) {
			return nil, refuse(a.off, "@( is not closed by )")
		}
		st, err := p.value()
		if err != nil {
			return nil, err
		}
		a.unroll(st)
		if err := p.endOfStatement(')', "the statements of @( ) are separated by a line end or ;"); err != nil {
			return nil, err
		}
	}
	p.pos++
	if !a.literal {
		return &node{kind: scalar, off: a.off, end: p.pos}, p.count(a.off)
	}
	return a, p.count(a.off)
}

// unroll adds a statement's value to the array: an array's items, or the
// value itself.
func (a *node) unroll(st *node) {
	switch {
	case st.kind == array:
		a.items = append(a.items, st.items...)
	case st.kind == scalar && !st.literal && !st.quoted:
		a.literal = false
	default:
		a.items = append(a.items, st)
	}
}

// keySet is the keys of one hashtable, to refuse a key written twice.
type keySet struct {
	lowered map[string]bool // each key, lowered
	outside bool            // a key holds a character outside printable ASCII
}

func newKeySet() keySet { return keySet{lowered: map[string]bool{}} }

// add adds key at off. PowerShell's parser refuses a hashtable that names
// one key twice in ASCII case, i and I included, in every culture. Keys
// outside ASCII it then compares by the current culture's rules, which
// count a ligature, a superscript or a Roman numeral equal to ASCII
// letters, pass over a soft hyphen, and under tr-TR take İ for i. errata
// cannot repeat that comparison, so it reads a key outside printable
// ASCII only alone in its hashtable.
func (ks *keySet) add(key string, off int) error {
	other := !asciiOnly(key)
	if (other || ks.outside) && len(ks.lowered) > 0 {
		return decline(off, "the hashtable holds a key outside printable ASCII beside another key, which PowerShell may compare equal to it by the culture's rules")
	}
	lowered := strings.ToLower(key)
	if ks.lowered[lowered] {
		return refuse(off, "the key "+strconv.Quote(key)+" is written twice in the hashtable; PowerShell compares keys without regard to case")
	}
	ks.lowered[lowered], ks.outside = true, ks.outside || other
	return nil
}

// asciiOnly reports whether s holds printable ASCII alone.
func asciiOnly(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' })
}
