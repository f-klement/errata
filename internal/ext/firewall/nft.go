package firewall

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// An nftables config is read as nft -f reads it (nftables 1.1.3,
// src/parser_bison.y): commands, each ended by a line end or a ;, with
// include, define, redefine and undefine wherever a block takes them. errata
// reads the commands that build a filtering ruleset: table and chain
// blocks, add and insert rule, add chain, table and element, flush ruleset,
// table and chain, and delete table. Any other command or member, and
// any construct of those errata does not model, leaves the read not
// literal and is passed over (settle, recovering).

// maxIncludeDepth is how deep nft nests includes, the file nft -f names
// being the first (MAX_INCLUDE_DEPTH).
const maxIncludeDepth = 16

// nftFamilies are the families a table may name (nft(8), ADDRESS
// FAMILIES), as the baremetal plugin's nftables read lists them.
var nftFamilies = []string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}

// chainTypes and chainHooks are the words a base chain's type and hook
// take (chain_type_name_lookup and chain_hookname_lookup).
var (
	chainTypes = []string{"filter", "nat", "route"}
	chainHooks = []string{"prerouting", "input", "forward", "postrouting", "output", "ingress", "egress"}
)

// keywords are the words nft's scanner reads as keywords in its first
// state, outside any expression's: no table, chain or set takes one as its
// name, since the parser wants a plain word there.
var keywords = strings.Fields(`accept add ah all and arp auto-merge bridge cgroup chain comment comp
constant continue counter cpu create ct day dccp define delete describe destroy device devices
dnat drop dst dup dynamic ecn element elements eq esp ether exists expires export exthdr fib flags
flow flowtable flush frag fwd gc-interval ge geneve get goto gre gretap gt handle hbh hook hour
ibriport ibrname icmp icmpv6 igmp iif iifgroup iifname iiftype import include index inet insert
interval ip ip6 ipsec jhash jump le limit list log lshift lt map mark masquerade meta meter mh
missing monitor ne netdev nftrace not notrack numgen obriport obrname offload oif oifgroup oifname
oiftype or osf pkttype policy position priority queue quota random redefine redirect reject rename
replace reset return rshift rt rt0 rt2 rtclassid rule ruleset sctp secmark set size skgid skuid snat
socket srh symhash synproxy table tcp th time timeout tproxy type typeof udp udplite undefine update
vlan vmap vni vxlan xor xt`)

// nTable is a table a read builds: its chains and its named sets.
type nTable struct {
	family, name string
	declared     bool // a table command of the read made it, not only a rule naming it
	commented    bool // the block being read gave a comment
	chains       []*nChain
	sets         map[string]*nSet
	lost         string // the first construct errata does not model that touched the table, after which what it holds may differ from the read's
}

// nChain is a chain: where it was declared, its hook and policy when it
// is a base chain, and its rules. known is false for a chain a rule names
// that the read never declared, whose hook and policy the host holds.
type nChain struct {
	name        string
	file        string
	line        int
	known       bool
	base        bool
	typ, hook   string
	policy      string
	policySet   bool
	policyAt    tok // the policy word, where a refusal of it points
	policyNotLt bool
	family      string // the family of its table
	prio        int64  // a base chain's priority, as the kernel keeps it
	prioKnown   bool   // errata read the priority
	policyHere  bool   // the declaration being read set the policy
	commented   bool   // the declaration being read gave a comment
	knownAt     int    // the command that declared it
	rules       []nRule
}

// nSet is a named set or map: its elements, and whether something the
// files do not show can change them, a flag, a timeout, a rule that adds to
// it or an element errata could not resolve; its type as written, or as
// the expression of typeof names it, "" for one errata does not know; its
// flags, and the command that declared it.
type nSet struct {
	elems     []tok
	dynamic   bool
	isMap     bool
	typ       string
	interval  bool
	autoMerge bool
	knownAt   int
	at        tok     // the set's name where the files first declare it
	here      setDecl // what the block being read gives
}

