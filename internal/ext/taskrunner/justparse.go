package taskrunner

import (
	"fmt"
	"slices"
	"strings"
)

// jArity is how many arguments a function takes, Function::argc.
type jArity [2]int

var (
	arNullary    = jArity{0, 0}
	arUnary      = jArity{1, 1}
	arUnaryOpt   = jArity{1, 2}
	arUnaryPlus  = jArity{1, 1 << 30}
	arBinary     = jArity{2, 2}
	arBinaryPlus = jArity{2, 1 << 30}
	arTernary    = jArity{3, 3}
)

// justFunctions are just 1.43.1's functions, src/function.rs: a call of
// any other name, or with another count of arguments, makes just refuse
// the file.
var justFunctions = map[string]jArity{
	"absolute_path": arUnary, "append": arBinary, "arch": arNullary, "blake3": arUnary, "blake3_file": arUnary,
	"cache_directory": arNullary, "canonicalize": arUnary, "capitalize": arUnary, "choose": arBinary, "clean": arUnary,
	"config_directory": arNullary, "config_local_directory": arNullary, "data_directory": arNullary,
	"data_local_directory": arNullary, "datetime": arUnary, "datetime_utc": arUnary, "encode_uri_component": arUnary,
	"env": arUnaryOpt, "env_var": arUnary, "env_var_or_default": arBinary, "error": arUnary,
	"executable_directory": arNullary, "extension": arUnary, "file_name": arUnary, "file_stem": arUnary,
	"home_directory": arNullary, "invocation_directory": arNullary, "invocation_directory_native": arNullary,
	"is_dependency": arNullary, "join": arBinaryPlus, "just_executable": arNullary, "just_pid": arNullary,
	"justfile": arNullary, "justfile_directory": arNullary, "kebabcase": arUnary, "lowercamelcase": arUnary,
	"lowercase": arUnary, "module_directory": arNullary, "module_file": arNullary, "num_cpus": arNullary, "os": arNullary,
	"os_family": arNullary, "parent_directory": arUnary, "path_exists": arUnary, "prepend": arBinary, "quote": arUnary,
	"read": arUnary, "replace": arTernary, "replace_regex": arTernary, "require": arUnary, "semver_matches": arBinary,
	"sha256": arUnary, "sha256_file": arUnary, "shell": arUnaryPlus, "shoutykebabcase": arUnary,
	"shoutysnakecase": arUnary, "snakecase": arUnary, "source_directory": arNullary, "source_file": arNullary,
	"style": arUnary, "titlecase": arUnary, "trim": arUnary, "trim_end": arUnary, "trim_end_match": arBinary,
	"trim_end_matches": arBinary, "trim_start": arUnary, "trim_start_match": arBinary, "trim_start_matches": arBinary,
	"uppercamelcase": arUnary, "uppercase": arUnary, "uuid": arNullary, "which": arUnary, "without_extension": arUnary,
}

// justAttributes are just's attributes, src/attribute.rs, with the
// arguments each takes.
var justAttributes = map[string]jArity{
	"confirm": {0, 1}, "doc": {0, 1}, "default": {0, 0}, "exit-message": {0, 0}, "linux": {0, 0}, "macos": {0, 0},
	"no-cd": {0, 0}, "no-exit-message": {0, 0}, "no-quiet": {0, 0}, "openbsd": {0, 0}, "parallel": {0, 0},
	"positional-arguments": {0, 0}, "private": {0, 0}, "unix": {0, 0}, "windows": {0, 0},
	"extension": {1, 1}, "group": {1, 1}, "working-directory": {1, 1}, "metadata": {1, 1 << 30}, "script": {0, 1 << 30},
}

// justSettings are the names set takes, src/keyword.rs, by the kind of
// value each takes in src/parser.rs's parse_set.
var (
	justBoolSettings = []string{
		"allow-duplicate-recipes", "allow-duplicate-variables", "dotenv-load", "dotenv-override", "dotenv-required",
		"export", "fallback", "ignore-comments", "no-exit-message", "positional-arguments", "quiet", "unstable",
		"windows-powershell",
	}
	justStringSettings      = []string{"dotenv-filename", "dotenv-path", "tempdir", "working-directory"}
	justInterpreterSettings = []string{"script-interpreter", "shell", "windows-shell"}
	justSettings            = slices.Concat(justBoolSettings, justStringSettings, justInterpreterSettings)
)

// jExprKind is the form of an expression, Expression's variants.
type jExprKind int

