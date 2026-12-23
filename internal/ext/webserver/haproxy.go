package webserver

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// haSections are the keywords that start a section of an HAProxy
// configuration: those HAProxy 3.3.20 registers with
// REGISTER_CONFIG_SECTION (cfgparse.c:4972 to 4981, acme.c:868,
// cache.c:3348, fcgi-app.c:1111, http_htx.c:2544, log.c:7060 and 7061,
// resolvers.c:4144, sink.c:1503, ssl_ckch.c:5546).
var haSections = map[string]bool{
	"global": true, "defaults": true, "frontend": true, "backend": true, "listen": true,
	"userlist": true, "peers": true, "resolvers": true, "mailers": true, "http-errors": true,
	"ring": true, "log-forward": true, "log-profile": true, "crt-store": true, "acme": true,
	"cache": true, "fcgi-app": true, "traces": true, "namespace_list": true,
}

// haNegatable are the keywords HAProxy takes after no or default; before
// any other it refuses the line (cfgparse.c:2655 of 3.3.20).
var haNegatable = map[string]bool{
	"option": true, "log": true, "busy-polling": true, "set-dumpable": true,
	"strict-limits": true, "insecure-fork-wanted": true, "numa-cpu-mapping": true,
}

// haProxies are the sections that take their settings from a defaults
// section.
var haProxies = map[string]bool{"frontend": true, "backend": true, "listen": true, "defaults": true}

// maxConds is the deepest .if blocks may nest (MAXNESTEDCONDS).
const maxConds = 128

// haWords reads line, the text of line number n of file, as parse_line
// does with cfgparse's options: quotes, backslash escapes, # comments and
// environment variables inside double quotes. A word with a variable is
// not literal; one with ${NAME[*]} may stand for several.
func haWords(file string, n int, line []byte) ([]token, error) {
	l := &haLexer{file: file, n: n, line: line}
	for l.i < len(line) {
		if err := l.step(); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, n, err)
		}
	}
	if l.squote || l.dquote {
		return nil, fmt.Errorf("%s:%d: unmatched quote", file, n)
	}
	if l.inArg {
		l.flush()
	}
	if err := haCheckWords(file, n, l.out); err != nil {
		return nil, err
	}
	return l.out, nil
}

// haCheckWords refuses the words HAProxy refuses: an empty one, which ends
// the argument list, and one holding \x00.
func haCheckWords(file string, n int, words []token) error {
	for _, w := range words {
		if w.literal && w.text == "" {
			return fmt.Errorf("%s:%d: an argument is empty, which marks the end of the argument list, and HAProxy refuses the line", file, n)
		}
		if strings.IndexByte(w.text, 0) >= 0 {
			return fmt.Errorf("%s:%d: an argument holds \\x00, which ends it in HAProxy", file, n)
		}
	}
	return nil
}

// haLexer is parse_line's state over one line: the words so far, the
// word being read and the raw text it starts at, the quotes open, and i,
// the next byte, and last, the end of the word's raw text so far.
type haLexer struct {
	file                  string
	n                     int
	line                  []byte
	out                   []token
	b                     strings.Builder
	cur                   token
	inArg, squote, dquote bool
	i, start, last        int
}

// step reads the next byte or escape or variable, as the quote it stands
// in reads it.
func (l *haLexer) step() error {
	c := l.line[l.i]
	if l.squote {
		l.inSingle(c)
		return nil
	}
	if l.dquote {
		return l.inDouble(c)
	}
	return l.bare(c)
}

// inSingle reads a byte inside single quotes, where only the closing
// quote and a line end are not text.
func (l *haLexer) inSingle(c byte) {
	switch c {
	case '\r', '\n':
		l.i = len(l.line)
	case '\'':
		l.quote(&l.squote)
	default:
		l.char(c)
	}
}

// inDouble reads a byte inside double quotes, where escapes and
// variables are read.
func (l *haLexer) inDouble(c byte) error {
	switch c {
	case '\r', '\n':
		l.i = len(l.line)
	case '"':
		l.quote(&l.dquote)
	case '\\':
		return l.escape()
	case '$':
		return l.variable()
	default:
		l.char(c)
	}
	return nil
}

// bare reads a byte outside quotes, where a blank ends a word and # a
// line.
func (l *haLexer) bare(c byte) error {
	switch c {
	case '\r', '\n', '#':
		l.i = len(l.line)
	case '"':
		l.quote(&l.dquote)
	case '\'':
		l.quote(&l.squote)
	case '\\':
		return l.escape()
	case ' ', '\t', '\v', '\f':
		if l.inArg {
			l.flush()
		}
		l.i++
	default:
		l.char(c)
	}
	return nil
}

// begin starts a word at i unless one is open.
func (l *haLexer) begin() {
	if !l.inArg {
		l.inArg, l.start = true, l.i
		l.cur = token{file: l.file, line: l.n, literal: true}
	}
}

// flush ends the open word.
func (l *haLexer) flush() {
	l.cur.text, l.cur.raw = l.b.String(), string(l.line[l.start:l.last])
	l.out = append(l.out, l.cur)
	l.b.Reset()
	l.inArg = false
}

// char adds c to the word.
func (l *haLexer) char(c byte) {
	l.begin()
	l.b.WriteByte(c)
	l.i++
	l.last = l.i
}

