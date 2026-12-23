package webserver

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestOracleCases writes the differential's cases (oracle_test.go) to the
// directory ERRATA_WEBSERVER_ORACLE_CASES names, for testdata/oracle/run.sh
// and testdata/oracle/caddy.go to answer. ERRATA_WEBSERVER_ORACLE_SEED
// seeds them (1 when unset) and ERRATA_WEBSERVER_ORACLE_SCALE multiplies
// the count of each kind (1 when unset), so the weekly pass asks the
// servers about cases the committed corpus does not hold.
func TestOracleCases(t *testing.T) {
	out := os.Getenv("ERRATA_WEBSERVER_ORACLE_CASES")
	if out == "" {
		t.Skip("ERRATA_WEBSERVER_ORACLE_CASES names no directory to write the cases to")
	}
	seed := envInt(t, "ERRATA_WEBSERVER_ORACLE_SEED", 1)
	scale := envInt(t, "ERRATA_WEBSERVER_ORACLE_SCALE", 1)
	for _, c := range drawOracleCases(seed, scale) {
		if err := c.write(out); err != nil {
			t.Fatal(err)
		}
	}
}

// drawOracleCases is the cases of seed, scale times each kind's count.
func drawOracleCases(seed, scale int) []oracleCase {
	r := rand.New(rand.NewPCG(uint64(seed), 399))
	var out []oracleCase
	for _, k := range oracleKinds {
		for i := range k.count * scale {
			c := k.gen(r)
			c.name = fmt.Sprintf("%s/%s-%04d", k.dialect, k.kind, i)
			c.kind = k.kind
			out = append(out, c)
		}
	}
	return out
}

// TestOracleCasesReproduce holds a seed to one corpus: the weekly pass
// names its cases by the pipeline's seed, and the committed corpus by
// seed 1, which reproduce nothing if a draw follows Go's map order.
func TestOracleCasesReproduce(t *testing.T) {
	a, b := drawOracleCases(1, 1), drawOracleCases(1, 1)
	if len(a) != len(b) {
		t.Fatalf("seed 1 drew %d cases, then %d", len(a), len(b))
	}
	for i := range a {
		if a[i].caseText() != b[i].caseText() || !maps.EqualFunc(a[i].files, b[i].files, bytes.Equal) {
			t.Errorf("%s: seed 1 drew two different cases", a[i].name)
		}
	}
}

// envInt is the number the environment variable name holds, or def.
func envInt(t *testing.T, name string, def int) int {
	t.Helper()
	s := os.Getenv(name)
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q is not a positive number", name, s)
	}
	return n
}

// oracleKind is one kind of case: how many the committed corpus holds and
// how to draw one.
type oracleKind struct {
	dialect, kind string
	count         int
	gen           func(r *rand.Rand) oracleCase
}

// oracleKinds are the kinds of case, each a server's question:
//
//   - nginx/tok: include W, whose argument nginx names when it cannot open it;
//   - nginx/inc: a tree of files that include each other, whose files nginx -T
//     lists in the order it read them;
//   - haproxy/tok: .notice W, which HAProxy prints as it read it;
//   - haproxy/cond: .if blocks around .notice lines, which HAProxy prints
//     only in the branches it takes;
//   - haproxy/inh: defaults sections and proxies, whose timeouts, mode and log
//     format HAProxy warns about once each proxy has inherited them;
//   - caddy/parse: Caddyfiles with snippets, imports and environment
//     placeholders, whose blocks and tokens caddyfile.Parse returns.
var oracleKinds = []oracleKind{
	{"nginx", "tok", 200, genNginxTok},
	{"nginx", "inc", 120, genNginxInc},
	{"haproxy", "tok", 200, genHAProxyTok},
	{"haproxy", "cond", 120, genHAProxyCond},
	{"haproxy", "inh", 160, genHAProxyInh},
	{"caddy", "parse", 400, genCaddy},
}

// write writes c under dir, as run.sh reads it: case, and the server's
// files under files/.
func (c oracleCase) write(dir string) error {
	base := filepath.Join(dir, filepath.FromSlash(c.name))
	put := func(name string, data []byte) error {
		p := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	}
	if err := put("case", []byte(c.caseText())); err != nil {
		return err
	}
	for _, name := range mapKeys(c.files) {
		if err := put("files/"+name, c.files[name]); err != nil {
			return err
		}
	}
	return nil
}