const (
	jeString jExprKind = iota
	jeBacktick
	jeVar
	jeCall
	jeGroup
	jeOther // a concatenation, a join, a conditional, an assert, && or ||
)

// jExpr is an expression: its form, the string a plain string literal
// cooks to, the variables it names, and the text the file wrote for it.
type jExpr struct {
	kind   jExprKind
	plain  bool   // a string in ' or ", indented or not, and not x
	cooked string // the string's value, when kind is jeString
	vars   []jToken
	start  int
	end    int
}

// jStringLit is a string literal outside an expression, as a setting, an
// import or an attribute takes one.
type jStringLit struct {
	plain  bool
	cooked string
	tok    jToken
	start  int // the offset of its x, or of its token
}

// jParam is a recipe's parameter.
type jParam struct {
	name     jToken
	def      *jExpr
	variadic byte // '+', '*' or 0
}

// jDep is a dependency: the recipe and its arguments.
type jDep struct {
	name jToken
	args []*jExpr
}

// jLine is a line of a recipe's body: its text fragments and the
// expressions of its interpolations.
type jLine struct {
	texts   []jToken
	interps []*jExpr
	first   *jToken // the first fragment, when it is text
	last    *jToken // the last fragment, when it is text
	empty   bool
}

// jRecipe is a recipe as the parser reads it.
type jRecipe struct {
	name   jToken
	params []jParam
	deps   []jDep
	body   []jLine
	attrs  map[string][]jStringLit
	file   string
	depth  int
	order  int
}

// jAssignment is a variable's definition.
type jAssignment struct {
	name   jToken
	value  *jExpr
	export bool
	file   string
	depth  int
	order  int
}

// jSet is a set statement: its name and its values, one for a bool or a
// string, one for each word of an interpreter.
type jSet struct {
	name   jToken
	values []jStringLit
	file   string
}

// jImport is an import statement.
type jImport struct {
	path     jStringLit
	optional bool
}

// jAST is what the parser reads in one file.
type jAST struct {
	assignments []*jAssignment
	recipes     []*jRecipe
	sets        []*jSet
	imports     []jImport
	aliases     [][2]jToken
	unexports   []jToken
	unstable    []jToken // a use of a feature just holds behind set unstable
}

// jParser is just's Parser over one file's tokens.
type jParser struct {
	file   string
	src    string
	tokens []jToken
	next   int
	depth  int
	end    int // where the last token of the expression being read ends
	ast    *jAST
}

// fail is an error at tok.
func (p *jParser) fail(tok jToken, format string, args ...any) error {
	return justError{p.file, lineAt([]byte(p.src), tok.off), fmt.Sprintf(format, args...)}
}

// peekAt is the n-th significant token from the next one on, Whitespace
// skipped as Parser::rest skips it.
func (p *jParser) peekAt(n int) jToken {
	for i := p.next; i < len(p.tokens); i++ {
		if p.tokens[i].kind == jWhitespace {
			continue
		}
		if n == 0 {
			return p.tokens[i]
		}
		n--
	}
	return jToken{kind: jEOF, off: len(p.src)}
}

func (p *jParser) peek() jToken { return p.peekAt(0) }

// nextAre is Parser::next_are.
func (p *jParser) nextAre(kinds ...jKind) bool {
	for i, k := range kinds {
		if p.peekAt(i).kind != k {
			return false
		}
	}
	return true
}

// advance consumes the next significant token.
func (p *jParser) advance() jToken {
	for p.next < len(p.tokens) && p.tokens[p.next].kind == jWhitespace {
		p.next++
	}
	t := p.peek()
	if p.next < len(p.tokens) {
		p.next++
	}
	return t
}

func (p *jParser) accept(k jKind) (jToken, bool) {
	if p.peek().kind == k {
		return p.advance(), true
	}
	return jToken{}, false
}

func (p *jParser) expect(k jKind) (jToken, error) {
	if t, ok := p.accept(k); ok {
		return t, nil
	}
	return jToken{}, p.unexpected()
}

func (p *jParser) unexpected() error {
	t := p.peek()
	return p.fail(t, "unexpected token %q", t.text)
}

// keyword reports whether the next token is the identifier word.
func (p *jParser) keyword(word string) bool {
	t := p.peek()
	return t.kind == jIdentifier && t.text == word
}