// quote opens or closes the quote of open, which is part of the word.
func (l *haLexer) quote(open *bool) {
	l.begin()
	*open = !*open
	l.i++
	l.last = l.i
}

// escape adds the byte of the backslash sequence at i.
func (l *haLexer) escape() error {
	l.begin()
	k, adv, err := haEscape(l.line[l.i:], l.dquote)
	if err != nil {
		return err
	}
	l.b.WriteByte(k)
	l.i += adv
	l.last = l.i
	return nil
}

// variable adds the environment variable at i as written, which makes
// the word not literal.
func (l *haLexer) variable() error {
	l.begin()
	adv, spread, err := haVariable(l.line[l.i:])
	if err != nil {
		return err
	}
	l.b.Write(l.line[l.i : l.i+adv])
	l.cur.literal = false
	l.cur.spread = l.cur.spread || spread
	l.i += adv
	l.last = l.i
	return nil
}

// haEscapes are the bytes a backslash before them stands for anywhere
// outside single quotes.
var haEscapes = map[byte]byte{' ': ' ', '\\': '\\', '#': '#', '\'': '\'', '"': '"', 't': '\t', 'n': '\n', 'r': '\r'}

// haEscape is the byte a backslash sequence at the start of s stands for
// and how many bytes it takes, as parse_line reads it outside single
// quotes: \<space>, \\, \t, \n, \r, \#, \', \" and \xHH; \$ inside double
// quotes; any other \ stands for itself.
func haEscape(s []byte, dquote bool) (byte, int, error) {
	if len(s) < 2 {
		return '\\', 1, nil
	}
	if k, ok := haEscapes[s[1]]; ok {
		return k, 2, nil
	}
	switch {
	case s[1] == '$' && dquote:
		return '$', 2, nil
	case s[1] == 'x':
		return haHex(s)
	}
	return '\\', 1, nil
}

// haHex is the byte of the sequence \xHH at the start of s.
func haHex(s []byte) (byte, int, error) {
	if len(s) < 4 || !isHex(s[2]) || !isHex(s[3]) {
		return 0, 0, fmt.Errorf("invalid or incomplete hex sequence %s", strconv.Quote(string(s[:min(len(s), 4)])))
	}
	v, _ := strconv.ParseUint(string(s[2:4]), 16, 8)
	return byte(v), 4, nil
}

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// haVariable is how many bytes the environment variable at the start of s
// takes, and whether it may expand to several words: $NAME, ${NAME},
// ${NAME-default} and ${NAME[*]}, a name being a letter, _ or ., then
// letters, digits and _.
func haVariable(s []byte) (int, bool, error) {
	brace := len(s) > 1 && s[1] == '{'
	i := 1
	if brace {
		i = 2
	}
	i, err := haVarName(s, i)
	if err != nil {
		return 0, false, err
	}
	if !brace {
		return i, false, nil
	}
	return haVarBraced(s, i)
}

// haVarName is the end of the variable's name that starts at i. A name
// that starts with a dot is one of HAProxy's own, which it refuses
// unless it is .LINE, .FILE or .SECTION (parse_line in tools.c of
// 3.3.20).
func haVarName(s []byte, i int) (int, error) {
	if i == len(s) || !haVarStart(s[i]) {
		return 0, fmt.Errorf("forbidden first char in environment variable name at %s", strconv.Quote(string(s)))
	}
	start := i
	if s[i] == '.' {
		i++
	}
	for i < len(s) && haVarChar(s[i]) {
		i++
	}
	if s[start] == '.' && !haDotVars[string(s[start:i])] {
		return 0, fmt.Errorf("HAProxy knows no variable %s of its own, only .LINE, .FILE and .SECTION, in %s", s[start:i], strconv.Quote(string(s)))
	}
	return i, nil
}

// haDotVars are the variables HAProxy sets itself.
var haDotVars = map[string]bool{".LINE": true, ".FILE": true, ".SECTION": true}

// haVarStart reports whether c may start a variable's name.
func haVarStart(c byte) bool { return isLetter(c) || c == '_' || c == '.' }

// haVarChar reports whether c may go on a variable's name.
func haVarChar(c byte) bool { return isLetter(c) || c >= '0' && c <= '9' || c == '_' }

// haVarBraced is the end of a braced variable whose name ends at i: an
// optional [*], which spreads it, an optional -default, and its }.
func haVarBraced(s []byte, i int) (int, bool, error) {
	spread := false
	if i < len(s) && s[i] == '[' {
		if !bytes.HasPrefix(s[i:], []byte("[*]")) {
			return 0, false, fmt.Errorf("an environment variable's [ must be [*] in %s", strconv.Quote(string(s)))
		}
		spread, i = true, i+3
	}
	i = haVarDefault(s, i)
	if i == len(s) || s[i] != '}' {
		return 0, false, fmt.Errorf("unmatched brace in environment variable name in %s", strconv.Quote(string(s)))
	}
	return i + 1, spread, nil
}

// haVarDefault is the end of the -default at i, up to its }, or i when
// none stands there.
func haVarDefault(s []byte, i int) int {
	if i < len(s) && s[i] == '-' {
		for i < len(s) && s[i] != '}' {
			i++
		}
	}
	return i
}

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// haCond is one open .if block: the branches seen so far, as written.
type haCond struct {
	branches []string
	line     int
}