// setDecl is what one block of a set gives, which nft checks of the
// declaration alone (set_evaluate): flags interval, auto-merge and where
// it stands, and a comment.
type setDecl struct {
	interval, autoMerge, comment bool
	autoMergeAt                  tok
}

// src is one file of the token stream and how far the read is in it.
type src struct {
	file string
	toks []tok
	pos  int
}

// nftRead is the read of one entry's files.
type nftRead struct {
	files  map[string][]byte
	paths  []string
	lexed  map[string][]tok
	etc    string
	budget int
	maybe  map[string]bool // the files namedByUnresolved names

	// The state of one file nft -f loads.
	main          string
	etcDir        string
	basedir       string
	stack         []*src
	scopes        []map[string][]tok
	tables        []*nTable
	includes      []record
	unresolved    bool
	openInclude   bool           // an include errata could not resolve came before: it may define anything
	maybeIncluded bool           // an include of another file errata could not resolve may name this one
	flushed       bool           // flush ruleset emptied every family: the read holds the whole ruleset
	epoch         int            // the top level command being read: a table block is one, its chains made before its rules
	unchecked     string         // what errata does not check of the first statement it leaves unchecked, which leaves every record not literal
	keys          map[string]int // how often the read reached each construct, which consult counts when it is not nil
	inTable       *nTable        // the table the command being read addresses, nil when errata has not read it
	lostAll       string         // the first construct errata does not model whose table errata cannot tell: every table is lost
}

// eof is the token past the last file's end.
var eof = tok{kind: -1, text: "end of file"}

// readNftables returns the records of files. Each file no other file
// includes is a file nft -f loads, read with its includes in place, and
// gives its records apart from the others'.
func readNftables(files []wire.File, etc string, maxBytes int64) ([]record, error) {
	r := &nftRead{files: map[string][]byte{}, lexed: map[string][]tok{}, etc: etc, budget: int(min(maxBytes, 1<<30))}
	for _, f := range files {
		if err := nftBytes(f); err != nil {
			return nil, err
		}
		r.files[f.Path] = f.Data
		r.paths = append(r.paths, f.Path)
	}
	mains, err := r.mains()
	if err != nil {
		return nil, err
	}
	var out []record
	for _, m := range mains {
		recs, err := r.load(m)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	return out, nil
}

// nftBytes refuses a file checkBytes refuses: a NUL or a CR, which nft's
// scanner takes in no token, and text that is no UTF-8, which no record
// holds.
func nftBytes(f wire.File) error {
	err := checkBytes(f)
	switch {
	case err == nil:
		return nil
	case strings.ContainsAny(string(f.Data), "\x00\r"):
		return &keyedRefusal{key: "syntax token", err: err}
	}
	return &keyedRefusal{key: "limit text", err: err}
}

// tokens are the tokens of the request's file p, scanned once.
func (r *nftRead) tokens(p string) ([]tok, error) {
	if t, ok := r.lexed[p]; ok {
		return t, nil
	}
	t, err := lexNft(p, r.files[p], r.budget)
	if err != nil {
		return nil, err
	}
	r.lexed[p] = t
	return t, nil
}

// spend takes n tokens of work from the budget, refusing the files past
// it: includes read a file again and defines copy their tokens, so the
// work of a read is bounded apart from the files' size.
func (r *nftRead) spend(n int) error {
	r.budget -= n
	if r.budget < 0 {
		return &keyedRefusal{key: "limit max_bytes", err: errors.New("the files' includes and defines expand to more tokens than max_bytes allows; raise max_bytes")}
	}
	return nil
}

// mains are the files nft -f loads: those no other file of the request
// includes, each read as the main file would read its includes.
func (r *nftRead) mains() ([]string, error) {
	included := map[string]bool{}
	for _, p := range r.paths {
		toks, err := r.tokens(p)
		if err != nil {
			return nil, err
		}
		r.setMain(p)
		for _, g := range r.includedBy(toks) {
			included[g] = included[g] || g != p
		}
	}
	var mains []string
	for _, p := range r.paths {
		if !included[p] {
			mains = append(mains, p)
		}
	}
	r.maybe = r.namedByUnresolved()
	if len(mains) == 0 && len(r.paths) > 0 {
		return nil, &keyedRefusal{key: "limit main", err: errors.New("every file of the request is included by another, so none is the file nft -f loads")}
	}
	return mains, nil
}

// includedBy are the files the include commands of toks name, resolved
// from the main file setMain set.
func (r *nftRead) includedBy(toks []tok) []string {
	var out []string
	for _, inc := range includePaths(toks) {
		got, _ := r.resolve(inc)
		out = append(out, got...)
	}
	return out
}

// includePaths are the paths the include commands of toks name.
func includePaths(toks []tok) []string {
	var out []string
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].is("include") && toks[i+1].kind == tString {
			out = append(out, toks[i+1].text)
		}
	}
	return out
}

