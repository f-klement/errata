package webserver

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// maxWork is the most tokens the Caddyfile parser may copy while it
// splices imports in, as Caddy's parser does, token list by token list.
// An import of a snippet that imports itself never ends in Caddy, which
// refuses it as a cycle, and a chain of imports may grow without bound.
const maxWork = 1 << 22

// cblock is a server block as Caddy's parser returns it: its keys, the
// tokens of each directive, and whether it is a named route.
type cblock struct {
	keys     []ctok
	segments [][]ctok
	named    bool
}

// cparser parses a Caddyfile's tokens as Caddy 2.11's parser does
// (caddyconfig/caddyfile/parse.go), cursor at the current token.
type cparser struct {
	r        *reader
	toks     []ctok
	cursor   int
	nesting  int
	block    cblock
	eof      bool
	snippets map[string][]ctok
	work     *int
	graph    *importGraph
}

// importGraph is which file or snippet imports which, as Caddy's
// importGraph holds it to refuse an import that closes a cycle.
type importGraph struct {
	edges map[string][]string
}

// add adds the edges from from to each of tos, or refuses one that closes
// a cycle: to is from, or from is reached from to.
func (g *importGraph) add(from string, tos []string) error {
	for _, to := range tos {
		if to == from || g.reaches(to, from) {
			return fmt.Errorf("a cycle of imports exists between %s and %s", from, to)
		}
		if !slices.Contains(g.edges[from], to) {
			g.edges[from] = append(g.edges[from], to)
		}
	}
	return nil
}

// reaches reports whether to is reached from from by one edge or more.
func (g *importGraph) reaches(from, to string) bool {
	seen := map[string]bool{}
	var visit func(string) bool
	visit = func(n string) bool {
		for _, m := range g.edges[n] {
			if m == to {
				return true
			}
			if !seen[m] {
				seen[m] = true
				if visit(m) {
					return true
				}
			}
		}
		return false
	}
	return visit(from)
}

func (p *cparser) next() bool {
	if p.cursor < len(p.toks)-1 {
		p.cursor++
		return true
	}
	return false
}

// tok is the current token, or none past either end.
func (p *cparser) tok() ctok {
	if p.cursor < 0 || p.cursor >= len(p.toks) {
		return ctok{}
	}
	return p.toks[p.cursor]
}

func (p *cparser) val() string { return p.tok().text }

// isNewLine reports whether the current token starts a line.
func (p *cparser) isNewLine() bool {
	if p.cursor < 1 {
		return true
	}
	if p.cursor > len(p.toks)-1 {
		return false
	}
	return onNewLine(p.toks[p.cursor-1], p.toks[p.cursor])
}

// isNextOnNewLine reports whether the token after the current one starts
// a line, true when there is none.
func (p *cparser) isNextOnNewLine() bool {
	if p.cursor < 0 {
		return false
	}
	if p.cursor >= len(p.toks)-1 {
		return true
	}
	return onNewLine(p.toks[p.cursor], p.toks[p.cursor+1])
}

// nextOnSameLine moves to the next token when it is on the current line.
func (p *cparser) nextOnSameLine() bool {
	if p.cursor < 0 {
		p.cursor++
		return true
	}
	if p.cursor >= len(p.toks)-1 {
		return false
	}
	if !onNewLine(p.toks[p.cursor], p.toks[p.cursor+1]) {
		p.cursor++
		return true
	}
	return false
}

// nextArg moves to the next token on the current line that opens no block.
func (p *cparser) nextArg() bool {
	if !p.nextOnSameLine() {
		return false
	}
	if p.tok().isOpen() {
		p.cursor--
		return false
	}
	return true
}

// errf is an error at the current token.
func (p *cparser) errf(format string, args ...any) error {
	t := p.tok()
	return fmt.Errorf("%s:%d: %s", t.tok.file, t.tok.line, fmt.Sprintf(format, args...))
}