// text is the condition the block's current branch holds under.
func (c haCond) text() string { return strings.Join(c.branches, " ") }

// haproxy reads the entry's file into sections, each a node whose block
// holds its lines, and links each proxy to the defaults it inherits from.
func (r *reader) haproxy() (*tree, error) {
	f := r.root
	if err := checkBytes(f, false); err != nil {
		return nil, err
	}
	h := &haReader{r: r, file: f.Path, top: &node{hasBlock: true}}
	for n, off := 1, 0; off < len(f.Data); n++ {
		line, _, _ := bytes.Cut(f.Data[off:], []byte("\n"))
		off += len(line) + 1
		if err := h.readLine(n, line); err != nil {
			return nil, err
		}
	}
	if len(h.conds) > 0 {
		return nil, fmt.Errorf("%s:%d: the .if opened here has no .endif", f.Path, h.conds[len(h.conds)-1].line)
	}
	if err := linkDefaults(h.top); err != nil {
		return nil, err
	}
	return &tree{top: h.top, kids: haChildren, vet: haOverlap}, nil
}

// haReader reads an HAProxy file line by line: the sections so far, the
// one open, and the .if blocks open.
type haReader struct {
	r       *reader
	file    string
	top     *node
	section *node
	conds   []haCond
}

// readLine reads line n: a conditional directive, a section's start, or a
// line of the section open.
func (h *haReader) readLine(n int, line []byte) error {
	trimmed := bytes.TrimLeft(line, " \t\v\f")
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return fmt.Errorf("%s:%d: a line starting with [ opens a scope, which errata does not read", h.file, n)
	}
	words, err := haWords(h.file, n, line)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return nil
	}
	if strings.HasPrefix(words[0].text, ".") {
		h.conds, err = haDirective(h.file, n, words, trimmed, h.conds)
		return err
	}
	return h.keyword(words)
}

// keyword adds a line of words: a section's start, or a line of the
// section open.
func (h *haReader) keyword(words []token) error {
	if err := h.r.count.add(); err != nil {
		return err
	}
	nd := &node{name: words[0], args: words[1:], conds: condTexts(h.conds)}
	if !words[0].literal {
		return fmt.Errorf("%s: the keyword %s is not literal, so errata cannot tell which section it starts or belongs to", words[0].at(), words[0].raw)
	}
	if err := haModifier(words); err != nil {
		return err
	}
	if haSections[words[0].text] {
		nd.hasBlock = true
		h.top.block = append(h.top.block, nd)
		h.section = nd
		return nil
	}
	if h.section == nil {
		return fmt.Errorf("%s: unknown keyword %s out of section", words[0].at(), strconv.Quote(words[0].text))
	}
	h.section.block = append(h.section.block, nd)
	return nil
}

// haModifier refuses a line HAProxy refuses for its no or default: one
// whose keyword after it is not in haNegatable, or whose option is not
// one HAProxy takes the modifier for.
func haModifier(words []token) error {
	m := words[0]
	if m.text != "no" && m.text != "default" {
		return nil
	}
	if len(words) > 1 && !words[1].literal {
		return fmt.Errorf("%s: the keyword %s after %s is not literal, so errata cannot tell whether HAProxy takes the line", words[1].at(), words[1].raw, m.text)
	}
	if len(words) == 1 || !haNegatable[words[1].text] {
		return fmt.Errorf("%s: HAProxy takes %s only before option, log, busy-polling, set-dumpable, strict-limits, insecure-fork-wanted and numa-cpu-mapping, and refuses the line", m.at(), m.text)
	}
	if words[1].text == "option" {
		return haOptionModifier(m, words[2:])
	}
	return nil
}

// haOptionModifier refuses a no or default m before an option HAProxy does
// not take it for, args being the words after option: HAProxy reads the
// modifier for the options of haModified and refuses it on any other
// (cfgparse-listen.c:2251 to 2256 of 3.3.20).
func haOptionModifier(m token, args []token) error {
	if len(args) == 0 {
		return fmt.Errorf("%s: %s option names no option, and HAProxy refuses the line", m.at(), m.text)
	}
	if !args[0].literal {
		return fmt.Errorf("%s: the option %s after %s is not literal, so errata cannot tell whether HAProxy takes the line", args[0].at(), args[0].raw, m.text)
	}
	if def, ok := haModified[args[0].text]; ok && (m.text == "no" || def) {
		return nil
	}
	return fmt.Errorf("%s: HAProxy takes no and default only before the options of its option tables and redispatch, and no alone before httpclose, http-server-close, http-keep-alive and forwarded, so it refuses %s option %s", m.at(), m.text, args[0].text)
}