// expectEol is Parser::expect_eol: a comment, then a line end or the end.
func (p *jParser) expectEol() error {
	p.accept(jComment)
	if p.peek().kind == jEOF {
		return nil
	}
	_, err := p.expect(jEol)
	return err
}

// parseJust is Parser::parse_ast over one file.
func parseJust(file, src string, depth int, order *int) (*jAST, error) {
	tokens, err := lexJust(file, src)
	if err != nil {
		return nil, err
	}
	p := &jParser{file: file, src: src, tokens: tokens, ast: &jAST{}}
	for {
		attrs, err := p.parseAttributes()
		if err != nil {
			return nil, err
		}
		*order++
		// Attributes before the end of the file are dropped, as parse_ast
		// breaks out of its loop at the end before it checks for them.
		done, used, err := p.parseItem(attrs, depth, *order)
		if err != nil || done {
			return p.ast, err
		}
		if attrs != nil && !used {
			return nil, p.fail(p.peek(), "extraneous attributes")
		}
	}
}

// parseItem reads one item: whether the file ended, whether the item took
// the attributes before it, and why just refuses it.
func (p *jParser) parseItem(attrs map[string][]jStringLit, depth, order int) (bool, bool, error) {
	if _, ok := p.accept(jComment); ok {
		return false, false, p.expectEol()
	}
	switch p.peek().kind {
	case jEol:
		p.advance()
		return false, false, nil
	case jEOF:
		return true, false, nil
	case jAt:
		p.advance()
		return false, true, p.parseRecipe(attrs, depth, order)
	case jIdentifier:
		return false, true, p.parseNamed(attrs, depth, order)
	default:
		return false, false, p.unexpected()
	}
}

// jKeywordForms are the tokens, the keyword's first, that parse_ast takes
// for each keyword's item; a keyword that other tokens follow is a name.
var jKeywordForms = map[string][][]jKind{
	"alias":    {{jIdentifier, jIdentifier, jColonEquals}},
	"export":   {{jIdentifier, jIdentifier, jColonEquals}},
	"unexport": {{jIdentifier, jIdentifier, jEOF}, {jIdentifier, jIdentifier, jEol}},
	"import":   {{jIdentifier, jString}, {jIdentifier, jIdentifier, jString}, {jIdentifier, jQuestion}},
	"mod": {{jIdentifier, jIdentifier, jComment}, {jIdentifier, jIdentifier, jEOF}, {jIdentifier, jIdentifier, jEol},
		{jIdentifier, jIdentifier, jIdentifier, jString}, {jIdentifier, jIdentifier, jString}, {jIdentifier, jQuestion}},
	"set": {{jIdentifier, jIdentifier, jColonEquals}, {jIdentifier, jIdentifier, jComment}, {jIdentifier, jIdentifier, jEOF},
		{jIdentifier, jIdentifier, jEol}},
}

// jKeywordItems read each keyword's item.
var jKeywordItems = map[string]func(p *jParser, attrs map[string][]jStringLit, depth, order int) error{
	"alias":    (*jParser).parseAliasItem,
	"export":   (*jParser).parseExport,
	"unexport": (*jParser).parseUnexport,
	"import":   (*jParser).parseImport,
	"mod":      (*jParser).parseMod,
	"set":      (*jParser).parseSetItem,
}

// parseNamed reads an item that starts with a name: a keyword's item when
// the tokens after it fit that item, as parse_ast tests them, else an
// assignment or a recipe.
func (p *jParser) parseNamed(attrs map[string][]jStringLit, depth, order int) error {
	word := p.peek().text
	if p.fits(word) {
		return jKeywordItems[word](p, attrs, depth, order)
	}
	if p.nextAre(jIdentifier, jColonEquals) {
		return p.parseAssignment(false, attrs, depth, order)
	}
	return p.parseRecipe(attrs, depth, order)
}

// fits reports whether the tokens ahead are one of word's forms.
func (p *jParser) fits(word string) bool {
	for _, form := range jKeywordForms[word] {
		if p.nextAre(form...) {
			return true
		}
	}
	return false
}

func (p *jParser) parseAliasItem(attrs map[string][]jStringLit, _, _ int) error {
	return p.parseAlias(attrs)
}

func (p *jParser) parseExport(attrs map[string][]jStringLit, depth, order int) error {
	p.advance()
	return p.parseAssignment(true, attrs, depth, order)
}

func (p *jParser) parseUnexport(attrs map[string][]jStringLit, _, _ int) error {
	p.advance()
	p.ast.unexports = append(p.ast.unexports, p.advance())
	return p.expectNoAttrs(attrs, p.expectEol())
}