// caddy reads the entry's Caddyfile, with the snippets and files it
// imports, into a tree: the global options block, if any, as the
// directive global, each site block as the directive site with its
// addresses as arguments, and each named route under its name.
func (r *reader) caddy() (*tree, error) {
	toks, err := caddyTokens(r.root)
	if err != nil {
		return nil, err
	}
	work := 0
	p := &cparser{r: r, toks: toks, cursor: -1, work: &work, graph: &importGraph{edges: map[string][]string{}}}
	blocks, err := p.parseAll()
	if err != nil {
		return nil, err
	}
	top := &node{hasBlock: true}
	for i, b := range blocks {
		n, err := r.caddyBlock(i, b)
		if err != nil {
			return nil, err
		}
		top.block = append(top.block, n)
	}
	return &tree{top: top}, nil
}

// caddyBlock is the node of block b, the i-th of the file.
func (r *reader) caddyBlock(i int, b cblock) (*node, error) {
	n := &node{hasBlock: true}
	switch {
	case b.named:
		n.name = b.keys[0].tok
		n.name.text = b.keys[0].text
	case len(b.keys) == 0:
		name, err := r.globalName(i, b)
		if err != nil {
			return nil, err
		}
		n.name = name
	default:
		siteName(n, b)
	}
	return n, r.blockSegments(n, b)
}

// globalName is the name of the global options block b, the i-th of the
// file, which Caddy takes first alone.
func (r *reader) globalName(i int, b cblock) (token, error) {
	if i != 0 {
		return token{}, fmt.Errorf("%s: a block without any address is the global options block, and Caddy takes it first alone", r.root.Path)
	}
	name := token{text: "global", raw: "global", file: r.root.Path, line: 1, literal: true}
	if len(b.segments) > 0 {
		name.file, name.line = b.segments[0][0].tok.file, b.segments[0][0].tok.line
	}
	return name, nil
}

// siteName names n, the node of site block b, site, with its addresses as
// its arguments.
func siteName(n *node, b cblock) {
	k := b.keys[0].tok
	n.name = token{text: "site", raw: "site", file: k.file, line: k.line, literal: true}
	n.anyArg = true
	for _, key := range b.keys {
		t := key.tok
		t.text = key.text
		n.args = append(n.args, t)
	}
}

// blockSegments reads the directives of b's segments into n's block: a
// named route's block after its name and {, a site's directives each a
// segment of its own.
func (r *reader) blockSegments(n *node, b cblock) error {
	for _, seg := range b.segments {
		if b.named {
			kids, _, err := r.caddyChildren(seg[2:], 1)
			if err != nil {
				return err
			}
			n.block = kids
			continue
		}
		c, rest, err := r.caddyDirective(seg, 0)
		if err != nil {
			return err
		}
		if len(rest) > 0 && emptyBraces(rest[0]) {
			return fmt.Errorf("%s:%d: a {} that starts a line joins the directive %s before it, as Caddy groups tokens, and what that directive makes of it errata cannot tell", rest[0].tok.file, rest[0].tok.line, strconv.Quote(c.name.text))
		}
		if len(rest) > 0 {
			return fmt.Errorf("%s:%d: unexpected %s", rest[0].tok.file, rest[0].tok.line, strconv.Quote(rest[0].text))
		}
		n.block = append(n.block, c)
	}
	return nil
}

// caddyDirective is the directive at the start of seg, its arguments
// the tokens on its line and its block what a { at the line's end opens,
// and the tokens after it.
func (r *reader) caddyDirective(seg []ctok, nesting int) (*node, []ctok, error) {
	if err := r.count.add(); err != nil {
		return nil, nil, err
	}
	if nesting > maxBlockDepth {
		return nil, nil, fmt.Errorf("%s: blocks nest deeper than %d, past which errata reads no block", seg[0].tok.at(), maxBlockDepth)
	}
	n := &node{name: ctokToken(seg[0])}
	i := 1
	for i < len(seg) && !onNewLine(seg[i-1], seg[i]) && !seg[i].isClose() {
		if seg[i].isOpen() {
			n.hasBlock = true
			kids, rest, err := r.caddyChildren(seg[i+1:], nesting+1)
			n.block = kids
			return n, rest, err
		}
		n.args = append(n.args, ctokToken(seg[i]))
		i++
	}
	return n, seg[i:], nil
}