// haModified are the options HAProxy takes after no, each true when it
// takes default too: those of cfg_opts, cfg_opts2 and cfg_opts3
// (proxy.c:85, 113 and 144 of 3.3.20) and redispatch take no and default,
// the HTTP modes and forwarded take no alone (cfgparse-listen.c:2151 to
// 2242 of 3.3.20).
var haModified = map[string]bool{
	"abortonclose": true, "allbackups": true, "checkcache": true,
	"clitcpka": true, "contstats": true, "dontlognull": true,
	"http-buffer-request": true, "http-drop-request-trailers": true,
	"http-drop-response-trailers": true, "http-ignore-probes": true,
	"idle-close-on-response": true, "prefer-last-server": true,
	"logasap": true, "nolinger": true, "persist": true,
	"srvtcpka": true, "transparent": true,
	"splice-request": true, "splice-response": true, "splice-auto": true,
	"accept-unsafe-violations-in-http-request":  true,
	"accept-unsafe-violations-in-http-response": true,
	"dontlog-normal": true, "log-separate-errors": true,
	"log-health-checks": true, "socket-stats": true,
	"tcp-smart-accept": true, "tcp-smart-connect": true,
	"independent-streams": true, "http-use-proxy-header": true,
	"http-pretend-keepalive": true, "http-no-delay": true,
	"h1-case-adjust-bogus-client": true, "h1-case-adjust-bogus-server": true,
	"disable-h2-upgrade": true,
	"assume-rfc6587-ntf": true, "dont-parse-log": true,
	"redispatch": true,
	"httpclose":  false, "http-server-close": false, "http-keep-alive": false, "forwarded": false,
}

// condTexts is the conditions of the open .if blocks, outermost first.
func condTexts(conds []haCond) []string {
	out := make([]string, 0, len(conds))
	for _, c := range conds {
		out = append(out, c.text())
	}
	return out
}

// haDirective reads a line that starts with a dot: .if, .elif, .else and
// .endif open, turn and close a conditional block, written as the line
// writes it; .diag, .notice and .warning only print; .alert stops HAProxy
// outside a conditional, and any other is refused.
func haDirective(file string, n int, words []token, line []byte, conds []haCond) ([]haCond, error) {
	text := strings.TrimRight(string(bytes.SplitN(line, []byte("#"), 2)[0]), " \t\r")
	switch words[0].text {
	case ".if":
		return haOpen(file, n, text, conds)
	case ".elif", ".else":
		return haBranch(file, n, words[0].text, text, conds)
	case ".endif":
		if len(conds) == 0 {
			return nil, fmt.Errorf("%s:%d: .endif with no matching .if", file, n)
		}
		return conds[:len(conds)-1], nil
	case ".diag", ".notice", ".warning":
		return conds, nil
	case ".alert":
		if len(conds) == 0 {
			return nil, fmt.Errorf("%s:%d: .alert stops HAProxy", file, n)
		}
		return conds, nil
	}
	return nil, fmt.Errorf("%s:%d: unknown directive %s", file, n, strconv.Quote(words[0].text))
}

// haOpen opens a .if block whose first branch is text.
func haOpen(file string, n int, text string, conds []haCond) ([]haCond, error) {
	if len(conds) == maxConds {
		return nil, fmt.Errorf("%s:%d: too many nested .if blocks", file, n)
	}
	return append(conds, haCond{branches: []string{text}, line: n}), nil
}

// haBranch adds the branch text, a .elif or .else, to the innermost .if
// block, which takes none after its .else.
func haBranch(file string, n int, name, text string, conds []haCond) ([]haCond, error) {
	if len(conds) == 0 {
		return nil, fmt.Errorf("%s:%d: %s with no matching .if", file, n, name)
	}
	last := &conds[len(conds)-1]
	if strings.HasPrefix(last.branches[len(last.branches)-1], ".else") {
		return nil, fmt.Errorf("%s:%d: %s after .else", file, n, name)
	}
	last.branches = append(last.branches, text)
	return conds, nil
}

// proxyName is the name a proxy or defaults section gives and the
// defaults it names with from, each empty when it gives none, as
// cfg_parse_listen reads the section line (cfgparse-listen.c:349 to 390
// and 452 to 463 of 3.3.20).
func proxyName(sec *node) (string, string, error) {
	a := sec.args
	for _, w := range a {
		if !w.literal {
			return "", "", fmt.Errorf("%s: the section line %s %s holds %s, which is not literal, so errata cannot tell its name or its defaults", sec.name.at(), sec.name.text, w.raw, w.raw)
		}
	}
	if sec.name.text != "defaults" {
		return listenName(sec)
	}
	switch {
	case len(a) == 2 && a[0].text == "from":
		return "", a[1].text, nil
	case len(a) >= 3 && a[1].text == "from":
		return a[0].text, a[2].text, nil
	case len(a) >= 1:
		return a[0].text, "", nil
	}
	return "", "", nil
}

// listenName is the name and the from of a frontend, backend or listen
// line, which HAProxy takes only as a name, or a name, from and a
// defaults section's name.
func listenName(sec *node) (string, string, error) {
	a := sec.args
	switch {
	case len(a) == 1:
		return a[0].text, "", nil
	case len(a) == 3 && a[1].text == "from":
		return a[0].text, a[2].text, nil
	case len(a) == 0:
		return "", "", fmt.Errorf("%s: %s gives no name, and HAProxy refuses the line", sec.name.at(), sec.name.text)
	}
	return "", "", fmt.Errorf("%s: HAProxy takes a %s line as a name, then from and a defaults section's name, and refuses this one", sec.name.at(), sec.name.text)
}