// caseText is c's case file: a line for its kind, its entry, each
// includes entry and each environment variable.
func (c oracleCase) caseText() string {
	var b strings.Builder
	b.WriteString("kind " + c.kind + "\nentry " + c.entry + "\n")
	for _, p := range c.includes {
		b.WriteString("include " + p + "\n")
	}
	for _, e := range c.env {
		b.WriteString("env " + e + "\n")
	}
	return b.String()
}

// mapKeys is m's keys, sorted.
func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// pickOf is one of xs.
func pickOf[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

// ngxPieces are what a drawn nginx word is made of: plain text, quotes,
// escapes, variables, braces, ; and #, blanks and line ends. None is a
// glob character, which would make nginx's include look for files rather
// than name the one it opens.
var ngxPieces = []string{
	"a", "b", "x1", "/", ".", "-", " ", "\t", "\n", "\r\n", `"`, `'`, `\`, `\"`, `\'`, `\\`, `\n`, `\t`,
	"$", "$v", "${v}", "${", "$1", "{", "}", ";", "#", "(", ")", "a b", `"a"`, `'a b'`, "\"a\nb\"",
}

// genNginxTok draws include W after a filler that moves W across nginx's
// 4096 byte buffer now and then. The plugin reads it as pluginText gives
// it.
func genNginxTok(r *rand.Rand) oracleCase {
	var fill, w string
	switch r.IntN(10) {
	case 0:
		fill = ngxFiller(r)
		w = ngxLong(r)
	case 1:
		fill = ngxFiller(r)
		w = ngxWord(r)
	default:
		w = ngxWord(r)
	}
	tail := " " + w + ";\nevents {}\n"
	return oracleCase{dialect: "nginx", entry: "nginx.conf", files: map[string][]byte{"nginx.conf": []byte(fill + "include" + tail)}}
}

// ngxWord is a word of one to eight pieces, quoted now and then.
func ngxWord(r *rand.Rand) string {
	var b strings.Builder
	for range 1 + r.IntN(8) {
		b.WriteString(pickOf(r, ngxPieces...))
	}
	switch r.IntN(4) {
	case 0:
		return `"` + b.String() + `"`
	case 1:
		return "'" + b.String() + "'"
	}
	return b.String()
}

// ngxLong is a word of 10 to 4097 bytes, often near the buffer's size,
// bare or quoted.
func ngxLong(r *rand.Rand) string {
	n := 10 + r.IntN(4088)
	if r.IntN(2) == 0 {
		n = 4080 + r.IntN(18)
	}
	w := strings.Repeat("w", n)
	if r.IntN(3) == 0 {
		return `"` + w + `"`
	}
	return w
}

// ngxFiller is up to 8192 bytes before the include: env directives, a
// comment, blanks, or a quoted word.
func ngxFiller(r *rand.Rand) string {
	n := r.IntN(8193)
	switch r.IntN(4) {
	case 0:
		return strings.Repeat("env E;\n", n/7)
	case 1:
		return "#" + strings.Repeat("c", n) + "\n"
	case 2:
		return strings.Repeat(" ", n)
	}
	return `env "` + strings.Repeat("q", n) + "\";\n"
}

// ngxIncFiles are the files an inc case may hold, beside nginx.conf.
var ngxIncFiles = []string{
	"a.conf", "b.conf", ".dot.conf", "conf.d/1.conf", "conf.d/2.conf", "conf.d/x.conf", "conf.d/.h.conf",
	"conf.d/y.txt", "sites/a", "sites/b", "sites/.c", "sub/d/c.conf", "sub/e/c.conf",
}

// ngxIncPatterns are what an include in an inc case names: a file, a
// file through the absolute path the servers read the case at, a pattern,
// one that matches nothing, one errata does not list (? [ or a * before
// the last name), and a file that is not there.
var ngxIncPatterns = []string{
	"a.conf", "b.conf", ".dot.conf", "conf.d/1.conf", "sites/a", oracleRoot + "/b.conf", oracleRoot + "/conf.d/*.conf",
	"conf.d/*.conf", "conf.d/*", "conf.d/.*", "*.conf", ".*.conf", "sites/*", "none/*.conf",
	"conf.d/?.conf", "sub/*/c.conf", "nope.conf",
}

// genNginxInc draws a tree of files, each starting with env F<n>; and
// including some of the files after it, so no include loops.
func genNginxInc(r *rand.Rand) oracleCase {
	var names []string
	for _, f := range ngxIncFiles {
		if r.IntN(3) > 0 {
			names = append(names, f)
		}
	}
	order := append([]string{"nginx.conf"}, names...)
	r.Shuffle(len(order)-1, func(i, j int) { order[i+1], order[j+1] = order[j+1], order[i+1] })
	files := map[string][]byte{}
	used := map[string]bool{}
	for i, f := range order {
		var b strings.Builder
		fmt.Fprintf(&b, "env F%d;\n", i)
		for range r.IntN(4) {
			p := pickOf(r, ngxIncPatterns...)
			if !ngxIncAfter(p, order[i+1:], order) {
				continue
			}
			used[p] = true
			fmt.Fprintf(&b, "include %s;\nenv F%d;\n", p, i)
		}
		if i == 0 {
			b.WriteString("events {}\n")
		}
		files[f] = []byte(b.String())
	}
	return oracleCase{dialect: "nginx", entry: "nginx.conf", files: files, includes: ngxIncIncludes(names, used)}
}

// ngxIncAfter reports whether every file the pattern p may match is among
// later, so an include of it cannot loop.
func ngxIncAfter(p string, later, all []string) bool {
	rel := strings.TrimPrefix(p, oracleRoot+"/")
	for _, f := range all {
		if ok, _ := path.Match(rel, f); (ok || f == rel) && !slices.Contains(later, f) {
			return false
		}
	}
	return true
}

// ngxIncIncludes is the entry's includes: every file, and each pattern
// with a * in its last name alone that an include used, through the
// repository's path for an absolute one.
func ngxIncIncludes(names []string, used map[string]bool) []string {
	out := slices.Clone(names)
	for _, p := range mapKeys(used) {
		rel := strings.TrimPrefix(p, oracleRoot+"/")
		if p == "nope.conf" || strings.Contains(rel, "*") && !strings.ContainsAny(rel, "?[") && !strings.Contains(path.Dir(rel), "*") {
			out = append(out, rel)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// haEnv is the environment HAProxy runs a case under: X set, E empty, S
// with a blank, Z unset.
var haEnv = []string{"X=val", "E=", "S=a b"}

// haPieces are what a drawn HAProxy word is made of: plain text, quotes,
// escapes, comments, variables in each of their forms, and blanks. None is
// a line end, which would start a line HAProxy reads as a keyword.
var haPieces = []string{
	"a", "b", "1", ".", "/", "-", " ", "\t", `"`, `'`, `\`, "$", "{", "}", "#", "[*]",
	"$X", "${X}", "${X-d}", "${Z-d}", "${Z}", "$Z", "${E}", "${S}", "${S[*]}", "${X[*]}", "${", "${X", "$.", "$.X", "$.LINE", "${.FILE}",
	`\x41`, `\x4`, `\$`, `\"`, `\'`, `\\`, `\#`, `\ `, `\n`, `\r`, `\t`, `""`, "''",
}

// genHAProxyTok draws .notice W on the second line, since HAProxy refuses
// ${NAME-default} on a file's first line alone (its own bug, which the
// differential of #42 found). The plugin reads it as pluginText gives it.
func genHAProxyTok(r *rand.Rand) oracleCase {
	var b strings.Builder
	for range 1 + r.IntN(6) {
		b.WriteString(pickOf(r, haPieces...))
	}
	w := b.String()
	switch r.IntN(4) {
	case 0:
		w = `"` + w + `"`
	case 1:
		w = "'" + w + "'"
	}
	return oracleCase{dialect: "haproxy", entry: "haproxy.cfg", env: haEnv,
		files: map[string][]byte{"haproxy.cfg": []byte("global\n.notice " + w + "\n")}}
}

// haConds are the conditions a cond case writes, each with whether it
// holds under haEnv, as HAProxy's .if reads them.
var haConds = map[string]bool{
	"1": true, "0": false, "defined(X)": true, "defined(Z)": false, "!defined(X)": false, "!defined(Z)": true,
	"defined(X) && defined(Z)": false, "defined(X) || defined(Z)": true, "streq(a,a)": true, "strneq(a,a)": false,
}

// genHAProxyCond draws nested .if blocks of .notice lines, now and then
// with a branch out of place, a missing .endif or a comment. The plugin
// reads it as pluginText gives it.
func genHAProxyCond(r *rand.Rand) oracleCase {
	g := &haCondGen{r: r}
	g.block(0)
	if r.IntN(12) == 0 {
		g.lines = append(g.lines, pickOf(r, ".endif", ".else", ".elif 1", ".if 1"))
	}
	return oracleCase{dialect: "haproxy", entry: "haproxy.cfg", env: haEnv,
		files: map[string][]byte{"haproxy.cfg": []byte("global\n" + strings.Join(g.lines, "\n") + "\n")}}
}

// haCondGen writes a cond case's lines, numbering its notices.
type haCondGen struct {
	r       *rand.Rand
	lines   []string
	notices int
}

// block writes one to four items at nesting depth: a notice, or a .if
// block one deeper.
func (g *haCondGen) block(depth int) {
	for range 1 + g.r.IntN(4) {
		if depth < 3 && g.r.IntN(3) == 0 {
			g.cond(depth + 1)
			continue
		}
		g.notices++
		g.lines = append(g.lines, ".notice "+strconv.Itoa(g.notices))
	}
}

// cond writes a .if block: a .if, any .elif, maybe an .else, and .endif.
func (g *haCondGen) cond(depth int) {
	g.lines = append(g.lines, ".if "+g.condition())
	g.block(depth)
	for range g.r.IntN(3) {
		g.lines = append(g.lines, ".elif "+g.condition())
		g.block(depth)
	}
	if g.r.IntN(2) == 0 {
		g.lines = append(g.lines, ".else")
		g.block(depth)
	}
	g.lines = append(g.lines, ".endif")
}

// condition is one of haConds, with a comment now and then.
func (g *haCondGen) condition() string {
	c := pickOf(g.r, mapKeys(haConds)...)
	if g.r.IntN(6) == 0 {
		c += " # c"
	}
	return c
}

// genHAProxyInh draws defaults sections and proxies that set timeouts, a
// mode and a log format, some through from, now and then a defaults
// section under .if or a line HAProxy refuses.
func genHAProxyInh(r *rand.Rand) oracleCase {
	var b strings.Builder
	var defaults []string
	port := 8000
	for i := range 2 + r.IntN(5) {
		if i == 0 || r.IntN(3) == 0 {
			name := ""
			if r.IntN(3) > 0 {
				name = fmt.Sprintf("d%d", i)
			}
			line := "defaults"
			if name != "" {
				line += " " + name
			}
			if len(defaults) > 0 && r.IntN(3) == 0 {
				line += " from " + pickOf(r, defaults...)
			}
			guard := r.IntN(15) == 0
			if guard {
				b.WriteString(".if 1\n")
			}
			b.WriteString(line + "\n")
			haSettings(r, &b)
			if guard {
				b.WriteString(".endif\n")
			}
			if name != "" {
				defaults = append(defaults, name)
			}
			continue
		}
		kind := pickOf(r, "frontend", "backend", "listen")
		line := fmt.Sprintf("%s %c%d", kind, kind[0], i)
		if len(defaults) > 0 && r.IntN(3) == 0 {
			line += " from " + pickOf(r, defaults...)
		}
		b.WriteString(line + "\n")
		if kind != "backend" {
			port++
			fmt.Fprintf(&b, "  bind :%d\n", port)
		}
		if kind != "frontend" {
			b.WriteString("  server s 127.0.0.1:80\n")
		}
		haSettings(r, &b)
	}
	return oracleCase{dialect: "haproxy", entry: "haproxy.cfg", files: map[string][]byte{"haproxy.cfg": []byte(b.String())}}
}

// haSettingLines are what a section of an inh case sets.
var haSettingLines = []string{
	"mode http", "mode tcp", "timeout client 1s", "timeout connect 1s", "timeout server 1s",
	"timeout client 0", "timeout server 0", "option httplog", "option tcplog", "option httpslog",
	`log-format "%ci"`,
}

// haSettings writes up to four lines of haSettingLines, and now and then
// a no option httplog, which HAProxy refuses.
func haSettings(r *rand.Rand, b *strings.Builder) {
	for range r.IntN(5) {
		b.WriteString("  " + pickOf(r, haSettingLines...) + "\n")
	}
	if r.IntN(25) == 0 {
		b.WriteString("  no option httplog\n")
	}
}

// caddyEnv is the environment Caddy parses a case under: E1 empty, E2 and
// E3 set, E4 unset.
var caddyEnv = []string{"E1=", "E2=v", "E3=8080"}

// caddyWords are the plain words a drawn Caddyfile's directives and
// arguments are made of: names, placeholders of each kind, escapes, and
// what may open a heredoc or a comment.
var caddyWords = []string{
	"a", "b", "foo", "bar", "x.com", ":80", "/p", "*", "@m", "{host}", "{http.request.uri}",
	"{args[0]}", "{args[1]}", "{args[0:]}", "{args[:1]}", "{args[1:2]}", "{args.0}", "{args[5]}",
	"{$E1}", "{$E2}", "{$E3}", "{$E4:d}", "{$E4}", "x{$E1}y", "{$E2}:{$E3}",
	`\{`, `\}`, `\"`, `a\ b`, "<<", "#c", "a#b", "{}",
}

// caddyFiles are the files a parse case may import, beside the Caddyfile.
var caddyFiles = []string{"sub/a.caddy", "sub/b.caddy", "sub/.h.caddy", "snips.caddy", "sites/x"}

// genCaddy draws a Caddyfile and the files it imports, then now and then
// throws a few braces, quotes, line ends or blanks in, or takes a byte
// out, so the parse breaks in the ways a hand edit breaks it.
func genCaddy(r *rand.Rand) oracleCase {
	g := &caddyGen{r: r}
	files := map[string][]byte{}
	for _, f := range caddyFiles {
		if r.IntN(5) > 0 {
			files[f] = []byte(g.importedFile(f))
		}
	}
	files["Caddyfile"] = []byte(g.caddyfile())
	// In the order of the names, so a seed draws the same noise into the
	// same file on every run (the review of #399, finding 4).
	for _, name := range mapKeys(files) {
		if r.IntN(5) == 0 {
			files[name] = []byte(caddyNoise(r, string(files[name])))
		}
	}
	includes := mapKeys(files)
	includes = slices.DeleteFunc(includes, func(s string) bool { return s == "Caddyfile" })
	includes = append(includes, "sub/*", "sub/*.caddy", "missing.caddy")
	slices.Sort(includes)
	return oracleCase{dialect: "caddy", entry: "Caddyfile", files: files, includes: includes, env: caddyEnv}
}

// caddyGen draws Caddyfiles.
type caddyGen struct {
	r        *rand.Rand
	snippets []string
}

// caddyfile is a whole Caddyfile: maybe a global options block, then
// snippets, named routes, site blocks and imports, or one site without
// braces.
func (g *caddyGen) caddyfile() string {
	var b strings.Builder
	if g.r.IntN(10) == 0 {
		b.WriteString(pickOf(g.r, "x.com", ":80", "{$E2}.com") + "\n")
		g.directives(&b, 1, "")
		return b.String()
	}
	if g.r.IntN(4) == 0 {
		b.WriteString("{\n")
		g.directives(&b, 1, "\t")
		b.WriteString("}\n")
	}
	for range 1 + g.r.IntN(4) {
		switch g.r.IntN(6) {
		case 0:
			name := fmt.Sprintf("s%d", len(g.snippets))
			g.snippets = append(g.snippets, name)
			b.WriteString("(" + name + ") {\n")
			g.directives(&b, 1, "\t")
			if g.r.IntN(3) == 0 {
				b.WriteString("\t{block}\n")
			}
			b.WriteString("}\n")
		case 1:
			b.WriteString("&(r" + strconv.Itoa(g.r.IntN(3)) + ")" + pickOf(g.r, " {\n", "\n{\n"))
			g.directives(&b, 1, "\t")
			b.WriteString("}\n")
		case 2:
			b.WriteString("import " + pickOf(g.r, "sub/*", "sub/*.caddy", "sites/x", "snips.caddy", oracleRoot+"/sites/x", "sub/*", "sites/x", "missing.caddy") + "\n")
		default:
			b.WriteString(g.addresses() + " {\n")
			g.directives(&b, 1, "\t")
			b.WriteString("}\n")
		}
	}
	return b.String()
}

// importedFile is a file to import: snippets, site blocks, or directives
// for a site to import.
func (g *caddyGen) importedFile(name string) string {
	var b strings.Builder
	switch {
	case name == "snips.caddy":
		for i := range 1 + g.r.IntN(2) {
			fmt.Fprintf(&b, "(f%d) {\n", i)
			g.directives(&b, 1, "\t")
			b.WriteString("}\n")
		}
	case strings.HasPrefix(name, "sites/"):
		b.WriteString(g.addresses() + " {\n")
		g.directives(&b, 1, "\t")
		b.WriteString("}\n")
	default:
		g.directives(&b, 1, "")
	}
	return b.String()
}

// addresses is a site block's addresses, one or two.
func (g *caddyGen) addresses() string {
	addr := []string{"x.com", "a.com", ":8080", "http://b.com", "*.c.com", "{$E2}.com", "localhost:{$E3}"}
	if g.r.IntN(3) == 0 {
		return pickOf(g.r, addr...) + pickOf(g.r, " ", ", ") + pickOf(g.r, addr...)
	}
	return pickOf(g.r, addr...)
}

// directives writes one to four directive lines at depth, each indented
// by indent: a directive with arguments and maybe a block, an import of a
// snippet or a file, or a line continued with a backslash.
func (g *caddyGen) directives(b *strings.Builder, depth int, indent string) {
	for range 1 + g.r.IntN(4) {
		b.WriteString(indent)
		if g.r.IntN(5) == 0 {
			g.importLine(b)
			continue
		}
		b.WriteString(g.word())
		for range g.r.IntN(4) {
			if g.r.IntN(12) == 0 {
				b.WriteString(" \\\n" + indent)
			}
			b.WriteString(" " + g.arg())
		}
		if depth < 3 && g.r.IntN(4) == 0 {
			b.WriteString(" {\n")
			g.directives(b, depth+1, indent+"\t")
			b.WriteString(indent + "}")
		}
		b.WriteString("\n")
	}
}

// importLine writes an import of a snippet, with arguments, or of a file.
func (g *caddyGen) importLine(b *strings.Builder) {
	if len(g.snippets) > 0 && g.r.IntN(3) > 0 {
		b.WriteString("import " + pickOf(g.r, g.snippets...))
		for range g.r.IntN(4) {
			b.WriteString(" " + g.arg())
		}
		if g.r.IntN(6) == 0 {
			b.WriteString(" {\n\t\tz 1\n\t}")
		}
		b.WriteString("\n")
		return
	}
	name := pickOf(g.r, "sub/a.caddy", "sub/*", oracleRoot+"/sub/b.caddy")
	if g.r.IntN(8) == 0 {
		name = pickOf(g.r, "f0", "missing.caddy")
	}
	b.WriteString("import " + name + "\n")
}

// word is a directive's name or a plain argument.
func (g *caddyGen) word() string { return pickOf(g.r, caddyWords...) }

// arg is an argument: a plain word, a quoted or backquoted one, or a
// heredoc.
func (g *caddyGen) arg() string {
	switch g.r.IntN(8) {
	case 0:
		return `"` + g.word() + pickOf(g.r, "", " ", "\n", `\"`, "{$E1}") + g.word() + `"`
	case 1:
		return "`" + g.word() + pickOf(g.r, "", " ", `"`, "\n") + "`"
	case 2:
		return "<<EOF\n" + pickOf(g.r, "\ttext\n\tEOF", "a b\nEOF", "{$E2}\nEOF", "\ttext\n\tEOF", "a b\nEOF", "x\n  EOF")
	}
	return g.word()
}

// caddyNoise inserts one to three of a brace, a quote, a line end, a
// blank or a backslash into text, or takes a byte out.
func caddyNoise(r *rand.Rand, text string) string {
	for range 1 + r.IntN(2) {
		if text == "" {
			break
		}
		i := r.IntN(len(text))
		if r.IntN(4) == 0 {
			text = text[:i] + text[i+1:]
			continue
		}
		text = text[:i] + pickOf(r, "{", "}", `"`, "`", "\n", " ", `\`, "#", "<<EOF\n") + text[i:]
	}
	return text
}