// caddyChildren are the directives of a block from toks, the tokens after
// its {, and the tokens after its }.
func (r *reader) caddyChildren(toks []ctok, nesting int) ([]*node, []ctok, error) {
	var kids []*node
	for len(toks) > 0 && !toks[0].isClose() {
		c, more, err := r.caddyDirective(toks, nesting)
		if err != nil {
			return nil, nil, err
		}
		kids = append(kids, c)
		toks = more
	}
	if len(toks) > 0 {
		toks = toks[1:]
	}
	return kids, toks, nil
}

// ctokToken is the token a value of t reports.
func ctokToken(t ctok) token {
	out := t.tok
	out.text = t.text
	return out
}

func (p *cparser) parseAll() ([]cblock, error) {
	var blocks []cblock
	for p.next() {
		p.block = cblock{}
		if err := p.begin(); err != nil {
			return nil, err
		}
		if len(p.block.keys) > 0 || len(p.block.segments) > 0 {
			blocks = append(blocks, p.block)
		}
		if p.nesting > 0 {
			return nil, p.errf("unexpected EOF")
		}
	}
	return blocks, nil
}

// begin reads a block from the cursor: its addresses, then a named
// route, a snippet's definition or the block's contents.
func (p *cparser) begin() error {
	if len(p.toks) == 0 {
		return nil
	}
	if err := p.addresses(); err != nil {
		return err
	}
	if p.eof {
		return nil
	}
	if p.oneKeyWrapped("&(") {
		return p.namedRoute()
	}
	if p.oneKeyWrapped("(") {
		return p.snippetDefinition()
	}
	return p.blockContents()
}

// oneKeyWrapped reports whether the block has one key, which starts with
// open and ends with ).
func (p *cparser) oneKeyWrapped(open string) bool {
	keys := p.block.keys
	return len(keys) == 1 && strings.HasPrefix(keys[0].text, open) && strings.HasSuffix(keys[0].text, ")")
}

// namedRoute reads the block of the named route &(name), its imports
// expanded, as one segment led by its name.
func (p *cparser) namedRoute() error {
	name := p.block.keys[0]
	name.text = strings.TrimSuffix(name.text[2:], ")")
	p.block.keys, p.block.named = []ctok{name}, true
	toks, err := p.blockTokens(true)
	if err != nil {
		return err
	}
	expanded, err := p.expandImportsInBlock(toks)
	if err != nil {
		return err
	}
	p.block.segments = [][]ctok{append([]ctok{name}, expanded...)}
	return nil
}

// snippetDefinition keeps the tokens of the snippet (name)'s block for
// the imports after it, and refuses a name defined twice.
func (p *cparser) snippetDefinition() error {
	name := strings.TrimSuffix(p.block.keys[0].text[1:], ")")
	if p.snippets == nil {
		p.snippets = map[string][]ctok{}
	}
	if _, ok := p.snippets[name]; ok {
		return p.errf("redeclaration of previously declared snippet %s", name)
	}
	toks, err := p.blockTokens(false)
	if err != nil {
		return err
	}
	for i := range toks {
		toks[i].snippet = name
	}
	p.snippets[name] = toks
	p.block.keys = nil
	return nil
}

// addresses reads a block's addresses into its keys, as Caddy's
// addresses does, importing what an import among them names.
func (p *cparser) addresses() error {
	expectingAnother := false
	for {
		done, err := p.address(&expectingAnother)
		if err != nil || done {
			return err
		}
	}
}

// atImport reports whether the cursor stands on an import that starts a
// line.
func (p *cparser) atImport() bool {
	return p.val() == "import" && p.isNewLine()
}