// linkDefaults sets each proxy's defaults: the defaults section its from
// names, or else the last defaults section before it, which a defaults
// section takes only through from. A defaults section errata cannot place
// for certain, one under a .if, makes every later proxy's inheritance
// unknown. A from naming two defaults sections, a defaults section taking
// the name of one a from named, and two sections whose names HAProxy
// holds apart (haSharedName) are refused, as HAProxy does.
func linkDefaults(top *node) error {
	var seen []*node
	named := map[string]*node{}
	names := map[string]map[string]*node{"proxy": {}, "defaults": {}, "log-forward": {}}
	for _, sec := range top.block {
		if err := haSharedName(sec, names); err != nil {
			return err
		}
		if !haProxies[sec.name.text] {
			continue
		}
		if err := haRenamed(sec, named, seen); err != nil {
			return err
		}
		parent, from, err := haParent(sec, seen)
		if err != nil {
			return err
		}
		if from != "" {
			named[from] = sec
		}
		sec.unsure = haUnsure(sec, parent, from, seen)
		sec.defaults = parent
		if sec.name.text == "defaults" {
			seen = append(seen, sec)
		}
	}
	return nil
}

// haRenamed refuses a defaults section sec whose name a from before it
// named, among named, the sections whose from named each name, as
// HAProxy does (cfgparse-listen.c:407 to 423 of 3.3.20). HAProxy runs
// those checks on a defaults line's first word, so a defaults from NAME
// line acts on a defaults section named from: it is refused when a from
// named that section, and else drops it from the index, so a later from
// from finds none. errata refuses the line when any defaults section of
// seen is named from, which also leaves unknown a file HAProxy loads,
// one with a later proxy named from: it errs toward unknown.
func haRenamed(sec *node, named map[string]*node, seen []*node) error {
	if sec.name.text != "defaults" {
		return nil
	}
	name, from, err := proxyName(sec)
	if err != nil {
		return err
	}
	if by := named[name]; by != nil && name != "" {
		return fmt.Errorf("%s: a defaults section takes the name %s, which the %s at %s takes its defaults from, and HAProxy refuses it", sec.name.at(), strconv.Quote(name), by.name.text, by.name.at())
	}
	if name != "" || from == "" {
		return nil
	}
	for _, d := range seen {
		if own, _, _ := proxyName(d); own == "from" {
			return fmt.Errorf("%s: HAProxy reads defaults from %s as replacing the defaults section named \"from\" at %s, so errata cannot tell what it leaves", sec.name.at(), from, d.name.at())
		}
	}
	return nil
}

// haSharedName refuses a section whose name a section before it holds
// where HAProxy 3.3.20 refuses the pair, and adds sec to names, the first
// section of each kind (haNameKind) and name before it. HAProxy looks a
// proxy's name up among the proxies (proxy.c:1259, cap 0 matching any of
// them), the defaults sections and the log-forward sections; the first
// word of a defaults line among the proxies and the log-forward sections,
// even when it is the from of a defaults from NAME line, which names no
// section (cfgparse-listen.c:399 to 405 and 439 to 451, then 453 to 457);
// and a log-forward section's name among the proxies and the log-forward
// sections (log.c:6288 to 6305).
// A defaults section beside a log-forward section of its name only warns.
// Sections of other kinds are left alone.
func haSharedName(sec *node, names map[string]map[string]*node) error {
	kind, looked, own, err := haNameKind(sec)
	if err != nil || looked == "" {
		return err
	}
	for _, k := range haClashes[kind] {
		if other := names[k][looked]; other != nil {
			return fmt.Errorf("%s: %s %s has the name of the %s at %s, and HAProxy refuses it", sec.name.at(), sec.name.text, strconv.Quote(looked), other.name.text, other.name.at())
		}
	}
	if own != "" && names[kind][own] == nil {
		names[kind][own] = sec
	}
	return nil
}

// haClashes are, for each kind of section, the kinds whose names HAProxy
// looks its name up among.
var haClashes = map[string][]string{
	"proxy":       {"proxy", "defaults", "log-forward"},
	"defaults":    {"proxy", "log-forward"},
	"log-forward": {"proxy", "log-forward"},
}

// haNameKind is sec's kind (proxy, defaults or log-forward, else empty),
// the name HAProxy looks up for it and the name it gives itself.
func haNameKind(sec *node) (string, string, string, error) {
	switch sec.name.text {
	case "log-forward":
		name, err := logForwardName(sec)
		return "log-forward", name, name, err
	case "defaults":
		own, _, err := proxyName(sec)
		looked, _ := haFirstWord(sec)
		return "defaults", looked, own, err
	case "frontend", "backend", "listen":
		own, _, err := proxyName(sec)
		return "proxy", own, own, err
	}
	return "", "", "", nil
}

// logForwardName is the name a log-forward line gives, which HAProxy
// takes as one word and refuses with none or more (log.c:6271 to 6286 of
// 3.3.20).
func logForwardName(sec *node) (string, error) {
	switch len(sec.args) {
	case 0:
		return "", fmt.Errorf("%s: log-forward gives no name, and HAProxy refuses the line", sec.name.at())
	case 1:
		return haFirstWord(sec)
	}
	return "", fmt.Errorf("%s: HAProxy takes a log-forward line as one name, and refuses this one", sec.name.at())
}

// haFirstWord is the first word of sec's line, empty when there is none,
// refused when it is not literal.
func haFirstWord(sec *node) (string, error) {
	if len(sec.args) == 0 {
		return "", nil
	}
	if w := sec.args[0]; !w.literal {
		return "", fmt.Errorf("%s: the section line %s %s holds %s, which is not literal, so errata cannot tell its name", sec.name.at(), sec.name.text, w.raw, w.raw)
	}
	return sec.args[0].text, nil
}