func (p *jParser) parseImport(attrs map[string][]jStringLit, _, _ int) error {
	p.advance()
	_, optional := p.accept(jQuestion)
	lit, err := p.parseStringLiteral()
	p.ast.imports = append(p.ast.imports, jImport{path: lit, optional: optional})
	return p.expectNoAttrs(attrs, err)
}

func (p *jParser) parseMod(map[string][]jStringLit, int, int) error {
	return p.fail(p.peek(), "a module, which the kind does not read: its recipes and variables are the module's own, and the file it loads depends on which of its names exists")
}

func (p *jParser) parseSetItem(attrs map[string][]jStringLit, _, _ int) error {
	return p.expectNoAttrs(attrs, p.parseSet())
}

// expectNoAttrs refuses attributes on an item that takes none, after err.
func (p *jParser) expectNoAttrs(attrs map[string][]jStringLit, err error) error {
	if err == nil && attrs != nil {
		return p.fail(p.peek(), "extraneous attributes")
	}
	return err
}

// onlyAttrs refuses an attribute an item does not take,
// ensure_valid_attributes.
func (p *jParser) onlyAttrs(attrs map[string][]jStringLit, at jToken, allowed ...string) error {
	for name := range attrs {
		if !slices.Contains(allowed, name) {
			return p.fail(at, "the attribute %s is not valid here", name)
		}
	}
	return nil
}

// parseAlias is Parser::parse_alias.
func (p *jParser) parseAlias(attrs map[string][]jStringLit) error {
	p.advance()
	name := p.advance()
	p.advance()
	target, err := p.expect(jIdentifier)
	if err != nil {
		return err
	}
	if p.peek().kind == jColonColon {
		return p.fail(target, "an alias of a module's recipe, which the kind does not read")
	}
	if err := p.expectEol(); err != nil {
		return err
	}
	p.ast.aliases = append(p.ast.aliases, [2]jToken{name, target})
	return p.onlyAttrs(attrs, name, "private")
}

// parseAssignment is Parser::parse_assignment.
func (p *jParser) parseAssignment(export bool, attrs map[string][]jStringLit, depth, order int) error {
	name := p.advance()
	p.advance()
	value, err := p.parseExpression()
	if err != nil {
		return err
	}
	if err := p.expectEol(); err != nil {
		return err
	}
	p.ast.assignments = append(p.ast.assignments, &jAssignment{name: name, value: value, export: export, file: p.file, depth: depth, order: order})
	return p.onlyAttrs(attrs, name, "private")
}

// parseSet is Parser::parse_set.
func (p *jParser) parseSet() error {
	p.advance()
	name := p.advance()
	set := &jSet{name: name, file: p.file}
	var err error
	switch {
	case slices.Contains(justBoolSettings, name.text):
		err = p.parseSetBool(set)
	case slices.Contains(justStringSettings, name.text):
		if _, err = p.expect(jColonEquals); err == nil {
			var lit jStringLit
			lit, err = p.parseStringLiteral()
			set.values = []jStringLit{lit}
		}
	case slices.Contains(justInterpreterSettings, name.text):
		if _, err = p.expect(jColonEquals); err == nil {
			set.values, err = p.parseInterpreter()
		}
	default:
		return p.fail(name, "unknown setting %s", name.text)
	}
	if err != nil {
		return err
	}
	p.ast.sets = append(p.ast.sets, set)
	return p.expectEol()
}

// parseSetBool is Parser::parse_set_bool: nothing, which is true, or
// := true or := false.
func (p *jParser) parseSetBool(set *jSet) error {
	if _, ok := p.accept(jColonEquals); !ok {
		set.values = []jStringLit{{plain: true, cooked: "true", tok: set.name, start: set.name.off}}
		return nil
	}
	v, err := p.expect(jIdentifier)
	if err != nil {
		return err
	}
	if v.text != "true" && v.text != "false" {
		return p.fail(v, "expected true or false")
	}
	set.values = []jStringLit{{plain: true, cooked: v.text, tok: v, start: v.off}}
	return nil
}