// namedByUnresolved are the files of the request an include of another
// file could name that errata cannot resolve, such as include "./x.nft",
// which nft reads from its working directory, and the files that lie in a
// directory an include reads from but that it does not name, such as
// old.nft.bak beside the *.nft it matches, a hidden file glob skips, or
// any file under a directory include: the host may load such a file, or
// it is a leftover nft never reads, so it is no file nft -f loads on its
// own, and its records are not literal.
func (r *nftRead) namedByUnresolved() map[string]bool {
	out := map[string]bool{}
	for _, q := range r.paths {
		r.setMain(q)
		for _, inc := range includePaths(r.lexed[q]) {
			got, ok := r.resolve(inc)
			for _, p := range r.paths {
				if p != q && !slices.Contains(got, p) && (!ok && sameBase(inc, p) || r.besideInclude(q, inc, p)) {
					out[p] = true
				}
			}
		}
	}
	return out
}

// sameBase reports whether the base name of include inc matches p's.
func sameBase(inc, p string) bool {
	ok, err := path.Match(path.Base(inc), path.Base(p))
	return err == nil && ok
}

// besideInclude reports whether p lies in a directory the include inc of
// the main q reads from, other than q's own: the directory of the path it
// names, or that path itself when it ends in /.
func (r *nftRead) besideInclude(q, inc, p string) bool {
	for _, h := range r.candidates(inc) {
		dir := path.Dir(path.Clean(h))
		if strings.HasSuffix(inc, "/") {
			dir = path.Clean(h)
		}
		rest, ok := strings.CutPrefix(dir+"/", "/etc/")
		local := path.Join(r.etcDir, rest)
		if ok && local != path.Dir(q) && strings.HasPrefix(p, local+"/") {
			return true
		}
	}
	return false
}

// setMain makes p the file nft -f loads: the directory that stands for
// /etc is the spec's etc, or p's own directory, and nft looks for a
// relative include in p's directory on the host, then in /etc.
func (r *nftRead) setMain(p string) {
	r.main, r.etcDir, r.basedir = p, r.etc, ""
	if r.etcDir == "" {
		r.etcDir = path.Dir(p)
	}
	if rel, ok := under(p, r.etcDir); ok {
		r.basedir = path.Dir("/etc/" + rel)
	}
}

// under is p relative to dir, when p is below it.
func under(p, dir string) (string, bool) {
	if dir == "." {
		return p, true
	}
	return strings.CutPrefix(p, dir+"/")
}