// address reads the token at the cursor as an address, or the end of the
// addresses, and reports whether they end there.
func (p *cparser) address(expectingAnother *bool) (bool, error) {
	value, t := p.val(), p.tok()
	if strings.HasPrefix(value, "@") {
		return true, p.errf("request matchers may not be defined globally, they must be in a site block; found %s", value)
	}
	if p.atImport() {
		return false, p.doImport(0)
	}
	if t.isOpen() {
		if *expectingAnother {
			return true, p.errf("expected another address but had %s; check for an extra comma", strconv.Quote(value))
		}
		return true, nil
	}
	if strings.HasSuffix(value, "{") && t.quoted == 0 {
		return true, p.errf("site addresses cannot end with a curly brace: %s", strconv.Quote(value))
	}
	if err := p.addKey(t, value, expectingAnother); err != nil {
		return true, err
	}
	return p.afterAddress(*expectingAnother)
}

// addKey takes value, the text of t, as an address, without a comma at
// its end, which means another address follows.
func (p *cparser) addKey(t ctok, value string, expectingAnother *bool) error {
	if value == "" {
		return nil
	}
	*expectingAnother = value[len(value)-1] == ','
	if *expectingAnother {
		value = value[:len(value)-1]
	}
	if strings.Contains(value, ",") {
		return p.errf("site addresses cannot contain a comma: %s", strconv.Quote(value))
	}
	if value != "" {
		t.text = value
		p.block.keys = append(p.block.keys, t)
	}
	return nil
}

// afterAddress moves past an address and reports whether the addresses
// end there: at the end of the file, or at a new line when no comma asks
// for another.
func (p *cparser) afterAddress(expectingAnother bool) (bool, error) {
	hasNext := p.next()
	if expectingAnother && !hasNext {
		return true, p.errf("unexpected EOF")
	}
	if !hasNext {
		p.eof = true
		return true, nil
	}
	return !expectingAnother && p.isNewLine(), nil
}

func (p *cparser) blockContents() error {
	braced := p.tok().isOpen()
	if !braced {
		p.cursor--
	}
	if err := p.directives(); err != nil {
		return err
	}
	if braced && !p.tok().isClose() {
		return p.errf("syntax error: unexpected token %s, expecting '}'", strconv.Quote(p.val()))
	}
	return nil
}

func (p *cparser) directives() error {
	for p.next() {
		if p.tok().isClose() {
			break
		}
		if p.val() == "import" {
			if err := p.doImport(1); err != nil {
				return err
			}
			p.cursor--
			continue
		}
		if err := p.directive(); err != nil {
			return err
		}
	}
	return nil
}

// directive reads the directive at the cursor into a segment of its
// own: the tokens up to the line after it, with its blocks.
func (p *cparser) directive() error {
	segment := []ctok{p.tok()}
	for p.next() {
		done, keep, err := p.directiveToken()
		if err != nil {
			return err
		}
		if done {
			p.block.segments = append(p.block.segments, segment)
			return nil
		}
		if keep {
			segment = append(segment, p.tok())
		}
	}
	p.block.segments = append(p.block.segments, segment)
	if p.nesting > 0 {
		return p.errf("unexpected EOF")
	}
	return nil
}

// directiveToken reads the token at the cursor within a directive, and
// reports whether the directive ended before it and whether it is part of
// the directive.
func (p *cparser) directiveToken() (done, keep bool, err error) {
	t := p.tok()
	switch {
	case t.isOpen():
		return false, true, p.openBrace()
	case emptyBraces(t):
		return false, true, p.braceAtEnd()
	case p.isNewLine() && p.nesting == 0:
		p.cursor--
		return true, false, nil
	case t.isClose():
		return false, true, p.closeBrace()
	case p.atImport():
		return false, false, p.importInDirective()
	}
	return false, true, nil
}

// openBrace opens a block, which Caddy takes at a line's end alone.
func (p *cparser) openBrace() error {
	p.nesting++
	if !p.isNextOnNewLine() {
		return p.errf("unexpected next token after '{' on same line")
	}
	if p.isNewLine() {
		return p.errf("unexpected '{' on a new line; did you mean to place the '{' on the previous line?")
	}
	return nil
}