// parseInterpreter is Parser::parse_interpreter: a command and its
// arguments between brackets.
func (p *jParser) parseInterpreter() ([]jStringLit, error) {
	if _, err := p.expect(jBracketL); err != nil {
		return nil, err
	}
	command, err := p.parseStringLiteral()
	if err != nil {
		return nil, err
	}
	out := []jStringLit{command}
	if _, ok := p.accept(jComma); ok {
		for p.peek().kind != jBracketR {
			arg, err := p.parseStringLiteral()
			if err != nil {
				return nil, err
			}
			out = append(out, arg)
			if _, ok := p.accept(jComma); !ok {
				break
			}
		}
	}
	_, err = p.expect(jBracketR)
	return out, err
}

// parseAttributes is Parser::parse_attributes: the attribute lines before
// an item, or nil.
func (p *jParser) parseAttributes() (map[string][]jStringLit, error) {
	var attrs map[string][]jStringLit
	for {
		if _, ok := p.accept(jBracketL); !ok {
			return attrs, nil
		}
		if attrs == nil {
			attrs = map[string][]jStringLit{}
		}
		if err := p.parseAttributeLine(attrs); err != nil {
			return nil, err
		}
	}
}

// parseAttributeLine reads the attributes of one line after its [, to
// its ] and its line end.
func (p *jParser) parseAttributeLine(attrs map[string][]jStringLit) error {
	for {
		name, err := p.expect(jIdentifier)
		if err != nil {
			return err
		}
		args, err := p.attributeArgs()
		if err != nil {
			return err
		}
		if err := p.addAttribute(attrs, name, args); err != nil {
			return err
		}
		if _, ok := p.accept(jComma); !ok {
			break
		}
	}
	if _, err := p.expect(jBracketR); err != nil {
		return err
	}
	return p.expectEol()
}

// attributeArgs reads an attribute's arguments: one after a colon, or a
// list between parentheses.
func (p *jParser) attributeArgs() ([]jStringLit, error) {
	if _, ok := p.accept(jColon); ok {
		lit, err := p.parseStringLiteral()
		return []jStringLit{lit}, err
	}
	if _, ok := p.accept(jParenL); !ok {
		return nil, nil
	}
	var args []jStringLit
	for {
		lit, err := p.parseStringLiteral()
		if err != nil {
			return nil, err
		}
		args = append(args, lit)
		if _, ok := p.accept(jComma); !ok {
			break
		}
	}
	_, err := p.expect(jParenR)
	return args, err
}

// addAttribute is Attribute::new and the duplicate check of
// parse_attributes: a known name, its count of arguments, and no second
// one but of group and metadata.
func (p *jParser) addAttribute(attrs map[string][]jStringLit, name jToken, args []jStringLit) error {
	arity, ok := justAttributes[name.text]
	if !ok {
		return p.fail(name, "unknown attribute %s", name.text)
	}
	if len(args) < arity[0] || len(args) > arity[1] {
		return p.fail(name, "the attribute %s takes %d to %d arguments", name.text, arity[0], arity[1])
	}
	if _, dup := attrs[name.text]; dup && name.text != "group" && name.text != "metadata" {
		return p.fail(name, "the attribute %s is given twice", name.text)
	}
	attrs[name.text] = append(attrs[name.text], args...)
	return nil
}

// parseStringLiteral is Parser::parse_string_literal: a string, x before it
// to have the shell's expansion, which makes its value no literal one.
func (p *jParser) parseStringLiteral() (jStringLit, error) {
	expand, start := false, p.peek().off
	if p.peek().kind == jIdentifier {
		if !p.keyword("x") {
			return jStringLit{}, p.unexpected()
		}
		p.advance()
		expand = true
	}
	tok, err := p.expect(jString)
	if err != nil {
		return jStringLit{}, err
	}
	cooked, err := p.cook(tok)
	return jStringLit{plain: !expand, cooked: cooked, tok: tok, start: start}, err
}

// indented reports whether a string token is an indented string.
func indented(text string) bool {
	return strings.HasPrefix(text, "'''") || strings.HasPrefix(text, `"""`) || strings.HasPrefix(text, "```")
}

// cook is the value of a string token: unindented when it is indented,
// its escapes read when it is in double quotes, as parse_string_literal
// and cook_string make it.
func (p *jParser) cook(tok jToken) (string, error) {
	n := 1
	if indented(tok.text) {
		n = 3
	}
	raw := tok.text[n : len(tok.text)-n]
	if n == 3 {
		raw = unindent(raw)
	}
	if tok.text[0] != '"' {
		return raw, nil
	}
	cooked, bad := cookEscapes(raw)
	if bad != "" {
		return "", p.fail(tok, "%s", bad)
	}
	return cooked, nil
}