// load reads the file p as nft -f loads it, and returns its records.
func (r *nftRead) load(p string) ([]record, error) {
	r.setMain(p)
	r.stack, r.scopes, r.tables, r.includes, r.unresolved, r.flushed = nil, []map[string][]tok{{}}, nil, nil, false, false
	r.openInclude, r.maybeIncluded, r.epoch, r.unchecked = false, r.maybe[p], 0, ""
	if err := r.push(p); err != nil {
		return nil, err
	}
	if err := r.settle(r.file(), "", eof); err != nil {
		return nil, err
	}
	return r.records()
}

// push puts the file p on the token stream, read before what follows.
func (r *nftRead) push(p string) error {
	if len(r.stack) >= maxIncludeDepth {
		return &keyedRefusal{key: "syntax include", err: fmt.Errorf("includes nest more than %d deep, which nft refuses", maxIncludeDepth)}
	}
	toks, err := r.tokens(p)
	if err != nil {
		return err
	}
	if err := r.spend(len(toks)); err != nil {
		return err
	}
	r.stack = append(r.stack, &src{file: p, toks: toks})
	return nil
}

// peek is the next token, eof past the last file. A file that ends gives
// way to the one that included it with no token between them, as nft's
// scanner pops it.
func (r *nftRead) peek() tok {
	for len(r.stack) > 0 {
		s := r.stack[len(r.stack)-1]
		if s.pos < len(s.toks) {
			return s.toks[s.pos]
		}
		r.stack = r.stack[:len(r.stack)-1]
	}
	return eof
}

// next takes the next token.
func (r *nftRead) next() tok {
	t := r.peek()
	if len(r.stack) > 0 {
		r.stack[len(r.stack)-1].pos++
	}
	return t
}

// fail is an error at t's place.
func fail(t tok, format string, args ...any) error {
	if t.kind < 0 {
		return fmt.Errorf("at the end of the file: "+format, args...)
	}
	return fmt.Errorf("%s:%d: "+format, append([]any{t.file, t.line}, args...)...)
}

// shown is t as a message names it.
func shown(t tok) string {
	switch t.kind {
	case tNewline:
		return "a line end"
	case -1:
		return "the end of the file"
	case tString:
		return strconv.Quote(t.text)
	case tVar:
		return "$" + t.text
	case tSetRef:
		return "@" + t.text
	}
	return strconv.Quote(t.text)
}

// expect takes the word or punctuation text, or refuses what stands there.
func (r *nftRead) expect(text string) error {
	if t := r.next(); !t.is(text) {
		return fail(t, "%s where nft wants %s", shown(t), strconv.Quote(text))
	}
	return nil
}

// separator takes the line end or ; a statement ends with, or at the top
// level the end of the file.
func (r *nftRead) separator(top bool) error {
	t := r.peek()
	switch {
	case t.sep():
		r.next()
		return nil
	case top && t.kind < 0:
		return nil
	}
	return fail(t, "%s where nft wants a line end or ;", shown(t))
}

// file reads the commands of the stream to its end.
func (r *nftRead) file() error {
	for {
		t := r.peek()
		switch {
		case t.kind < 0:
			return nil
		case t.sep():
			r.next()
		case r.common(t):
			r.epoch++
			if err := r.commonBlock(); err != nil {
				return err
			}
		default:
			r.epoch++
			r.inTable = nil
			if err := r.recovering(r.commandKey(), true, r.topCommand); err != nil {
				return err
			}
		}
	}
}

// topCommand reads a command of the top level and its separator.
func (r *nftRead) topCommand() error {
	if err := r.command(); err != nil {
		return err
	}
	return r.separator(true)
}

// place is where the read stands in the token stream: the files on it,
// each at its position.
type place struct {
	stack []*src
	pos   []int
}

// here is the place the read stands at.
func (r *nftRead) here() place {
	p := place{stack: slices.Clone(r.stack)}
	for _, s := range r.stack {
		p.pos = append(p.pos, s.pos)
	}
	return p
}

// back puts the read at p again.
func (r *nftRead) back(p place) {
	r.stack = p.stack
	for i, s := range r.stack {
		s.pos = p.pos[i]
	}
}