// emptyBraces reports whether t is {} not written in quotes.
func emptyBraces(t ctok) bool { return t.text == "{}" && t.quoted == 0 }

// braceAtEnd refuses {} at a line's end, as Caddy does.
func (p *cparser) braceAtEnd() error {
	if p.isNextOnNewLine() {
		return p.errf("unexpected '{}' at end of line")
	}
	return nil
}

// closeBrace closes a block, or refuses a } with none open.
func (p *cparser) closeBrace() error {
	if p.nesting > 0 {
		p.nesting--
		return nil
	}
	return p.errf("unexpected '}' because no matching opening brace")
}

// importInDirective splices in what the import at the cursor names, and
// leaves the cursor before it.
func (p *cparser) importInDirective() error {
	if err := p.doImport(1); err != nil {
		return err
	}
	p.cursor--
	return nil
}

// blockTokens is the tokens of the block whose { is at the cursor, with
// its braces when retain is set, and leaves the cursor at its }.
func (p *cparser) blockTokens(retain bool) ([]ctok, error) {
	if !p.tok().isOpen() {
		return nil, p.errf("syntax error: unexpected token %s, expecting '{'", strconv.Quote(p.val()))
	}
	toks := []ctok{}
	if retain {
		toks = append(toks, p.tok())
	}
	toks, closed := p.tokensToClose(toks, retain)
	if !closed {
		return nil, p.errf("syntax error: unexpected EOF, expecting '}'")
	}
	return toks, nil
}

// tokensToClose is toks with the tokens after the cursor up to the } that
// closes the block open there, that } too when retain is set, and whether
// the file holds it.
func (p *cparser) tokensToClose(toks []ctok, retain bool) ([]ctok, bool) {
	nesting := 1
	for p.next() {
		nesting += braceDelta(p.tok())
		if nesting == 0 {
			if retain {
				toks = append(toks, p.tok())
			}
			return toks, true
		}
		toks = append(toks, p.toks[p.cursor])
	}
	return toks, false
}

// braceDelta is how t changes the nesting of blocks: 1 for a {, -1 for a
// }, 0 for any other token.
func braceDelta(t ctok) int {
	switch {
	case t.isOpen():
		return 1
	case t.isClose():
		return -1
	}
	return 0
}

// expandImportsInBlock is toks with what each import at a line's start
// names spliced in.
func (p *cparser) expandImportsInBlock(toks []ctok) ([]ctok, error) {
	q := &cparser{r: p.r, toks: toks, cursor: -1, snippets: p.snippets, work: p.work, graph: p.graph}
	for q.next() {
		if !q.atImport() {
			continue
		}
		if err := q.importInDirective(); err != nil {
			return nil, err
		}
	}
	return q.toks, nil
}

// doImport replaces the import at the cursor, its pattern and its
// arguments with the tokens of the snippet or the files it names, each
// placeholder of the arguments replaced, as Caddy's doImport does.
func (p *cparser) doImport(nesting int) error {
	at := p.tok()
	pattern, args, err := p.importLine()
	if err != nil {
		return err
	}
	if err := p.spend(1); err != nil {
		return err
	}
	imported, nodes, err := p.importedTokens(at, pattern)
	if err != nil {
		return err
	}
	if err := p.graph.add(p.importer(), nodes); err != nil {
		return p.errf("%v", err)
	}
	copied, err := p.substitute(imported, args, nesting)
	if err != nil {
		return err
	}
	return p.splice(copied, len(args))
}

// importLine reads the import's pattern and arguments, the rest of its
// line, and refuses a pattern errata cannot read and a block after it.
func (p *cparser) importLine() (string, []ctok, error) {
	if !p.nextArg() {
		return "", nil, p.errf("wrong argument count or unexpected line ending after 'import'")
	}
	pattern := p.val()
	if pattern == "" {
		return "", nil, p.errf("import requires a non-empty filepath")
	}
	if !p.tok().tok.literal {
		return "", nil, p.errf("the import's pattern %s is not literal, so errata cannot tell what it imports", p.tok().tok.raw)
	}
	var args []ctok
	for p.nextArg() {
		args = append(args, p.tok())
	}
	if p.nextOnSameLine() {
		return "", nil, p.errf("errata does not read the block of an import")
	}
	return pattern, args, nil
}

