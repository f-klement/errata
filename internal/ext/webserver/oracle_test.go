package webserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The differential against the servers themselves (#399). Each case is a
// generated configuration (oraclegen_test.go) with what the server made of
// it: nginx 1.29 and HAProxy 3.3 from their official images, through
// testdata/oracle/run.sh, and Caddy 2.11 from caddyfile.Parse at the
// version of its official image, through testdata/oracle/caddy.go, with
// caddy adapt from the image beside it. TestOracle holds what the plugin
// reads to what the server read:
//
//   - the plugin reads and the server reads the same: agree;
//   - both refuse: refused;
//   - the plugin refuses, or leaves a block unread, where the server reads:
//     alone, the plugin's unknown, which fails a run and is never a wrong
//     value (ADR 0001);
//   - a difference oracleDeliberate lists: deliberate, with its reason;
//   - anything else: differ, which fails the test.
//
// testdata/oracle.txtar is a corpus the servers answered, whose tally
// oracleTally pins. The weekly pass (ci/README.md, The weekly pass) asks the
// servers again about a corpus of its own seed, ten times the size, and
// gives it here through ERRATA_WEBSERVER_ORACLE; there a plugin's refusal
// alone may be at most oracleAloneShare of a kind's cases. To write the
// corpus again from a directory the servers answered:
//
//	ERRATA_WEBSERVER_ORACLE=<dir> ERRATA_WEBSERVER_ORACLE_WRITE=1 go test -run 'TestOracle$' ./internal/ext/webserver
//
// testdata/oracle/run.sh says how a directory is answered.

const (
	oracleCorpus = "testdata/oracle.txtar"
	// oracleRoot is where the servers read each case's files, so an
	// absolute include or import names a path the case knows.
	oracleRoot = "/tmp/webserver-oracle"
)

// oracleAloneShare is the most of a kind's cases a fresh corpus may see the
// plugin refuse alone, in percent: about twice the share of the committed
// corpus, whose refusals alone are unknowns the plugin documents.
// nginx/inc: a pattern with ? or [ or a * before its last name (8 %);
// haproxy/inh: a defaults section under .if (9 %); caddy/parse: an escaped
// brace in an imported token, a pattern import errata was not sent, a
// placeholder with a blank, a {} that starts a line, a placeholder that
// starts a token before a quote (6 %); haproxy/tok: an
// empty quoted word at a line's end, which HAProxy drops (1 %).
var oracleAloneShare = map[string]int{
	"nginx/tok": 2, "nginx/inc": 20, "haproxy/tok": 5, "haproxy/cond": 2, "haproxy/inh": 20, "caddy/parse": 12,
}

// oracleCase is one case: its name (dialect/kind-n), dialect and kind, the
// entry's name, the entry's includes, the environment the server ran
// under, the server's files, and the server's answer. adapt is caddy
// adapt's, for a Caddy case, and want the verdict a fixed case must get.
type oracleCase struct {
	name, dialect, kind, entry, want string
	includes, env                    []string
	files                            map[string][]byte
	answer, adapt                    string
}

// oracleDeliberate are the differences the plugin makes on purpose, by the
// key a comparison gives them, each with its reason.
var oracleDeliberate = map[string]string{
	"caddy-route-line": "a named route whose { stands on a line after its name: Caddy gives the name the {'s line, " +
		"the plugin the name's own, where the file writes it (the review of #42, rank 1)",
	"caddy-held-line": "a token after a line end Caddy reads as escaped, by a \\ before it or a \\ in a comment on its line, " +
		"which holds Caddy's line count back to the next line end it does not: the plugin gives the line the file " +
		"writes the token on, as errata counts lines",
	"caddy-arg-line": "a token an import's argument gives in place of a snippet's placeholder that is the whole token: " +
		"Caddy gives it the placeholder's line, the plugin the import's, where the file writes the value (docs/reference.md, Caddyfile)",
}

// oracleTally is the verdicts over testdata/oracle.txtar, by dialect/kind.
var oracleTally = map[string]map[string]int{
	"caddy/parse":  {"agree": 44, "alone": 23, "deliberate": 23, "refused": 310},
	"haproxy/cond": {"agree": 115, "refused": 5},
	"haproxy/inh":  {"agree": 109, "alone": 14, "refused": 37},
	"haproxy/tok":  {"agree": 152, "alone": 1, "refused": 47},
	"nginx/inc":    {"agree": 57, "alone": 9, "refused": 54},
	"nginx/tok":    {"agree": 96, "refused": 104},
}

func TestOracle(t *testing.T) {
	dir := os.Getenv("ERRATA_WEBSERVER_ORACLE")
	var files map[string][]byte
	if dir == "" {
		files = readOracleTxtar(t, oracleCorpus)
	} else {
		files = readOracleDir(t, dir)
	}
	cases := oracleCases(t, files)
	if len(cases) == 0 {
		t.Fatal("the corpus holds no case")
	}
	tally := map[string]map[string]int{}
	for _, c := range cases {
		verdict, why := judge(c)
		k := c.dialect + "/" + c.kind
		if tally[k] == nil {
			tally[k] = map[string]int{}
		}
		tally[k][verdict]++
		switch {
		case verdict == "differ":
			t.Errorf("%s: %s", c.name, why)
		case testing.Verbose() && verdict != "agree" && verdict != "refused":
			t.Logf("%s: %s: %s", c.name, verdict, why)
		}
	}
	t.Logf("tally: %v", tally)
	if dir == "" {
		if fmt.Sprint(tally) != fmt.Sprint(oracleTally) {
			t.Errorf("the tally over %s is\n%v\nwant\n%v", oracleCorpus, tally, oracleTally)
		}
		return
	}
	for k, v := range tally {
		n := 0
		for _, c := range v {
			n += c
		}
		if v["alone"]*100 > n*oracleAloneShare[k] {
			t.Errorf("%s: the plugin refused %d of %d cases alone, more than %d %%", k, v["alone"], n, oracleAloneShare[k])
		}
	}
	if os.Getenv("ERRATA_WEBSERVER_ORACLE_WRITE") != "" && !t.Failed() {
		writeOracleTxtar(t, oracleCorpus, files)
	}
}

// oracleFixed is the fixed cases: forms a seed seldom draws, with the
// answers the servers gave in their pods (testdata/oracle/run.sh, and
// caddy.go for Caddy), each with the verdict it must get. #476 found an
// include of a path the server opens as written, such as include /;,
// include a.conf/; or import /etc/caddy/a.caddy/, which the plugin cleaned
// to a file the server never opens.
const oracleFixed = "testdata/oracle-fixed.txtar"

// TestOracleFixed holds each fixed case to its verdict. Planted breaks:
// ngxOpenRE without crit, which judged the 16 tok cases differ;
// judgeNginxInc without path.Clean, which judged inc-476-0005 differ;
// keepsWritten nginx alone, which read parse-476-0000; dirEnd without its
// Caddy case, which left parse-476-0004 unknown; dirEnd without its
// malformed pattern case, which read parse-476-0009; judgeNginxInc
// cleaning without the root, which judged inc-476-0014 differ.
// inc-476-0012 and 0013 are alone whether the plugin refuses them or, as
// it does, leaves them unknown; TestNginxIncludePatternOfDirectories
// holds which.
func TestOracleFixed(t *testing.T) {
	cases := oracleCases(t, readOracleTxtar(t, oracleFixed))
	if len(cases) != 41 {
		t.Fatalf("%s holds %d cases, want 41", oracleFixed, len(cases))
	}
	for _, c := range cases {
		if verdict, why := judge(c); verdict != c.want {
			t.Errorf("%s: %s, want %s: %s", c.name, verdict, c.want, why)
		}
	}
}

// readOracleTxtar is the files of the corpus at name.
func readOracleTxtar(t *testing.T, name string) map[string][]byte {
	t.Helper()
	a, err := txtar.ParseFile(name)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range a.Files {
		out[f.Name] = f.Data
	}
	return out
}

// readOracleDir is the files under dir, by their names under it.
func readOracleDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		data, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// writeOracleTxtar writes files to name, but a case's whose files txtar
// cannot hold apart: one with a line txtar reads as a file's name, or that
// does not end with a line end, which txtar would add.
func writeOracleTxtar(t *testing.T, name string, files map[string][]byte) {
	t.Helper()
	skip := map[string]bool{}
	for n, data := range files {
		if bytes.Contains(append([]byte("\n"), data...), []byte("\n-- ")) || len(data) > 0 && data[len(data)-1] != '\n' {
			skip[caseOf(n)] = true
		}
	}
	a := &txtar.Archive{Comment: []byte("The webserver plugin's differential corpus; oracle_test.go says what it holds and how to write it.\n")}
	for _, n := range mapKeys(files) {
		if !skip[caseOf(n)] && strings.Count(n, "/") >= 2 {
			a.Files = append(a.Files, txtar.File{Name: n, Data: files[n]})
		}
	}
	if err := os.WriteFile(name, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s, leaving out %d cases txtar cannot hold", name, len(skip))
}

// caseOf is the case a file's name is under: its first two names.
func caseOf(name string) string {
	parts := strings.SplitN(name, "/", 3)
	if len(parts) < 3 {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// oracleCases groups files into cases, in the order of their names; a case
// without an answer is left out, since its server did not get to it.
func oracleCases(t *testing.T, files map[string][]byte) []oracleCase {
	t.Helper()
	byName := map[string]*oracleCase{}
	for _, n := range mapKeys(files) {
		name := caseOf(n)
		if name == "" {
			continue
		}
		c := byName[name]
		if c == nil {
			c = &oracleCase{name: name, dialect: strings.SplitN(name, "/", 2)[0], files: map[string][]byte{}}
			byName[name] = c
		}
		rest := strings.TrimPrefix(n, name+"/")
		data := files[n]
		switch {
		case rest == "case":
			c.readCase(string(data))
		case rest == "answer":
			c.answer = string(data)
		case rest == "adapt":
			c.adapt = string(data)
		case strings.HasPrefix(rest, "files/"):
			c.files[strings.TrimPrefix(rest, "files/")] = data
		}
	}
	var out []oracleCase
	for _, n := range mapKeys(byName) {
		if c := byName[n]; c.answer != "" {
			out = append(out, *c)
		}
	}
	return out
}

// readCase reads c's case file.
func (c *oracleCase) readCase(text string) {
	for line := range strings.Lines(text) {
		k, v, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		switch k {
		case "kind":
			c.kind = v
		case "entry":
			c.entry = v
		case "include":
			c.includes = append(c.includes, v)
		case "env":
			c.env = append(c.env, v)
		case "want":
			c.want = v
		}
	}
}

// judge is c's verdict and why.
func judge(c oracleCase) (string, string) {
	switch c.dialect + "/" + c.kind {
	case "nginx/tok":
		return judgeNginxTok(c)
	case "nginx/inc":
		return judgeNginxInc(c)
	case "haproxy/tok":
		return judgeHAProxyTok(c)
	case "haproxy/cond":
		return judgeHAProxyCond(c)
	case "haproxy/inh":
		return judgeHAProxyInh(c)
	case "caddy/parse":
		return judgeCaddy(c)
	}
	return "differ", "no comparison for the kind " + c.dialect + "/" + c.kind
}

// specJSON is the spec an entry of c's dialect writes, reading path, with
// its includes and the mount of oracleRoot for nginx and Caddy.
func (c oracleCase) specJSON(p string) string {
	if c.dialect == "haproxy" {
		return specOf(c.dialect, p, nil)
	}
	return specOf(c.dialect, p, c.includes, oracleRoot, ".")
}

// sent is c's files as errata sends them, the entry first, as the plugin
// reads it (pluginText).
func (c oracleCase) sent() []wire.File {
	out := []wire.File{accepttest.File(c.entry, c.pluginText(string(c.files[c.entry])))}
	for _, n := range mapKeys(c.files) {
		if n != c.entry {
			out = append(out, wire.File{Path: n, Data: c.files[n]})
		}
	}
	return out
}

// pluginText is the entry's text the plugin reads for a case whose server
// prints what it read of one line: the line's directive renamed to one of
// the same length with no meaning to the plugin, includx for nginx's
// include, whose argument the plugin then reads without looking for a
// file, and xnotice for HAProxy's .notice, a keyword line of the global
// section that carries its conditions. text is the server's.
func (c oracleCase) pluginText(text string) string {
	switch c.dialect + "/" + c.kind {
	case "nginx/tok":
		if i := strings.LastIndex(text, "include "); i >= 0 {
			return text[:i] + "includx " + text[i+len("include "):]
		}
	case "haproxy/tok", "haproxy/cond":
		return strings.ReplaceAll(text, "\n.notice ", "\nxnotice ")
	}
	return text
}

// tree is c's files as the plugin reads them.
func (c oracleCase) tree() (*tree, error) {
	s, err := parseSpec(json.RawMessage(c.specJSON("a")))
	if err != nil {
		return nil, err
	}
	return s.read(c.sent())
}

// unread is why a directive under n is unread, or "".
func unread(n *node) string {
	if n.unread != "" {
		return n.unread
	}
	for _, k := range n.block {
		if u := unread(k); u != "" {
			return u
		}
	}
	return ""
}

// ngxOpenRE is the include nginx could not open or read, by the path it
// made of the argument, and ... when nginx cut the message short (its
// NGX_MAX_ERROR_STR), the path then the part of it that fit. nginx logs a
// failed open at emerg with the include's file and line, and a failed
// read, of a directory it opened, at crit with neither (#476).
var ngxOpenRE = regexp.MustCompile(`(?s)nginx: \[(?:emerg|crit)\] (?:open|pread)\(\) "(.*?)(" failed|\.\.\.) \(\d+: [^)]*\)(?: in ` + regexp.QuoteMeta(oracleRoot) + `/nginx\.conf:\d+)?\n`)

// judgeNginxTok compares the argument of include W, the path nginx opens,
// with the plugin's reading of includx W.
func judgeNginxTok(c oracleCase) (string, string) {
	m := ngxOpenRE.FindStringSubmatch(c.answer)
	read := m != nil || strings.Contains(c.answer, "test is successful")
	t, err := c.tree()
	if err != nil {
		if read {
			return "alone", clip(err.Error())
		}
		return "refused", ""
	}
	var first *node
	for _, n := range t.top.block {
		if n.name.text != "env" {
			first = n
			break
		}
	}
	one := first != nil && first.name.text == "includx" && len(first.args) == 1 && !first.hasBlock
	switch {
	case one && m != nil:
		got := first.args[0].text
		if !strings.HasPrefix(got, "/") {
			got = oracleRoot + "/" + got
		}
		if m[2] == "..." && !strings.HasPrefix(got, m[1]) || m[2] != "..." && got != m[1] {
			return "differ", fmt.Sprintf("nginx opens %q, the plugin reads %q", clip(m[1]), clip(first.args[0].text))
		}
		return "agree", ""
	case one && read:
		return "agree", ""
	case one:
		return "differ", fmt.Sprintf("the plugin reads one argument %q, nginx refuses: %s", first.args[0].text, firstLine(c.answer))
	case read:
		return "differ", "nginx reads the include, the plugin reads " + describeNode(first)
	}
	return "refused", ""
}

// clip is s for a message, its first 120 bytes.
func clip(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

// describeNode is n for a message.
func describeNode(n *node) string {
	if n == nil {
		return "no directive"
	}
	var args []string
	for _, a := range n.args {
		args = append(args, clip(a.text))
	}
	return fmt.Sprintf("%q with %q, block %v", n.name.text, args, n.hasBlock)
}

// firstLine is the first line of s that names an error, or its first line.
func firstLine(s string) string {
	for line := range strings.Lines(s) {
		if strings.Contains(line, "[emerg]") || strings.Contains(line, "[ALERT]") {
			return strings.TrimSpace(line)
		}
	}
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// ngxDumpRE is a file nginx -T lists.
var ngxDumpRE = regexp.MustCompile(`(?m)^# configuration file ` + regexp.QuoteMeta(oracleRoot) + `/(.*):$`)

// judgeNginxInc compares the files nginx -T lists, in the order it read
// them, with the files of the env directives the plugin reads, in the order
// of their first, which each file writes before anything else.
func judgeNginxInc(c oracleCase) (string, string) {
	read := strings.Contains(c.answer, "test is successful")
	t, err := c.tree()
	if err == nil {
		if u := unread(t.top); u != "" {
			err = fmt.Errorf("%s", u)
		}
	}
	switch {
	case err != nil && read:
		return "alone", clip(err.Error())
	case err != nil:
		return "refused", ""
	case !read:
		return "differ", "the plugin reads the files, nginx refuses: " + firstLine(c.answer)
	}
	var want []string
	for _, m := range ngxDumpRE.FindAllStringSubmatch(c.answer, -1) {
		// nginx names a file by the path it opened, such as sub/../a.conf
		// or ../webserver-oracle/a.conf, and the plugin by the path it
		// cleans to under the root.
		want = append(want, strings.TrimPrefix(path.Join(oracleRoot, m[1]), oracleRoot+"/"))
	}
	var got []string
	var walk func(n *node)
	walk = func(n *node) {
		for _, k := range n.block {
			if k.name.text == "env" && !slices.Contains(got, k.name.file) {
				got = append(got, k.name.file)
			}
			walk(k)
		}
	}
	walk(t.top)
	if !slices.Equal(got, want) {
		return "differ", fmt.Sprintf("nginx reads %q, the plugin %q", want, got)
	}
	return "agree", ""
}

// haNoticeRE is what HAProxy prints for .notice on the second line.
// The word may hold a line end, which \n writes.
var haNoticeRE = regexp.MustCompile(`(?s)parsing \[` + regexp.QuoteMeta(oracleRoot) + `/haproxy\.cfg:2\]: '(.*)'\.\n`)

// judgeHAProxyTok compares the word HAProxy prints for .notice W, ” for
// none, or its refusal of more words than one, with the plugin's reading
// of xnotice W.
// A word that is not literal is held to its count alone.
func judgeHAProxyTok(c oracleCase) (string, string) {
	m := haNoticeRE.FindStringSubmatch(c.answer)
	alert := strings.Contains(c.answer, "[ALERT]")
	t, err := c.tree()
	if err != nil {
		if !alert {
			return "alone", clip(err.Error())
		}
		return "refused", ""
	}
	x := t.top.block[0].block[0]
	spread := slices.ContainsFunc(x.args, func(a token) bool { return a.spread })
	switch {
	case spread && (m != nil || strings.Contains(c.answer, "Unexpected argument")):
		return "agree", ""
	case len(x.args) == 1 && m != nil:
		if x.args[0].literal && x.args[0].text != m[1] {
			return "differ", fmt.Sprintf("HAProxy reads %q, the plugin %q", m[1], x.args[0].text)
		}
		return "agree", ""
	case len(x.args) > 1 && strings.Contains(c.answer, "Unexpected argument"):
		return "agree", ""
	case len(x.args) == 0 && m != nil && m[1] == "":
		return "agree", ""
	}
	return "differ", fmt.Sprintf("the plugin reads %s, HAProxy: %s", describeNode(x), firstLine(c.answer))
}

// haNoticesRE is a notice HAProxy prints for a cond case.
var haNoticesRE = regexp.MustCompile(`(?m)parsing \[` + regexp.QuoteMeta(oracleRoot) + `/haproxy\.cfg:\d+\]: '(\d+)'\.$`)

// judgeHAProxyCond compares the notices HAProxy prints with those whose
// xnotice the plugin reads under conditions that hold, as haConds says.
func judgeHAProxyCond(c oracleCase) (string, string) {
	alert := strings.Contains(c.answer, "[ALERT]")
	t, err := c.tree()
	switch {
	case err != nil && !alert:
		return "alone", clip(err.Error())
	case err != nil:
		return "refused", ""
	case alert:
		return "differ", "the plugin reads the file, HAProxy refuses: " + firstLine(c.answer)
	}
	var want []string
	for _, m := range haNoticesRE.FindAllStringSubmatch(c.answer, -1) {
		want = append(want, m[1])
	}
	var got []string
	for _, x := range t.top.block[0].block {
		on, err := haHolds(x.conds)
		if err != nil {
			return "differ", err.Error()
		}
		if on {
			got = append(got, x.args[0].text)
		}
	}
	if !slices.Equal(got, want) {
		return "differ", fmt.Sprintf("HAProxy prints %q, the plugin reads %q under conditions that hold", want, got)
	}
	return "agree", ""
}

// haBranchRE splits a condition the plugin gives into its branches.
var haBranchRE = regexp.MustCompile(`^\.(if|elif) (.*)$|^\.else$`)

// haHolds reports whether a line under conds, each the branches of an open
// .if block as the plugin gives them, is one HAProxy reads.
func haHolds(conds []string) (bool, error) {
	for _, c := range conds {
		var branches []string
		for _, f := range strings.Split(c, " .") {
			if len(branches) > 0 {
				f = "." + f
			}
			branches = append(branches, f)
		}
		for i, b := range branches {
			m := haBranchRE.FindStringSubmatch(b)
			if m == nil {
				return false, fmt.Errorf("the plugin gives the branch %q, which is none of .if, .elif and .else", b)
			}
			holds, ok := true, true
			if m[1] != "" {
				holds, ok = haConds[m[2]]
			}
			if !ok {
				return false, fmt.Errorf("the plugin gives the condition %q, which haConds does not hold", m[2])
			}
			if i < len(branches)-1 && holds || i == len(branches)-1 && !holds {
				return false, nil
			}
		}
	}
	return true, nil
}

// haWarnRE is a warning HAProxy gives about what a proxy inherited: its
// kind, the proxy, and the option for 'not usable'.
var haWarnRE = regexp.MustCompile(`(missing timeouts|log format ignored) for (?:frontend|backend|proxy) '([^']*)'|'option (\S+)' not usable with (?:frontend|backend|proxy) '([^']*)'`)

// judgeHAProxyInh compares the warnings HAProxy gives about each proxy's
// timeouts, mode and log format with those the plugin's values for them
// predict.
func judgeHAProxyInh(c oracleCase) (string, string) {
	alert := strings.Contains(c.answer, "[ALERT]")
	t, err := c.tree()
	switch {
	case err != nil && !alert:
		return "alone", clip(err.Error())
	case err != nil:
		return "refused", ""
	case alert:
		return "differ", "the plugin reads the file, HAProxy refuses: " + firstLine(c.answer)
	}
	want := map[string]bool{}
	for _, m := range haWarnRE.FindAllStringSubmatch(c.answer, -1) {
		if m[1] != "" {
			want[m[1]+" "+m[2]] = true
		} else {
			want["not usable "+m[3]+" "+m[4]] = true
		}
	}
	got := map[string]bool{}
	var unknown []string
	for _, sec := range t.top.block {
		kind := sec.name.text
		if kind != "frontend" && kind != "backend" && kind != "listen" {
			continue
		}
		name := sec.args[0].text
		w, err := haPredict(t, kind, name)
		if err != nil {
			unknown = append(unknown, err.Error())
			for k := range want {
				if strings.HasSuffix(k, " "+name) {
					delete(want, k)
				}
			}
			continue
		}
		for _, k := range w {
			got[k] = true
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		return "differ", fmt.Sprintf("HAProxy warns %v, the plugin's values predict %v", mapKeys(want), mapKeys(got))
	}
	if len(unknown) > 0 {
		return "alone", strings.Join(unknown, "; ")
	}
	return "agree", ""
}

// haPredict is the warnings HAProxy gives a proxy of kind and name whose
// settings are the plugin's values for them in t (cfgparse.c's
// check_config_validity of 3.3.20): missing timeouts when one it needs is
// not set or 0, and of the log format, the last line of its family that
// the plugin returns: not usable when it is httplog or httpslog and the
// mode is not http, and for a frontend or a listen, ignored, since no case
// writes a log line.
func haPredict(t *tree, kind, name string) ([]string, error) {
	var failed error
	val := func(p string) []wire.Value {
		sel, err := parsePath(fmt.Sprintf("%s('%s')%s", kind, name, p))
		if err == nil {
			var vs []wire.Value
			if vs, err = t.selectValues(sel); err == nil {
				return vs
			}
		}
		if failed == nil {
			failed = fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	set := func(timeout string) bool {
		v := val(".timeout('" + timeout + "')[1]")
		return len(v) > 0 && *v[len(v)-1].Text != "0"
	}
	client, connect, server := set("client"), set("connect"), set("server")
	mode := val(".mode[0]")
	last, format := 0, ""
	for _, v := range val(".option[*]") {
		if t := *v.Text; (t == "httplog" || t == "httpslog" || t == "tcplog") && v.Line > last {
			last, format = v.Line, t
		}
	}
	for _, v := range val("['log-format'][0]") {
		if v.Line > last {
			last, format = v.Line, "log-format"
		}
	}
	if failed != nil {
		return nil, failed
	}
	fe, be := kind != "backend", kind != "frontend"
	var out []string
	if fe && !client || be && (!connect || !server) {
		out = append(out, "missing timeouts "+name)
	}
	if (format == "httplog" || format == "httpslog") && (len(mode) == 0 || *mode[len(mode)-1].Text != "http") {
		out = append(out, "not usable "+format+" "+name)
	}
	if fe && format != "" {
		out = append(out, "log format ignored "+name)
	}
	return out, nil
}

// caddyAnswer is what testdata/oracle/caddy.go writes for a case: Parse's
// error, or its server blocks.
type caddyAnswer struct {
	Error  string `json:"error,omitempty"`
	Blocks []struct {
		Keys     []caddyTok   `json:"keys"`
		Segments [][]caddyTok `json:"segments"`
		Named    bool         `json:"named,omitempty"`
	} `json:"blocks"`
}

// caddyTok is a token as Caddy's Parse gives it, its file under oracleRoot.
type caddyTok struct {
	Text   string `json:"text"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Quoted bool   `json:"quoted,omitempty"`
	// brace marks a brace that opens or closes a block, or a mark of
	// caddyMark; route marks a named route's name.
	brace, route bool
}

// judgeCaddy compares the blocks and tokens caddyfile.Parse gives with the
// plugin's tree, each token by its text, file and line, and holds caddy
// adapt's error to Parse's.
func judgeCaddy(c oracleCase) (string, string) {
	var a caddyAnswer
	if err := json.Unmarshal([]byte(c.answer), &a); err != nil {
		return "differ", "the answer is not caddy.go's: " + err.Error()
	}
	if c.adapt == "" {
		// run.sh writes adapt beside answer; a case without it was never
		// given to caddy adapt, as when the weekly job's relative path lost
		// every adapt (the fix round of #399).
		return "differ", "the case holds no adapt: caddy adapt never answered it"
	}
	if a.Error != "" && adaptError(c.adapt) != a.Error {
		return "differ", fmt.Sprintf("caddyfile.Parse refuses with %q, caddy adapt with %q", clip(a.Error), clip(adaptError(c.adapt)))
	}
	t, err := c.tree()
	switch {
	case err != nil && a.Error == "":
		return "alone", clip(err.Error())
	case err != nil:
		return "refused", ""
	case a.Error != "":
		return "differ", "the plugin reads the file, Caddy refuses: " + clip(a.Error)
	}
	want, got := caddyWant(a), caddyGot(t, c.env)
	for _, k := range []string{"", "caddy-route-line", "caddy-held-line", "caddy-arg-line"} {
		if sameToks(want, got, lineRule(k, c.files)) {
			if k == "" {
				return "agree", ""
			}
			return "deliberate", oracleDeliberate[k]
		}
	}
	return "differ", caddyDiff(want, got, lineRule("caddy-arg-line", c.files))
}

// lineRule is the rule that lets a token of got stand on another line
// than Caddy's under the deliberate difference k and those before it in
// judgeCaddy's order, over the case's files; "" lets none.
func lineRule(k string, files map[string][]byte) func(w, g caddyTok) bool {
	route, held, arg := k != "", k == "caddy-held-line" || k == "caddy-arg-line", k == "caddy-arg-line"
	return func(w, g caddyTok) bool {
		data := files[g.File]
		return route && w.route || held && heldBack(data, w.Line, g.Line) || arg && argLine(data, w.Line, g.Line)
	}
}

// caddyDiff names where got first leaves want, by sameToks under the
// line rule moved, with the tokens around it.
func caddyDiff(want, got []caddyTok, moved func(w, g caddyTok) bool) string {
	i := 0
	for i < len(want) && i < len(got) && sameToks(want[i:i+1], got[i:i+1], moved) {
		i++
	}
	around := func(toks []caddyTok) string {
		from, to := max(0, i-3), min(len(toks), i+3)
		out := caddyToks(toks[from:to])
		return out
	}
	return fmt.Sprintf("token %d: Caddy reads%s\nthe plugin reads%s", i, around(want), around(got))
}

// adaptError is the error caddy adapt logged, or "".
func adaptError(out string) string {
	for line := range strings.Lines(out) {
		var l struct{ Level, Msg string }
		if json.Unmarshal([]byte(line), &l) == nil && l.Level == "error" {
			return l.Msg
		}
	}
	return ""
}

// sameToks reports whether got is want, token by token: text, file and
// line, where a token may stand on another line than Caddy's when moved
// allows it (lineRule).
func sameToks(want, got []caddyTok, moved func(w, g caddyTok) bool) bool {
	if len(want) != len(got) {
		return false
	}
	for i, w := range want {
		g := got[i]
		switch {
		case w.Text != g.Text || w.brace != g.brace || w.route != g.route:
			return false
		case w.brace:
		case strings.TrimPrefix(w.File, oracleRoot+"/") != g.File:
			return false
		case w.Line == g.Line, moved(w, g):
		default:
			return false
		}
	}
	return true
}

// heldBack reports whether Caddy's count of data's lines, held back by
// escaped line ends, gives the line from to a token the file writes on to:
// Caddy reads the end of each line from from up to to, to left out, as
// escaped (escapedEnd).
func heldBack(data []byte, from, to int) bool {
	lines := strings.Split(string(data), "\n")
	if from < 1 || to <= from || to > len(lines) {
		return false
	}
	for _, l := range lines[from-1 : to-1] {
		if !escapedEnd(l) {
			return false
		}
	}
	return true
}

// escapedEnd reports whether Caddy's lexer (lexer.go of 2.11.9, next)
// reads the line end after l as escaped: an odd run of \ ends l, blanks
// after it left out, since a blank keeps an escape pending; or a comment
// on l holds a \, since a comment's characters never clear the escape a
// \ in it sets.
func escapedEnd(l string) bool {
	t := strings.TrimRight(l, " \t\r\v\f")
	if (len(t)-len(strings.TrimRight(t, `\`)))%2 == 1 {
		return true
	}
	for i := range len(l) {
		if l[i] == '#' && (i == 0 || l[i-1] == ' ' || l[i-1] == '\t') {
			return strings.Contains(l[i:], `\`)
		}
	}
	return false
}

// argLine reports whether a token Caddy reads at line from of data and the
// plugin at line to is an import's argument in place of a snippet's
// placeholder: from holds {args and to an import.
func argLine(data []byte, from, to int) bool {
	lines := strings.Split(string(data), "\n")
	if from < 1 || to < 1 || from > len(lines) || to > len(lines) {
		return false
	}
	return strings.Contains(lines[from-1], "{args") && slices.Contains(strings.Fields(lines[to-1]), "import")
}

// caddyWant is a's blocks as one list of tokens: a mark for each block
// and segment, then its tokens, and a brace that opens or closes a block
// as such, without the line the plugin does not keep. A block still open
// at its segment's end closes there, as Caddy's dispenser ends a block at
// the end of its tokens: an unterminated quote in an imported file, which
// Caddy reads to that file's end without an error, leaves its braces
// open.
func caddyWant(a caddyAnswer) []caddyTok {
	var out []caddyTok
	for _, blk := range a.Blocks {
		out = append(out, caddyMark("block"))
		out = append(out, routeName(blk.Keys, blk.Named)...)
		for i, seg := range blk.Segments {
			out = append(out, caddyMark("segment"))
			open := 0
			for j, t := range seg {
				t.brace = !t.Quoted && (t.Text == "{" || t.Text == "}")
				t.route = blk.Named && i == 0 && j == 0
				switch {
				case t.brace && t.Text == "{":
					open++
				case t.brace && open > 0:
					open--
				}
				out = append(out, t)
			}
			for range open {
				out = append(out, caddyTok{Text: "}", brace: true})
			}
		}
	}
	return out
}

// caddyMark is the mark of a block or a segment.
func caddyMark(what string) caddyTok { return caddyTok{Text: what, brace: true} }

// routeName is keys, the name marked as a route's when named.
func routeName(keys []caddyTok, named bool) []caddyTok {
	out := slices.Clone(keys)
	for i := range out {
		out[i].route = named
	}
	return out
}

// caddyToks is toks for a message, each as text@file:line.
func caddyToks(toks []caddyTok) string {
	var b strings.Builder
	for _, t := range toks {
		switch {
		case t.brace && (t.Text == "block" || t.Text == "segment"):
			b.WriteString("\n" + t.Text)
		case t.brace:
			b.WriteString(" " + t.Text)
		default:
			fmt.Fprintf(&b, " %q@%s:%d", t.Text, strings.TrimPrefix(t.File, oracleRoot+"/"), t.Line)
		}
	}
	return b.String()
}

// caddyGot is the plugin's tree as caddyWant gives Caddy's blocks: each
// directive a segment, its block's directives inside braces, and a token
// that holds an environment placeholder as Caddy reads it under env,
// gone when Caddy reads it as no token, with its segment when that leaves
// it none. A named route is one segment, its name and its block, as Caddy
// keeps it.
func caddyGot(t *tree, env []string) []caddyTok {
	var out []caddyTok
	for _, n := range t.top.block {
		out = append(out, caddyMark("block"))
		switch n.name.text {
		case "global":
		case "site":
			out = append(out, caddyFlat(n.args, env)...)
		default:
			name := routeName(caddyFlat([]token{n.name}, env), true)
			out = append(out, name...)
			out = append(out, caddyMark("segment"))
			out = append(out, name...)
			out = append(out, caddyTok{Text: "{", brace: true})
			for _, k := range n.block {
				out = append(out, caddySegment(k, env)...)
			}
			out = append(out, caddyTok{Text: "}", brace: true})
			continue
		}
		for _, k := range n.block {
			if seg := caddySegment(k, env); len(seg) > 0 {
				out = append(out, caddyMark("segment"))
				out = append(out, seg...)
			}
		}
	}
	return out
}

// caddySegment is n's tokens: its name, its arguments, and its block in
// braces.
func caddySegment(n *node, env []string) []caddyTok {
	out := caddyFlat(append([]token{n.name}, n.args...), env)
	if n.hasBlock {
		out = append(out, caddyTok{Text: "{", brace: true})
		for _, k := range n.block {
			out = append(out, caddySegment(k, env)...)
		}
		out = append(out, caddyTok{Text: "}", brace: true})
	}
	return out
}

// caddyFlat is toks as Caddy gives them under env.
func caddyFlat(toks []token, env []string) []caddyTok {
	var out []caddyTok
	for _, t := range toks {
		text := t.text
		if !t.literal {
			text = caddyEnvText(text, env)
		}
		if t.spread && text == "" {
			continue
		}
		quoted := t.raw != "" && strings.ContainsRune("\"`<", rune(t.raw[0]))
		out = append(out, caddyTok{Text: text, File: t.file, Line: t.line, Quoted: quoted})
	}
	return out
}

// caddyEnvText is text with each {$NAME} and {$NAME:default} replaced as
// Caddy's replaceEnvVars replaces it under env.
func caddyEnvText(text string, env []string) string {
	for off := 0; ; {
		b := strings.Index(text[off:], "{$")
		if b < 0 {
			return text
		}
		b += off
		e := strings.IndexByte(text[b+2:], '}')
		if e < 0 {
			return text
		}
		e += b + 2
		inner := text[b+2 : e]
		if inner == "" {
			off = e + 1
			continue
		}
		name, def, hasDef := strings.Cut(inner, ":")
		v, found := lookupEnv(env, name)
		if !found && hasDef {
			v = def
		}
		text = text[:b] + v + text[e+1:]
		off = b + len(v)
	}
}

// lookupEnv is name's value in env.
func lookupEnv(env []string, name string) (string, bool) {
	for _, e := range env {
		if k, v, _ := strings.Cut(e, "="); k == name {
			return v, true
		}
	}
	return "", false
}