// recovering reads one command of the top level, top, or one member of a
// block with read, as the construct key. A failure settle does not refuse
// the file for leaves the read not literal, and the read passes over the
// statement whole, from its start, as passOver does.
func (r *nftRead) recovering(key string, top bool, read func() error) error {
	start, at := r.here(), r.peek()
	r.consult(key)
	err := read()
	if err == nil {
		return nil
	}
	if err := r.settle(err, key, at); err != nil {
		return err
	}
	r.lose(r.inTable, fmt.Sprintf("%s at %s:%d", asRefusal(err, key, at).construct(), at.file, at.line))
	r.back(start)
	r.passOver(top)
	return nil
}

// lose notes that what, a construct errata does not model, touched the
// table t, or any table when t is nil: what the table holds may then
// differ from the read's, so no later check of it refuses (knows).
func (r *nftRead) lose(t *nTable, what string) {
	switch {
	case t == nil && r.lostAll == "":
		r.lostAll = what
	case t != nil && t.lost == "":
		t.lost = what
	}
}

// knows reports whether the read knows what the table t holds of what the
// files built: no construct errata does not model touched it. Every check
// of t's chains, sets, elements and rules that would refuse the file asks
// it first, and once it is false leaves the check to nft, the read being
// not literal already. TestNoStateRefusalAfterALostTable holds every
// such refusal to it.
func (r *nftRead) knows(t *nTable) bool {
	return r.lostAll == "" && (t == nil || t.lost == "")
}

// whole reports whether the read holds all that the table t holds: after
// flush ruleset, and with knows.
func (r *nftRead) whole(t *nTable) bool {
	return r.flushed && r.knows(t)
}

// passOver takes the tokens of a statement errata does not model, as they
// stand: up to and past the line end or ; that ends it outside braces and
// brackets, or up to the } that ends the block it stands in, or the end of
// the files. It takes one token at least, so a read that fails where it
// starts goes on.
func (r *nftRead) passOver(top bool) {
	depth := 0
	for taken := 0; ; taken++ {
		t := r.peek()
		switch {
		case t.kind < 0:
			return
		case depth == 0 && t.sep():
			r.next()
			return
		case depth == 0 && !top && t.is("}") && taken > 0:
			return
		}
		depth = bracketDepth(depth, t)
		r.next()
	}
}

// bracketDepth is the depth of braces and brackets after t, from depth.
func bracketDepth(depth int, t tok) int {
	switch {
	case t.is("{") || t.is("["):
		return depth + 1
	case t.is("}") || t.is("]"):
		return max(0, depth-1)
	}
	return depth
}

// common reports whether t starts what every block takes: include,
// define, redefine or undefine.
func (r *nftRead) common(t tok) bool {
	return t.is("include") || t.is("define") || t.is("redefine") || t.is("undefine")
}

// commonBlock reads include, define, redefine or undefine and the
// separator after it. Each is a construct of nft's parser, whose errors
// it reports for every input of the shape (nftSyntax).
func (r *nftRead) commonBlock() error {
	at := r.peek()
	key := map[bool]string{true: "syntax include", false: "syntax define"}[at.is("include")]
	return r.settle(r.common1(), key, at)
}

// common1 reads include, define, redefine or undefine and the separator
// after it.
func (r *nftRead) common1() error {
	t := r.next()
	switch t.text {
	case "include":
		return r.include(t)
	case "undefine":
		name, err := r.identifier("a define's name")
		if err != nil {
			return err
		}
		delete(r.scopes[len(r.scopes)-1], name.text)
		return r.separator(false)
	}
	return r.define(t.text == "redefine")
}