// spend counts n tokens of work, and refuses the imports past maxWork.
func (p *cparser) spend(n int) error {
	if *p.work += n; *p.work > maxWork {
		return errors.New("the Caddyfile's imports expand past what errata reads")
	}
	return nil
}

// importedTokens is the tokens of the snippet pattern names, or of the
// files it names, and the nodes of the import graph they come from.
func (p *cparser) importedTokens(at ctok, pattern string) ([]ctok, []string, error) {
	if s, ok := p.snippets[pattern]; ok && s != nil {
		var nodes []string
		if len(s) > 0 {
			nodes = []string{s[0].file + ":" + s[0].snippet}
		}
		return s, nodes, nil
	}
	return p.importFiles(at, pattern)
}

// importer is the node of the import graph the import at the cursor
// stands in: its file, and the snippet it was defined in.
func (p *cparser) importer() string {
	from := p.tok().file
	if p.tok().snippet != "" {
		from += ":" + p.tok().snippet
	}
	return from
}

// splice puts copied in place of the import at the cursor and its nargs
// arguments, and leaves the cursor before it.
func (p *cparser) splice(copied []ctok, nargs int) error {
	before := p.toks[:p.cursor-1-nargs]
	after := p.toks[p.cursor+1:]
	toks := make([]ctok, 0, len(before)+len(copied)+len(after))
	toks = append(append(append(toks, before...), copied...), after...)
	if err := p.spend(len(toks)); err != nil {
		return err
	}
	p.toks = toks
	p.cursor -= nargs + 1
	return nil
}

// manyWildcards reports whether pattern holds more than the one wildcard
// Caddy's import takes.
func manyWildcards(pattern string) bool {
	return strings.Count(pattern, "*") > 1 || strings.Count(pattern, "?") > 1 || strings.Contains(pattern, "[") && strings.Contains(pattern, "]")
}

// importFiles is the tokens of the files pattern names, relative to the
// directory of the file the import stands in, in the order Caddy reads
// them. A file errata was not sent, or a pattern it cannot list, makes the
// rule unknown: its tokens may change every block after it.
func (p *cparser) importFiles(at ctok, pattern string) ([]ctok, []string, error) {
	if manyWildcards(pattern) {
		return nil, nil, p.errf("glob pattern may only contain one wildcard (*), but has others: %s", pattern)
	}
	from := p.tok()
	files, err := p.r.included(at.tok, pattern, path.Dir(from.file))
	if err != nil {
		return nil, nil, err
	}
	var out []ctok
	var names []string
	for _, f := range files {
		names = append(names, f.Path)
		if strings.TrimSpace(string(f.Data)) == "" {
			continue
		}
		toks, err := caddyTokens(f)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, toks...)
	}
	return out, names, nil
}