// haParent is the defaults section sec inherits from, among seen, the
// defaults sections before it, and the name its from gives.
func haParent(sec *node, seen []*node) (*node, string, error) {
	_, from, err := proxyName(sec)
	if err != nil {
		return nil, "", err
	}
	if from != "" {
		parent, err := haNamed(sec, from, seen)
		return parent, from, err
	}
	if sec.name.text != "defaults" && len(seen) > 0 {
		return seen[len(seen)-1], "", nil
	}
	return nil, "", nil
}

// haNamed is the defaults section of seen named from, which sec takes its
// defaults from. HAProxy refuses a from that names two
// (cfgparse-listen.c:472 of 3.3.20).
func haNamed(sec *node, from string, seen []*node) (*node, error) {
	var found []*node
	for _, d := range seen {
		if name, _, _ := proxyName(d); name == from {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%s: %s %s takes its defaults from %s, which no defaults section before it names", sec.name.at(), sec.name.text, sec.args[0].text, strconv.Quote(from))
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("%s: %s takes its defaults from %s, which the defaults sections at %s and %s both name, and HAProxy refuses it", sec.name.at(), sec.name.text, strconv.Quote(from), found[0].name.at(), found[1].name.at())
}

// haUnsure says why errata cannot tell what sec inherits, when sec
// inherits and a defaults section of seen stands under a .if, or is empty.
func haUnsure(sec, parent *node, from string, seen []*node) string {
	inherits := parent != nil || from == "" && sec.name.text != "defaults"
	unsure := ""
	for _, d := range seen {
		if len(d.conds) > 0 && inherits {
			unsure = fmt.Sprintf("%s: the defaults section there stands under %s, so errata cannot tell what %s inherits", d.name.at(), d.conds[0], sec.where())
		}
	}
	return unsure
}

// haOverride are the keywords a proxy takes from its defaults unless it
// sets them itself, each with the number of arguments that, with it, name
// one setting: timeout connect and timeout client are two.
var haOverride = map[string]int{
	"mode": 0, "balance": 0, "maxconn": 0, "retries": 0, "backlog": 0, "fullconn": 0,
	"hash-type": 0, "default_backend": 0, "log-format": 0, "log-tag": 0, "unique-id-format": 0,
	"unique-id-header": 0, "http-reuse": 0, "monitor-uri": 0, "cookie": 0,
	"timeout": 1, "option": 1, "errorfile": 1, "errorloc": 1, "errorloc302": 1, "errorloc303": 1,
	"rate-limit": 1,
}

// The families of haFamilies: settings HAProxy keeps in one field.
const (
	haLogFormat = "the log format"
	haHTTPMode  = "the HTTP connection mode"
	haCheckType = "the health check type"
)

// haFamilies are the settings that share one field in HAProxy 3.3.20, so
// a line of any of them replaces what the others set, each mapped to its
// family. The log format: option httplog, tcplog and httpslog and
// log-format each replace curproxy->logformat (cfgparse-listen.c:2295,
// 2342, 2375 and 2893). The HTTP mode: httpclose, http-server-close and
// http-keep-alive each set the PR_O_HTTP_MODE bits (cfgparse-listen.c:2151
// to 2192). The check type: each check option clears PR_O2_CHK_ANY first
// (tcpcheck.c:4491, 4592, 4664, 4838, 5032, 5200, 5285, 5462 and 5516,
// extcheck.c:687). And two options of one bit each under two names
// (proxy.c:124 and 125, cfgparse-listen.c:2483).
var haFamilies = map[string]string{
	"option httplog": haLogFormat, "option tcplog": haLogFormat, "option httpslog": haLogFormat,
	"log-format":       haLogFormat,
	"option httpclose": haHTTPMode, "option http-server-close": haHTTPMode, "option http-keep-alive": haHTTPMode,
	"option httpchk": haCheckType, "option ssl-hello-chk": haCheckType, "option smtpchk": haCheckType,
	"option pgsql-check": haCheckType, "option redis-check": haCheckType, "option mysql-check": haCheckType,
	"option ldap-check": haCheckType, "option spop-check": haCheckType, "option tcp-check": haCheckType,
	"option external-check":               haCheckType,
	"option accept-invalid-http-request":  "option accept-unsafe-violations-in-http-request",
	"option accept-invalid-http-response": "option accept-unsafe-violations-in-http-response",
}

// haErrorReplies are the keywords that set the reply for a status code,
// one entry per code that the last line for it decides, after those of
// the defaults (http_htx.c:2015 to 2155 and 2379).
var haErrorReplies = map[string]bool{"errorfile": true, "errorloc": true, "errorloc302": true, "errorloc303": true}

// haErrorSets are the keywords that set the replies of status codes
// errata does not read off the line: errorfiles names an http-errors
// section, http-error a reply of its own (http_htx.c:2157 and 2220).
var haErrorSets = []string{"errorfiles", "http-error"}

// haOwn are the keywords a proxy never takes from its defaults: the lines
// that name a proxy's own servers, listeners, ACLs and routing.
var haOwn = map[string]bool{
	"server": true, "server-template": true, "bind": true, "use_backend": true,
	"use-server": true, "acl": true,
}

// haKey is the keyword a line sets and the arguments that name its
// setting, past a no or default modifier, which haModifier made sure
// stands before a keyword.
func haKey(n *node) (string, []token) {
	name, args := n.name.text, n.args
	if name == "no" || name == "default" {
		name, args = args[0].text, args[1:]
	}
	return name, args
}

// haChildren are the lines of n of the name, with what a proxy section
// inherits: for a keyword of haOverride, each setting its defaults chain
// sets last and n does not; for one of haOwn, n's alone; for any other,
// n's alone when no defaults section of the chain names it, else unknown.
func haChildren(n *node, name string, all bool) ([]*node, error) {
	own, err := plainChildren(n, name, all)
	switch {
	case err != nil:
		return nil, err
	case n.unsure != "" && !haOwn[name]:
		return nil, errors.New(n.unsure)
	case n.defaults == nil:
		return own, nil
	case all:
		return nil, fmt.Errorf("%s inherits from the defaults at %s, so * cannot list its lines; name the keyword", n.where(), n.defaults.name.at())
	case haOwn[name]:
		return own, nil
	}
	return haInherited(n, name, own)
}

// haInherited is own, n's lines of the name, with what n takes of the
// name from its defaults chain.
func haInherited(n *node, name string, own []*node) ([]*node, error) {
	if _, ok := haOverride[name]; !ok {
		if d := haNames(n.defaults, name); d != nil {
			return nil, fmt.Errorf("%s inherits from the defaults at %s, which sets %s at %s, and errata does not know how a proxy inherits %s", n.where(), n.defaults.name.at(), strconv.Quote(name), d.name.at(), strconv.Quote(name))
		}
		return own, nil
	}
	if err := haErrorSet(n, name); err != nil {
		return nil, err
	}
	inherited, err := haChildren(n.defaults, name, false)
	if err != nil {
		return nil, err
	}
	inherited = slices.DeleteFunc(inherited, func(l *node) bool { return !haCopies(n, l) })
	return append(haLast(n.defaults, inherited, n), own...), nil
}

// haCapOnly are the settings of haOverride that a proxy copies from its
// defaults only with one capability, each mapped to it: a frontend has
// the frontend's, a backend the backend's, and a listen or a defaults
// section both (proxy_defproxy_cpy, proxy.c:1848 to 1965 of 3.3.0). So a
// backend does not take the defaults' option httplog, nor a frontend its
// timeout server.
var haCapOnly = map[string]string{
	"maxconn": "frontend", "backlog": "frontend", "default_backend": "frontend", "monitor-uri": "frontend",
	"rate-limit sessions": "frontend", "log-format": "frontend", "option httplog": "frontend",
	"option tcplog": "frontend", "option httpslog": "frontend", "timeout client": "frontend",
	"timeout client-fin": "frontend", "timeout client-hs": "frontend",
	"balance": "backend", "hash-type": "backend", "fullconn": "backend", "retries": "backend",
	"cookie": "backend", "timeout connect": "backend", "timeout server": "backend",
	"timeout server-fin": "backend", "timeout check": "backend", "timeout queue": "backend",
	"timeout tunnel": "backend",
}

// haCopies reports whether the proxy n copies the defaults' line l, by
// the capability its setting needs (haCapOnly).
func haCopies(n, l *node) bool {
	only, ok := haCapOnly[haSettingOf(l)]
	return !ok || n.name.text == only || n.name.text == "listen" || n.name.text == "defaults"
}

// haErrorSet is the error of a keyword of haErrorReplies when n or its
// defaults chain sets replies through a keyword of haErrorSets, which may
// replace the reply a line of the name sets.
func haErrorSet(n *node, name string) error {
	if !haErrorReplies[name] {
		return nil
	}
	for _, k := range haErrorSets {
		if l := haNames(n, k); l != nil {
			return fmt.Errorf("%s sets replies with %s at %s, which errata does not read, so it cannot tell which %s %s inherits", n.where(), k, l.name.at(), strconv.Quote(name), n.where())
		}
	}
	return nil
}

// haNames is the first line of d or a defaults section it inherits from
// whose keyword is name, past a modifier, or nil.
func haNames(d *node, name string) *node {
	for ; d != nil; d = d.defaults {
		for _, l := range d.block {
			if k, _ := haKey(l); k == name {
				return l
			}
		}
	}
	return nil
}

// haLast is the lines of inherited, those of the defaults section d and
// its chain for a keyword, that a proxy p inherits. A line inherited holds
// unless a line after it in d's chain, or a line of p, replaces it
// (haReplaces): one under no .if drops it, and each under a .if makes it
// hold unless that .if holds.
func haLast(d *node, inherited []*node, p *node) []*node {
	var out []*node
	for _, l := range inherited {
		o := origin(l)
		after := haReplacers(chainAfter(d, o), o)
		own := haReplacers(p.block, o)
		if !allConditional(after) || !allConditional(own) {
			continue
		}
		out = append(out, unless(l, slices.Concat(after, own)))
	}
	return out
}

// chainAfter is the lines of d's chain after o, in the order HAProxy
// reads them: those after o in its section, then those of each section
// nearer d, down to d.
func chainAfter(d, o *node) []*node {
	var out []*node
	for ; d != nil; d = d.defaults {
		if at := slices.Index(d.block, o); at >= 0 {
			return append(slices.Clone(d.block[at+1:]), out...)
		}
		out = append(slices.Clone(d.block), out...)
	}
	return out
}

// haReplacers is the lines of ls that replace what o sets.
func haReplacers(ls []*node, o *node) []*node {
	var out []*node
	for _, x := range ls {
		if haReplaces(x, o) {
			out = append(out, x)
		}
	}
	return out
}

// haReplaces reports whether the line x, read after o, replaces what o
// sets: x sets o's setting or another of its family, or turns either off.
// A no of the HTTP mode family clears the mode only when it is the one
// the no names (cfgparse-listen.c:2160, 2174 and 2188 of 3.3.20).
func haReplaces(x, o *node) bool {
	sx, so := haSettingOf(x), haSettingOf(o)
	if haFamily(sx) != haFamily(so) {
		return false
	}
	if x.name.text == "no" && haFamily(sx) == haHTTPMode {
		return sx == so
	}
	return true
}

// haSettingOf is the setting l sets, with as many arguments as its
// keyword takes in haOverride.
func haSettingOf(l *node) string {
	name, _ := haKey(l)
	return haSetting(l, haOverride[name])
}

// haFamily is the family of a setting: its haFamilies entry, the status
// code's reply for an error reply, or else the setting alone.
func haFamily(setting string) string {
	if f, ok := haFamilies[setting]; ok {
		return f
	}
	if name, code, ok := strings.Cut(setting, " "); ok && haErrorReplies[name] {
		return "the reply for " + code
	}
	return setting
}

// haSetting is the setting l sets: its keyword past a modifier and the
// first arity arguments.
func haSetting(l *node, arity int) string {
	name, args := haKey(l)
	parts := []string{name}
	for i := 0; i < arity && i < len(args); i++ {
		parts = append(parts, args[i].text)
	}
	return strings.Join(parts, " ")
}

// allConditional reports whether every line of ls stands under a .if.
func allConditional(ls []*node) bool {
	for _, l := range ls {
		if len(l.conds) == 0 {
			return false
		}
	}
	return true
}

// unless is l, inherited, under the condition that none of the
// conditional lines own of the proxy sets the setting.
func unless(l *node, own []*node) *node {
	c := *l
	c.origin = origin(l)
	c.conds = append([]string(nil), l.conds...)
	for _, o := range own {
		if u := "unless " + strings.Join(o.conds, ", then ") + " (the line at " + o.name.at() + ")"; !containsString(c.conds, u) {
			c.conds = append(c.conds, u)
		}
	}
	return &c
}

// origin is the line of the file n is, or stands for when unless made it.
func origin(n *node) *node {
	if n.origin != nil {
		return n.origin
	}
	return n
}

// haOverlaps are the options whose names overlap in HAProxy 3.3.20, each
// mapped to its group: option tcpka sets the bits of clitcpka and srvtcpka
// (cfgparse-listen.c:2385 to 2397), and each accept-invalid option is an
// alias of an accept-unsafe-violations one (proxy.c:124 and 125,
// cfgparse-listen.c:2483).
var haOverlaps = map[string]string{
	"tcpka": "tcpka", "clitcpka": "tcpka", "srvtcpka": "tcpka",
	"accept-invalid-http-request":               "request",
	"accept-unsafe-violations-in-http-request":  "request",
	"accept-invalid-http-response":              "response",
	"accept-unsafe-violations-in-http-response": "response",
}

// haOverlap says why errata cannot tell what the step st selects in n:
// the step goes through an option of haOverlaps, by its argument or
// through a line of kids, and n or its defaults chain holds a line of
// another option of the same group, with or without a modifier. errata
// does not model the bits the names share.
func haOverlap(n *node, st step, kids []*node) error {
	for _, name := range haThrough(st, kids) {
		for d := n; d != nil; d = d.defaults {
			if l, other := haOtherName(d, name); l != nil {
				return fmt.Errorf("%s: %s sets option %s, which shares its setting with option %s in HAProxy, so errata cannot tell what %s gives for option %s", l.name.at(), d.where(), other, name, n.where(), name)
			}
		}
	}
	return nil
}

// haThrough are the options of haOverlaps the step st goes through: the
// one its first argument names, when the step is option or * (which keeps
// an option line by that argument), or else those of the option lines of
// kids.
func haThrough(st step, kids []*node) []string {
	if len(st.args) > 0 {
		if (st.name == "option" || st.all) && haOverlaps[st.args[0]] != "" {
			return st.args[:1]
		}
		return nil
	}
	var out []string
	for _, k := range kids {
		if name, ok := haOptionName(k); ok && haOverlaps[name] != "" {
			out = append(out, name)
		}
	}
	return out
}

// haOtherName is the first line of d that sets an option of name's group
// in haOverlaps other than name, past a modifier, and that option.
func haOtherName(d *node, name string) (*node, string) {
	for _, l := range d.block {
		if other, ok := haOptionName(l); ok && other != name && haOverlaps[other] == haOverlaps[name] {
			return l, other
		}
	}
	return nil, ""
}

// haOptionName is the option l sets, past a modifier, when l is an option
// line naming one.
func haOptionName(l *node) (string, bool) {
	k, args := haKey(l)
	if k != "option" || len(args) == 0 {
		return "", false
	}
	return args[0].text, true
}