// define reads define or redefine name = value. A define may not name one
// a scope it sees already holds; redefine replaces it in this scope.
func (r *nftRead) define(redefine bool) error {
	name, err := r.identifier("a define's name")
	if err != nil {
		return err
	}
	if err := r.expect("="); err != nil {
		return err
	}
	if _, ok := r.lookup(name.text); ok && !redefine {
		return fail(name, "define %s again, which nft refuses as a redefinition; write redefine", name.text)
	}
	value, err := r.until()
	if err != nil {
		return err
	}
	if len(value) == 0 {
		return fail(name, "define %s with no value, which nft refuses", name.text)
	}
	if err := defineValue(name, value); err != nil {
		return err
	}
	if err := r.separator(false); err != nil {
		return err
	}
	r.scopes[len(r.scopes)-1][name.text] = value
	return nil
}

// lookup is the value of the define name, from the innermost scope out.
func (r *nftRead) lookup(name string) ([]tok, bool) {
	for i := len(r.scopes) - 1; i >= 0; i-- {
		if v, ok := r.scopes[i][name]; ok {
			return v, true
		}
	}
	return nil, false
}

// identifier takes a name: a word that is no keyword of nft's first state,
// or last.
func (r *nftRead) identifier(what string) (tok, error) {
	t := r.next()
	if t.kind != tWord || slices.Contains(keywords, t.text) || !nameStart(t.text) {
		return t, fail(t, "%s where nft wants %s", shown(t), what)
	}
	return t, nil
}