// substitute is imported, each token marked as come through the import at
// the cursor, with the import's arguments in place of {args[n]}, {args.n}
// and {args[i:j]} and no {block}, as Caddy's doImport copies the tokens.
// At the top of a file, a snippet the imported file defines is copied as
// written. A token with none copied before it starts a line, though a
// dropped {block} came before it.
func (p *cparser) substitute(imported, args []ctok, nesting int) ([]ctok, error) {
	out := make([]ctok, 0, len(imported))
	sc := snippetScan{nesting: nesting}
	for _, t := range imported {
		t.imports = p.importEntry(t)
		sc.see(t, func() bool { return len(out) == 0 || onNewLine(out[len(out)-1], t) })
		var err error
		if out, err = appendImported(out, t, args, sc.maybe); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// importEntry is the import chain of t once it comes through the import
// at the cursor: the chain it came through, then this import.
func (p *cparser) importEntry(t ctok) string {
	entry := fmt.Sprintf("%s:%d (import)", p.tok().file, p.tok().line)
	if t.snippet != "" {
		entry = fmt.Sprintf("%s:%d (import %s)", p.tok().file, p.tok().line, t.snippet)
	}
	if t.imports != "" {
		entry = t.imports + "\x00" + entry
	}
	return entry
}

// snippetScan follows the tokens a file import copies, as Caddy's
// doImport does, to tell the snippets the file defines at its top: the
// place of a token on its line, whether a line starts with (name), whether
// the tokens are inside such a snippet, and the nesting of braces.
type snippetScan struct {
	maybe, maybeID bool
	index, nesting int
}

// see takes the next token t, which newLine reports starts a line.
func (s *snippetScan) see(t ctok, newLine func() bool) {
	if !s.maybe && s.nesting == 0 {
		s.place(t, newLine)
	}
	s.brace(t)
}

// place counts t's place on its line, and notes a line that starts with
// a snippet's name.
func (s *snippetScan) place(t ctok, newLine func() bool) {
	if newLine() {
		s.index = 0
	} else {
		s.index++
	}
	if s.index == 0 && snippetName(t.text) {
		s.maybeID = true
	}
}

// snippetName reports whether text is written as a snippet's name, (name).
func snippetName(text string) bool {
	return len(text) >= 3 && strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")")
}

// brace follows the nesting t opens or closes, a snippet starting at the
// { after its name and ending at its }.
func (s *snippetScan) brace(t ctok) {
	switch {
	case t.isOpen():
		s.nesting++
		if s.opensSnippet() {
			s.maybe, s.maybeID = true, false
		}
	case t.isClose():
		s.nesting--
		if s.nesting == 0 && s.maybe {
			s.maybe = false
		}
	}
}

// opensSnippet reports whether the { just read opens a snippet: second on
// a line that starts with its name, at the top.
func (s *snippetScan) opensSnippet() bool {
	return s.index == 1 && s.maybeID && s.nesting == 1
}

// appendImported is out with t as an import copies it: a {block} dropped
// outside a snippet, a snippet's tokens as written, and the arguments in
// place of their placeholders.
func appendImported(out []ctok, t ctok, args []ctok, inSnippet bool) ([]ctok, error) {
	if blockPlaceholder(t.text) {
		if inSnippet {
			out = append(out, t)
		}
		return out, nil
	}
	if inSnippet {
		return append(out, t), nil
	}
	if from, to, ok := variadic(t.text, len(args)); ok {
		for _, a := range args[from:to] {
			c := t
			c.text, c.tok = a.text, a.tok
			out = append(out, c)
		}
		return out, nil
	}
	c, err := replaceArgs(t, args)
	if err != nil {
		return nil, err
	}
	return append(out, c), nil
}

// blockPlaceholder reports whether text is {block} or {blocks.name}.
func blockPlaceholder(text string) bool {
	return text == "{block}" || strings.HasPrefix(text, "{blocks.") && strings.HasSuffix(text, "}")
}

// variadic is the range {args[i:j]} names when the token is that
// placeholder alone and the range lies within the arguments, as Caddy's
// parseVariadic reads it.
func variadic(text string, n int) (int, int, bool) {
	a, b, ok := variadicBounds(text)
	if !ok {
		return 0, 0, false
	}
	from, okFrom := atoiOr(a, 0)
	to, okTo := atoiOr(b, n)
	if !okFrom || !okTo || from < 0 || from > to || to > n {
		return 0, 0, false
	}
	return from, to, true
}

// variadicBounds is the text of i and j in {args[i:j]}, when text is that.
func variadicBounds(text string) (string, string, bool) {
	if !strings.HasPrefix(text, "{args[") || !strings.HasSuffix(text, "]}") {
		return "", "", false
	}
	r := strings.TrimSuffix(strings.TrimPrefix(text, "{args["), "]}")
	if r == "" {
		return "", "", false
	}
	a, b, found := strings.Cut(r, ":")
	if !found || strings.Contains(a, "}") || strings.Contains(b, "{") {
		return "", "", false
	}
	return a, b, true
}

// atoiOr is the number s writes, or def for an empty s, and whether s is
// one.
func atoiOr(s string, def int) (int, bool) {
	if s == "" {
		return def, true
	}
	v, err := strconv.Atoi(s)
	return v, err == nil
}

// replaceArgs is t with each {args[n]} and {args.n} its text holds
// replaced by argument n, as Caddy's replacer replaces the placeholders it
// knows; one it does not know stays. errata refuses an escaped brace,
// which the replacer unescapes by rules errata does not port.
func replaceArgs(t ctok, args []ctok) (ctok, error) {
	text := t.text
	if escapedBrace(text) {
		return t, fmt.Errorf("%s: an imported token holds an escaped brace, which errata does not read", t.tok.at())
	}
	r := argReplacer{text: text, args: args, literal: true}
	r.scan()
	return r.apply(t), nil
}

// escapedBrace reports whether text holds \{ or \}.
func escapedBrace(text string) bool {
	return strings.Contains(text, "\\{") || strings.Contains(text, "\\}")
}

// scan replaces each placeholder of the text that names an argument.
func (r *argReplacer) scan() {
	for i := 0; i < len(r.text); i++ {
		if r.text[i] != '{' {
			continue
		}
		end, more := r.placeholder(i)
		if !more {
			return
		}
		i = end
	}
}

// apply is t with the replaced text, literal when every argument it took
// is and nothing else in it is computed, or with the argument's own token
// when one placeholder was the whole of it.
func (r *argReplacer) apply(t ctok) ctok {
	if r.used == 0 {
		return t
	}
	r.b.WriteString(r.text[r.last:])
	t.text = r.b.String()
	if r.whole {
		t.tok = r.tok
	} else {
		t.tok.literal = r.literal && !t.env && !hasPlaceholder(t.text)
		t.tok.raw = t.text
	}
	return t
}

// argReplacer is a token's text with its arguments' placeholders being
// replaced: the text written so far and where it got to, how many it
// replaced, whether all are literal, and whether one placeholder was the
// whole token, with that argument's token.
type argReplacer struct {
	text           string
	args           []ctok
	b              strings.Builder
	last, used     int
	literal, whole bool
	tok            token
}

// placeholder reads the placeholder whose { is at i, replacing it when it
// names an argument, and is where it ends, or false when no placeholder
// can start there.
func (r *argReplacer) placeholder(i int) (int, bool) {
	if i > len(r.text)-3 {
		return 0, false
	}
	j := strings.IndexByte(r.text[i:], '}')
	if j < 0 {
		return 0, false
	}
	end := i + j
	if a, ok := argOf(r.text[i+1:end], len(r.args)); ok {
		r.take(i, end, r.args[a])
	}
	return end, true
}

// take replaces the placeholder from i to end with argument a.
func (r *argReplacer) take(i, end int, a ctok) {
	r.b.WriteString(r.text[r.last:i])
	r.b.WriteString(a.text)
	r.literal = r.literal && a.tok.literal
	r.used++
	r.whole = i == 0 && end == len(r.text)-1
	if r.whole {
		r.tok = a.tok
	}
	r.last = end + 1
}

// argOf is the argument a placeholder's key names, as Caddy's args
// replacer reads args.n and args[n], and whether it names one.
func argOf(key string, n int) (int, bool) {
	num, ok := argKey(key)
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(num)
	if err != nil || i < 0 || i >= n {
		return 0, false
	}
	return i, true
}

// argKey is the number a key args.n or args[n] writes, and whether the
// key is one; args[i:j] is not.
func argKey(key string) (string, bool) {
	switch {
	case strings.HasPrefix(key, "args.") && len(key) > len("args."):
		return key[len("args."):], true
	case strings.HasPrefix(key, "args[") && strings.HasSuffix(key, "]") && len(key) > len("args[]"):
		num := key[len("args[") : len(key)-1]
		return num, !strings.Contains(num, ":")
	}
	return "", false
}
