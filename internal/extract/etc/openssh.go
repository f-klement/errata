package etc

import (
	"bytes"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// sshGives opens a refusal that names what a line gives a keyword, as
// "gives X no argument"; the refusals share it so they read alike.
const sshGives = "gives "

// readOpenSSH is the reader of a file of tool, sshd or ssh, whose blocks the
// keywords in blocks open. It reads a line as OpenSSH 10.0p2 does, so a
// spelling that opens a block for the tool opens one here, and one that
// does not opens none:
//
//   - A line ends at a LF alone, as getline ends it. A lone CR is white
//     space around the keyword (strdelim) and a byte of an argument
//     (argv_split).
//   - sshd takes the spaces, tabs and CRs off the start of a line
//     (load_server_config); ssh does not, which strip sets apart. Both take
//     spaces, tabs, CRs and form feeds off its end, never its first byte.
//   - The keyword is strdelim's, and the arguments argv_split's.
//
// A line the tool refuses for its form, or reads where errata cannot
// follow it, makes the read an error (sshRefusal), so a rule cannot pass on
// it: a keyword with no argument or only a comment or an empty word, a
// quote never closed, a Match line whose criteria the tool refuses, and the
// other lines an sshRefusal below names. errata does not check a value
// against what the keyword takes, so a file the tool refuses for its value,
// such as PasswordAuthentication maybe, still reads.
func readOpenSSH(tool string, strip bool, blocks ...string) func([]byte, *core.Meter, func(*entry) error) error {
	return func(data []byte, m *core.Meter, visit func(*entry) error) error {
		r := &sshReader{tool: tool, strip: strip, blocks: blocks, visit: visit, lines: core.NewLineCursor(data)}
		for off := 0; off < len(data); {
			end := len(data)
			if i := bytes.IndexByte(data[off:], '\n'); i >= 0 {
				end = off + i
			}
			if err := m.Charge(core.LineWork + end + 1 - off); err != nil {
				return err
			}
			if err := r.line(data[off:end], off); err != nil {
				return err
			}
			off = end + 1
		}
		return nil
	}
}

// sshReader reads the lines of one OpenSSH file. Its buffers are reused
// from line to line, as an entry's slices are valid only while the visit
// runs.
type sshReader struct {
	tool   string
	strip  bool
	blocks []string
	visit  func(*entry) error
	lines  *core.LineCursor // counts lines as errata does, at a lone CR too
	e      entry
	words  [][]byte
	// key is the keyword in lower case, value its arguments (value), and
	// block the line that opened the block the lines are under, nil before
	// the first.
	key, value, block []byte
}

// line reads s, one line of the file without its LF, which starts at
// offset off.
func (r *sshReader) line(s []byte, off int) error {
	if i := bytes.IndexByte(s, 0); i >= 0 {
		return sshRefusal{r.lines.At(off + i), "holds a NUL byte, where " + r.tool + " stops reading the line"}
	}
	if r.strip {
		n := len(s) - len(bytes.TrimLeft(s, " \t\r"))
		s, off = s[n:], off+n
	}
	s = trimEnd(s)
	kw, at, rest, ok := sshKeyword(s)
	if !ok {
		return nil
	}
	n := r.lines.At(off + at)
	var args []byte
	if rest >= 0 {
		args = s[rest:]
	}
	jinja := core.HasJinja(s)
	words, err := r.arguments(args, kw, n, jinja)
	if err != nil {
		return err
	}
	r.key = lower(r.key, kw)
	if slices.Contains(r.blocks, string(r.key)) {
		return r.header(n, words, jinja)
	}
	if r.value, err = r.values(args, kw, words, n, jinja); err != nil {
		return err
	}
	r.e = entry{key: r.key, value: r.value, block: r.block, line: n}
	return r.visit(&r.e)
}

// trimEnd is s without the spaces, tabs, CRs and form feeds at its end, as
// both tools take them off; its first byte stays, which their loop never
// reaches.
func trimEnd(s []byte) []byte {
	for len(s) > 1 && bytes.IndexByte([]byte(" \t\r\f"), s[len(s)-1]) >= 0 {
		s = s[:len(s)-1]
	}
	return s
}

// sshKeyword is the keyword of s as the tools read it, where it starts in s,
// and where its arguments start, -1 for nowhere. ok is false for a line
// they pass over: an empty one, one whose keyword starts with #, one whose
// keyword opens a quote it never closes, and one whose keyword is empty
// after the one empty word they skip, such as "" "" Match.
func sshKeyword(s []byte) (kw []byte, at, rest int, ok bool) {
	kw, rest, ok = strdelim(s, 0)
	if ok && len(kw) == 0 {
		at = rest
		kw, rest, ok = strdelim(s, rest)
	}
	return kw, at, rest, ok && len(kw) > 0 && kw[0] != '#'
}

// strdelim is misc.c's strdelim over s from i: the word there, and where
// the next starts, -1 when the line ends with the word. The word runs to
// a space, a tab, a CR, a LF, a = or a double quote. A quote is dropped and
// the word runs on to the next quote, where it ends, so "Match"User is the
// word Match; ok is false when no quote closes it, and for i of -1. The
// white space after the word is skipped, and one = with white space after
// it unless the word ended at a = or a quote.
func strdelim(s []byte, i int) (w []byte, next int, ok bool) {
	if i < 0 {
		return nil, -1, false
	}
	j := bytes.IndexAny(s[i:], " \t\r\n\"=")
	if j < 0 {
		return s[i:], -1, true
	}
	j += i
	if s[j] == '"' {
		k := bytes.IndexByte(s[j+1:], '"')
		if k < 0 {
			return nil, -1, false
		}
		k += j + 1
		return slices.Concat(s[i:j], s[j+1:k]), skipBlank(s, k+1), true
	}
	next = skipBlank(s, j+1)
	if s[j] != '=' && next < len(s) && s[next] == '=' {
		next = skipBlank(s, next+1)
	}
	return s[i:j], next, true
}

// skipBlank is the offset of the first byte of s from i that is no space,
// tab, CR or LF, strdelim's white space.
func skipBlank(s []byte, i int) int {
	for i < len(s) && bytes.IndexByte([]byte(" \t\r\n"), s[i]) >= 0 {
		i++
	}
	return i
}

// arguments are the words of args, the arguments of the keyword kw on line
// n. A keyword with nothing after it, and a quote never closed, make the
// tool refuse the file, but on a line with a template engine's marks
// (jinja), where the quote or the rest of the line may be the engine's:
// such a line reads as the words it holds. A CR inside a word is a byte of
// the word to the tool, where errata ends a line, so a value would hold a
// line end: such a line is refused too.
func (r *sshReader) arguments(args, kw []byte, n int, jinja bool) ([][]byte, error) {
	if len(args) == 0 && !jinja {
		return nil, r.refusal(n, sshGives+core.Quote(string(kw))+" no argument")
	}
	words, closed := argvSplit(r.words[:0], args)
	r.words = words
	if !closed && !jinja {
		return nil, r.refusal(n, "opens a quote it does not close")
	}
	if holdsCR(append(words, kw)) {
		return nil, sshRefusal{n, "holds a CR inside a word, which " + r.tool + " reads as a byte of the word, where errata ends a line"}
	}
	return words, nil
}

// holdsCR reports whether a word of words holds a CR.
func holdsCR(words [][]byte) bool {
	return slices.ContainsFunc(words, func(w []byte) bool { return bytes.IndexByte(w, '\r') >= 0 })
}

// header visits a Match or Host line, whose block the lines after it are
// under. The tools refuse a Match with no criterion, one whose criteria
// they refuse (matchRefusal) and an empty word on either; a Host with no
// pattern is a block that matches no host. They read every Match line's
// criteria as they load the file, whatever block a value is in, so such a
// line refuses the file. A Match line with a criterion errata cannot
// evaluate (opaque) opens its block with why, and a value read under it is
// unknown. On a line with a template engine's marks the criteria are not
// checked, as the engine may write the missing word.
func (r *sshReader) header(n int, words [][]byte, jinja bool) error {
	name := "Host"
	if string(r.key) == "match" {
		name = "Match"
	}
	why, opaque := "", ""
	if name == "Match" && !jinja {
		why, opaque = matchRefusal(r.tool, words)
	}
	switch {
	case name == "Match" && (len(words) == 0 || bytes.HasPrefix(words[0], []byte("#"))):
		// match_cfg_line ends the criteria at a word that starts with #,
		// quoted or not, and refuses a line with none before it.
		return r.refusal(n, "gives Match no criterion")
	case slices.ContainsFunc(words, func(w []byte) bool { return len(w) == 0 }):
		return r.refusal(n, sshGives+name+" an empty word")
	case why != "":
		return r.refusal(n, why)
	}
	r.block = assembleWords(append(append(r.block[:0], r.key...), ' '), words)
	r.e = entry{key: r.key, block: r.block, line: n, header: true, opaque: opaque}
	return r.visit(&r.e)
}

// matchRefusal is why the tool refuses the criteria of a Match line, words,
// as match_cfg_line in servconf.c and readconf.c reads them, or "" when it
// takes them; it reads every criterion, so one it refuses refuses the line
// whatever the others say, as in Match User nomatch User. The criteria end
// at a word that starts with #. A criterion's argument is the rest of its
// word after a = or the next word; the tools refuse one that is missing,
// empty or starts with # (ssh takes an empty one for tagged and command).
// all takes none and ends the line, but the tools refuse it after another
// criterion (sshd counts all itself among them, so after any; ssh after
// two) and before a word that is neither empty nor starts with #. The
// tools refuse a criterion name not in their list in match_cfg_line of
// 10.0p2.
//
// opaque is why errata cannot evaluate a criterion of a line the tool does
// not refuse for its form (matchGrammar.opaque), or "".
func matchRefusal(tool string, words [][]byte) (why, opaque string) {
	g := sshdMatch
	if tool == "ssh" {
		g = sshMatch
	}
	for i, seen := 0, 0; i < len(words) && !isComment(words[i]); seen++ {
		attrib := string(bytes.ToLower(words[i]))
		if g.bang {
			attrib = strings.TrimPrefix(attrib, "!")
		}
		i++
		switch {
		case attrib == "all":
			return allRefusal(seen > g.limit, words[i:]), opaque
		case slices.Contains(g.bare, attrib):
			continue
		}
		c, why, n := g.argument(tool, attrib, words[i:])
		if why != "" {
			return why, ""
		}
		if opaque == "" {
			opaque = g.opaque(c)
		}
		i += n
	}
	return "", opaque
}

// matchGrammar is how one tool's match_cfg_line reads a criterion: how
// many criteria may come before all, the criteria that take no argument
// besides all, those it reads written name=argument (it reads any other
// word up to its next as the name), the other criteria it knows that take
// an argument, and whether a ! may negate one.
type matchGrammar struct {
	limit              int
	bare, joins, other []string
	bang               bool
}

var (
	sshdMatch = matchGrammar{0, []string{"invalid-user"}, []string{"user", "group", "host", "address", "localaddress", "localport", "rdomain", "version"}, nil, false}
	sshMatch  = matchGrammar{1, []string{"canonical", "final"}, []string{"host", "originalhost", "user", "localuser", "localnetwork", "version", "tagged", "command", "exec"}, []string{"sessiontype"}, true}
)

// matchArg is a criterion of a Match line that takes an argument: its name,
// in lower case and without a ! before it, and its argument.
type matchArg struct{ name, arg string }

// argument is the criterion attrib with its argument, why the tool refuses
// the argument, or "", and how many of rest, the words after attrib, it
// takes.
func (g matchGrammar) argument(tool, attrib string, rest [][]byte) (matchArg, string, int) {
	name, arg, joined := strings.Cut(attrib, "=")
	if !slices.Contains(g.joins, name) {
		name, arg, joined = attrib, "", false
	}
	n := 0
	if !joined {
		if len(rest) == 0 {
			return matchArg{}, "gives the Match criterion " + core.Quote(name) + " no argument", 0
		}
		arg, n = string(rest[0]), 1
	}
	if !takesArg(tool, name, arg) {
		return matchArg{}, "gives the Match criterion " + core.Quote(name) + " no argument but a comment or an empty word", n
	}
	if !slices.Contains(g.joins, name) && !slices.Contains(g.other, name) {
		return matchArg{}, "names a Match criterion " + tool + " does not know, " + core.Quote(name), n
	}
	return matchArg{name, arg}, "", n
}

// opaque is why errata cannot evaluate the criterion c, which the tool
// takes for its form and knows, or "". errata says a criterion does not
// hold only where it can evaluate it, so a block with such a criterion is
// unknown rather than decided by another criterion that does not hold. The
// cases are values errata cannot read, which need not mean the tool
// refuses the file: an address list of sshd's whose entries errata does not
// read as addr_match_list does (addressList), ssh's localnetwork list read
// so (networkList), and a LocalPort that is no port number, which sshd
// looks up as a service name on the host, or refuses.
func (g matchGrammar) opaque(c matchArg) string {
	switch {
	case (c.name == "address" || c.name == "localaddress") && !addressList(c.arg):
		return "gives Match " + c.name + " " + core.Quote(c.arg) + ", which errata does not read as sshd reads an address list"
	case c.name == "localnetwork" && !networkList(c.arg):
		return "gives Match localnetwork " + core.Quote(c.arg) + ", which errata does not read as ssh reads a list of networks"
	case c.name == "localport" && !portNumber(c.arg):
		return "gives Match localport " + core.Quote(c.arg) + ", which is no port number, and sshd reads it as a service name of the host or refuses it"
	}
	return ""
}

// addressList reports whether errata reads each entry of list, split at
// commas with one ! taken off, as addr_match_list does: an entry without a
// / that bareAddress reads, or a network address/length whose length fits
// the address and sets no bit past it. addr_match_list refuses an empty
// entry and a network whose length does not fit or which sets such a bit,
// and reads a / it cannot parse as a network as a pattern, which errata
// does not follow.
func addressList(list string) bool {
	for p := range strings.SplitSeq(list, ",") {
		p = strings.TrimPrefix(p, "!")
		switch {
		case p == "":
			return false
		case strings.Contains(p, "/"):
			if !network(p) {
				return false
			}
		case !bareAddress(p):
			return false
		}
	}
	return true
}

// bareAddress reports whether errata reads p, an entry without a /, as
// addr_pton_cidr does. That reads p with getaddrinfo, numeric hosts only,
// as an address of its full length, and addr_match_list matches p as a
// pattern only when it fails. errata reads an address netip reads, with no
// zone, which addrOne compares as an address, and a pattern no address
// is written as. getaddrinfo also takes the legacy IPv4 forms netip
// refuses (010.0.0.1, 16909060, 0x1.2.3.4, 10.1), each part of which
// starts with a digit and holds hex digits and x, and a zone by the
// host's interface names, so errata reads no entry with a %, none netip
// refuses that holds a colon and only the bytes of an address, and none
// that starts with a digit and holds only those of a legacy form.
func bareAddress(p string) bool {
	if strings.Contains(p, "%") {
		return false
	}
	if _, err := netip.ParseAddr(p); err == nil {
		return true
	}
	if strings.Trim(p, "0123456789abcdefABCDEFxX.:") != "" {
		return true
	}
	return !strings.Contains(p, ":") && (p[0] < '0' || p[0] > '9')
}

// networkList reports whether errata reads each entry of list, split at
// commas, as addr_match_cidr_list does: an address, or a network that
// network reads, written in hex digits, dots, colons and a / only. It
// refuses an empty entry, any other byte (a ! or the % of a zone, which
// netip reads), and an entry addr_pton_cidr refuses; errata reads none it
// is unsure of.
func networkList(list string) bool {
	for p := range strings.SplitSeq(list, ",") {
		if strings.Trim(p, "0123456789abcdefABCDEF.:/") != "" {
			return false
		}
		if _, err := netip.ParseAddr(p); err != nil && !network(p) {
			return false
		}
	}
	return true
}

// network reports whether p is address/length with a length that fits the
// address and no bit set past it.
func network(p string) bool {
	n, err := netip.ParsePrefix(p)
	return err == nil && n.Masked() == n
}

// portNumber reports whether s is a port as decimal digits, at most 65535,
// which a2port reads without a lookup.
func portNumber(s string) bool {
	if strings.Trim(s, "0123456789") != "" {
		return false
	}
	p, err := strconv.Atoi(s)
	return err == nil && p <= 65535
}

// allRefusal is why the tool refuses Match all, after more criteria than it
// takes (after) and with rest the words after it, or "".
func allRefusal(after bool, rest [][]byte) string {
	if after || len(rest) > 0 && len(rest[0]) > 0 && !isComment(rest[0]) {
		return "puts Match all beside another criterion"
	}
	return ""
}

// takesArg reports whether the tool takes arg as the argument of the Match
// criterion name: one that is not empty and does not start with #, and for
// ssh's tagged and command an empty one too.
func takesArg(tool, name, arg string) bool {
	if arg == "" {
		return tool == "ssh" && (name == "tagged" || name == "command")
	}
	return arg[0] != '#'
}

// isComment reports whether w starts with #.
func isComment(w []byte) bool { return len(w) > 0 && w[0] == '#' }

// argvSplit is misc.c's argv_split, which a # that starts a word ends: the
// words of s, appended to out, and whether every quote is closed. A quote
// never closed runs to the end of s.
func argvSplit(out [][]byte, s []byte) ([][]byte, bool) {
	for i := 0; i < len(s); i++ {
		if isSpace(s[i]) {
			continue
		}
		if s[i] == '#' {
			break
		}
		var w []byte
		var closed bool
		w, i, closed = argvWord(s, i)
		out = append(out, w)
		if !closed {
			return out, false
		}
	}
	return out, true
}

// argvWord is the word of s at i, where it ends, and whether its quotes
// are closed. It runs to a space or a tab outside quotes. A " or a ' opens
// a quote that runs to the next of its kind, and both are dropped. A \
// before a quote, a \ and, outside quotes, a space is dropped and the byte
// after it kept; before any other byte it is kept.
func argvWord(s []byte, i int) (w []byte, end int, closed bool) {
	w = []byte{}
	var quote byte
	for ; i < len(s); i++ {
		if quote == 0 && isSpace(s[i]) {
			return w, i, true
		}
		if s[i] == '\\' && i+1 < len(s) && escaped(s[i+1], quote) {
			i++
			w = append(w, s[i])
			continue
		}
		var keep bool
		quote, keep = quoteStep(quote, s[i])
		if keep {
			w = append(w, s[i])
		}
	}
	return w, i, quote == 0
}

// escaped reports whether a \ before c, inside quote, escapes it.
func escaped(c, quote byte) bool {
	return c == '"' || c == '\'' || c == '\\' || c == ' ' && quote == 0
}

// quoteStep is the quote argvWord is inside after c, and whether c is a
// byte of the word rather than a quote that opens or closes.
func quoteStep(quote, c byte) (byte, bool) {
	switch {
	case quote == 0 && (c == '"' || c == '\''):
		return c, false
	case quote != 0 && c == quote:
		return 0, false
	}
	return quote, true
}

// values is the value of an entry of the keyword r.key, written kw, on
// line n, with the arguments args split into words. A keyword OpenSSH
// reads the rest of the line for has that text (wholeLines); any other has
// its words joined by one space, as sshd -T writes them. An Include's value
// is no value a spec selects, but the paths the loader reads
// (openSSHWords), so its words are written to be read back.
//
// Such a keyword with only a comment after it, or with an empty word, is a
// line the tools refuse ("missing argument", "empty argument"), and a rule
// would read the empty value there: on a line with a template engine's
// marks it reads, as the engine may write the word.
func (r *sshReader) values(args, kw []byte, words [][]byte, n int, jinja bool) ([]byte, error) {
	if kind, ok := wholeLines[r.tool][string(r.key)]; ok {
		return kind(r, args, words, n, jinja)
	}
	if !jinja && (len(words) == 0 || slices.ContainsFunc(words, isEmpty)) {
		return nil, r.refusal(n, sshGives+core.Quote(string(kw))+" no argument but a comment or an empty word")
	}
	if string(r.key) == "include" {
		return assembleWords(r.value[:0], words), nil
	}
	v := r.value[:0]
	for i, w := range words {
		if i > 0 {
			v = append(v, ' ')
		}
		v = append(v, w...)
	}
	return v, nil
}

func isEmpty(w []byte) bool { return len(w) == 0 }

// wholeLine reads the value of a keyword OpenSSH takes the rest of the line
// for, rather than argv_split's words, from args, its words, on line n.
type wholeLine func(r *sshReader, args []byte, words [][]byte, n int, jinja bool) ([]byte, error)

// wholeLines are the keywords of each tool whose value is not its words
// joined, read from servconf.c and readconf.c of 10.0p2: those it keeps as
// the rest of the line after the keyword (xstrdup(str + len)), comment and
// quotes included, and sshd's Subsystem, whose command it writes back with
// argv_assemble. sshd -T and ssh -G print each so (TestOpenSSHWholeLines).
var wholeLines = map[string]map[string]wholeLine{
	"sshd": {
		"forcecommand":                restOfLine,
		"versionaddendum":             restOfLine,
		"authorizedkeyscommand":       absCommand,
		"authorizedprincipalscommand": absCommand,
		"subsystem":                   subsystem,
	},
	"ssh": {
		"proxycommand":      command,
		"localcommand":      command,
		"remotecommand":     command,
		"knownhostscommand": command,
		"proxyjump":         jump,
		"versionaddendum":   restOfLine,
	},
}

// restOfLine is the rest of the line as written. A CR in it, which a word
// may not hold either (arguments), would be a line end inside the value.
func restOfLine(r *sshReader, args []byte, _ [][]byte, n int, _ bool) ([]byte, error) {
	if bytes.IndexByte(args, '\r') >= 0 {
		return nil, sshRefusal{n, "holds a CR, which " + r.tool + " reads as a byte of the value, where errata ends a line"}
	}
	return append(r.value[:0], args...), nil
}

// absCommand is sshd's parse_command, the rest of the line, which sshd
// refuses unless it starts with / or is none in any case: a quoted path, a
// comment alone and "" are no absolute path. On a line with a template
// engine's marks it reads, as the engine may write the path.
func absCommand(r *sshReader, args []byte, words [][]byte, n int, jinja bool) ([]byte, error) {
	if !jinja && !bytes.HasPrefix(args, []byte("/")) && !bytes.EqualFold(args, []byte("none")) {
		name := "AuthorizedKeysCommand"
		if string(r.key) == "authorizedprincipalscommand" {
			name = "AuthorizedPrincipalsCommand"
		}
		return nil, sshRefusal{n, sshGives + name + " no absolute path, which sshd refuses"}
	}
	return restOfLine(r, args, words, n, jinja)
}

// command is ssh's parse_command: the rest of the line without the spaces
// and = at its start.
func command(r *sshReader, args []byte, words [][]byte, n int, jinja bool) ([]byte, error) {
	return restOfLine(r, bytes.TrimLeft(args, " \t\r\n="), words, n, jinja)
}

// jump is ssh's ProxyJump, which parse_jump reads to the first # and, as its
// rtrim takes off every white space byte but the first rather than only
// those at the end, to the first white space: ProxyJump a b is a. ssh
// refuses one with nothing before them.
func jump(r *sshReader, args []byte, _ [][]byte, n int, jinja bool) ([]byte, error) {
	v := bytes.TrimLeft(args, " \t\r\n=")
	if i := bytes.IndexAny(v, "# \t\n\v\f\r"); i >= 0 {
		v = v[:i]
	}
	if len(v) == 0 && !jinja {
		return nil, sshRefusal{n, "gives ProxyJump no host before a comment, which ssh refuses"}
	}
	return append(r.value[:0], v...), nil
}

// subsystem is sshd's Subsystem: its name as written, then its command and
// the command's arguments written back with argv_assemble, as sshd keeps
// them. sshd refuses an empty name and a missing or empty command.
func subsystem(r *sshReader, _ []byte, words [][]byte, n int, jinja bool) ([]byte, error) {
	if !jinja && (len(words) < 2 || len(words[0]) == 0 || len(words[1]) == 0) {
		return nil, sshRefusal{n, "gives Subsystem no name or no command, which sshd refuses"}
	}
	v := r.value[:0]
	if len(words) > 0 {
		v = append(v, words[0]...)
	}
	if len(words) > 1 {
		v = argvAssemble(append(v, ' '), words[1:2])
	}
	if len(words) > 2 {
		if tail := argvAssemble(nil, words[2:]); len(tail) > 0 {
			v = append(append(v, ' '), tail...)
		}
	}
	return v, nil
}

// argvAssemble is misc.c's argv_assemble, appended to buf: the words joined
// by one space, a \ before each \, ' and " in them, and a word that holds a
// space or a tab in double quotes.
func argvAssemble(buf []byte, words [][]byte) []byte {
	for i, w := range words {
		if i > 0 {
			buf = append(buf, ' ')
		}
		ws := bytes.ContainsAny(w, " \t")
		if ws {
			buf = append(buf, '"')
		}
		for _, c := range w {
			if c == '\\' || c == '\'' || c == '"' {
				buf = append(buf, '\\')
			}
			buf = append(buf, c)
		}
		if ws {
			buf = append(buf, '"')
		}
	}
	return buf
}

// assembleWords appends words to buf, joined by one space, so argvSplit
// reads the same words back (appendWord).
func assembleWords(buf []byte, words [][]byte) []byte {
	for i, w := range words {
		if i > 0 {
			buf = append(buf, ' ')
		}
		buf = appendWord(buf, w)
	}
	return buf
}

// appendWord appends w to buf as it is, or, where argvSplit would read it
// as another word, in double quotes with a \ before each " and \ in it:
// when it is empty, starts with #, or holds a space, a tab, a quote or two
// \ in a row.
func appendWord(buf, w []byte) []byte {
	if len(w) > 0 && w[0] != '#' && !bytes.ContainsAny(w, " \t\"'") && !bytes.Contains(w, []byte(`\\`)) {
		return append(buf, w...)
	}
	buf = append(buf, '"')
	for _, c := range w {
		if c == '"' || c == '\\' {
			buf = append(buf, '\\')
		}
		buf = append(buf, c)
	}
	return append(buf, '"')
}

// sshRefusal is a line of an OpenSSH file the tool refuses, or reads where
// errata cannot follow it.
// refusal is the refusal of line n for why, which the tool refuses.
func (r *sshReader) refusal(n int, why string) sshRefusal {
	return sshRefusal{n, why + ", which " + r.tool + " refuses"}
}

type sshRefusal struct {
	line int
	why  string
}

func (e sshRefusal) Error() string { return fmt.Sprintf("line %d %s", e.line, e.why) }

// openSSHWords are the words of v, a value or a block the OpenSSH reader
// wrote (assembleWords), as argv_split reads them back: an Include's paths
// and a Match or Host line's criteria and patterns.
func openSSHWords(v []byte) []string {
	f, _ := argvSplit(nil, v)
	out := make([]string, len(f))
	for i, w := range f {
		out[i] = string(w)
	}
	return out
}