// nameStart reports whether w is a word the scanner reads as a name: led
// by a letter, a _ or a ., as {string} in scanner.l.
func nameStart(w string) bool {
	c := w[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '.'
}

// until takes the tokens up to the separator that ends a statement, the
// line ends inside braces and brackets taken as blanks, with each define
// substituted. A } at depth 0 is refused, as nft wants the
// separator before a block's }.
func (r *nftRead) until() ([]tok, error) {
	var out []tok
	depth := 0
	for {
		t := r.peek()
		switch {
		case t.kind < 0 || depth == 0 && t.sep():
			return out, r.unclosed(t, depth)
		case t.kind == tNewline:
			r.next()
			continue
		}
		var err error
		if depth, err = nesting(t, depth); err != nil {
			return nil, err
		}
		r.next()
		toks, err := r.substitute(t)
		if err != nil {
			return nil, err
		}
		out = append(out, toks...)
	}
}

// unclosed refuses a statement that ends inside braces or brackets.
func (r *nftRead) unclosed(t tok, depth int) error {
	if depth > 0 {
		return syntaxError("syntax brace", t, "%s inside { or [ that is not closed, which nft refuses", shown(t))
	}
	return nil
}

// nesting is the depth of braces and brackets after t, refusing a close
// that opens nothing.
func nesting(t tok, depth int) (int, error) {
	switch {
	case t.is("{") || t.is("["):
		return depth + 1, nil
	case !t.is("}") && !t.is("]"):
		return depth, nil
	case depth == 0:
		return 0, syntaxError("syntax brace", t, "%s before the line end or ; that ends the statement, which nft wants", shown(t))
	}
	return depth - 1, nil
}

// substitute is t with a define it names replaced by its value, each
// token of it marked as a define's, which nft takes only as a value, and
// standing where t stands. A
// define no scope holds is refused, as nft refuses it, unless an include
// errata could not resolve came before it and may define it: then it is
// kept, marked unresolved. errata reads a file as nft -f loads it, with no
// -D.
func (r *nftRead) substitute(t tok) ([]tok, error) {
	if t.kind != tVar {
		return []tok{t}, nil
	}
	v, ok := r.lookup(t.text)
	switch {
	case !ok && !r.openInclude:
		return nil, syntaxError("syntax define", t, "$%s, which no define before it gives in its scope, so nft refuses it as an unknown identifier", t.text)
	case !ok:
		t.unresolved, t.defined, r.unresolved = true, true, true
		return []tok{t}, nil
	}
	if err := r.spend(len(v)); err != nil {
		return nil, err
	}
	out := make([]tok, len(v))
	for i, x := range v {
		x.defined, x.file, x.line = true, t.file, t.line
		x.flagList = x.flagList || x.is(",") && !v[0].is("{")
		out[i] = x
	}
	return out, nil
}

// include reads include "path" and its separator, and puts the files it
// names on the stream. An include errata cannot resolve leaves an include
// record, makes the read's records not literal, and loses every table
// (knows): the host's file may change what any of them holds.
func (r *nftRead) include(at tok) error {
	t := r.next()
	if t.kind != tString {
		return syntaxError("syntax include", t, "%s where nft wants the include's path in double quotes", shown(t))
	}
	if err := r.separator(false); err != nil {
		return err
	}
	got, ok := r.resolve(t.text)
	if !ok {
		r.unresolved, r.openInclude = true, true
		r.lose(nil, fmt.Sprintf("the include %s at %s:%d", strconv.Quote(t.text), at.file, at.line))
		rec := emptyRecord(at.file, at.line, "", "", "")
		rec.kind, rec.notLiteral, rec.other = kindInclude, true, []string{t.text}
		r.includes = append(r.includes, rec)
		return nil
	}
	for i := len(got) - 1; i >= 0; i-- {
		if err := r.push(got[i]); err != nil {
			return &keyedRefusal{key: asRefusal(err, "syntax include", at).key, at: at, err: fail(at, "%v", err)}
		}
	}
	return nil
}

// resolve is the request's files the include s names, in the order nft
// reads them, and whether errata could tell. nft reads an absolute path,
// and one led by ./ or ../ from its working directory; any other it looks
// for in the main file's directory, then in /etc, a pattern in both. A
// path outside /etc, one from the working directory, a file named
// outright that the request does not hold and a pattern that matches none
// of its files are what errata cannot tell: the host may hold them.
func (r *nftRead) resolve(s string) ([]string, bool) {
	hosts := r.candidates(s)
	if hosts == nil {
		return nil, false
	}
	wildcard := strings.ContainsAny(s, "*?[")
	var out []string
	for _, h := range hosts {
		got := r.match(h)
		if !wildcard && len(got) > 0 {
			return got[:1], true
		}
		out = append(out, got...)
	}
	return out, len(out) > 0
}

// candidates are the paths nft tries for include s, in its order: s
// itself when it starts with /, else the main file's directory and /etc;
// nil for one led by ./ or ../, which nft reads from its working
// directory, and one with a \.
func (r *nftRead) candidates(s string) []string {
	switch {
	case strings.HasPrefix(s, "/"):
		return []string{s}
	case strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.Contains(s, `\`):
		return nil
	case r.basedir != "":
		return []string{r.basedir + "/" + s, "/etc/" + s}
	}
	return []string{"/etc/" + s}
}

// match is the request's files the host path h names, h a pattern as
// glob(3) reads it: a path under /etc is read below the directory that
// stands for it, and none other is in the repository.
func (r *nftRead) match(h string) []string {
	clean := path.Clean(h)
	rest, ok := strings.CutPrefix(clean, "/etc/")
	if !ok {
		return nil
	}
	pattern := path.Join(r.etcDir, rest)
	var out []string
	for _, p := range r.paths {
		if globMatch(pattern, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// globMatch reports whether p matches pattern as glob(3) matches a path:
// name by name, a * or ? matching no / and no . at the start of a name,
// and [! a negated class.
func globMatch(pattern, p string) bool {
	ps, names := strings.Split(pattern, "/"), strings.Split(p, "/")
	if len(ps) != len(names) {
		return false
	}
	for i, seg := range ps {
		if strings.HasPrefix(names[i], ".") && !strings.HasPrefix(seg, ".") {
			return false
		}
		seg = strings.ReplaceAll(seg, "[!", "[^")
		if ok, err := path.Match(seg, names[i]); err != nil || !ok {
			return false
		}
	}
	return true
}
