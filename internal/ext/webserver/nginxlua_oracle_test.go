package webserver

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// testdata/lua-oracle.txtar holds nginx configurations with Lua blocks and
// what lua-nginx-module v0.10.31 made of each: a sample of the 15663
// configurations a differential ran in December 2026 (78 KB): two of each
// family and outcome, the shortest, the four the module truncated, and the
// nine minimal configurations of that truncation, which
// TestNginxLuaTruncatedBlockIsUnknown also covers. CRLF files and
// configurations nginx refused for a rule errata does not check (a
// directive's name or context, an empty block) are left out. A unit of up
// to 64 bytes repeated to 24 bytes or more is written @{count:size:unit},
// size the length of the unit as written, itself so encoded.
//
// Each case's .want gives its kind, then a line for each block the module
// received: "block <line> <nginx's line> <bytes> <sha256, first 16 hex>",
// then "ok" or "error <nginx's line> <skipped> <skipped by the last block>
// <message>". nginx counts no line end in a stretch it passes, and errata
// does (luaPass), so a block's first line is nginx's with the line ends
// skipped before it added back, and an error's line is nginx's with all
// of them added back or those up to the last block it read. The bytes and
// hash are of the Lua the module received.
//
// The answers come from OpenResty 1.29.2.5 built with its bundled ngx_lua
// replaced by lua-nginx-module's v0.10.31 tag, patched to print each
// block it hands on and each stretch it passes. testdata/luaoracle holds
// the patch, the build script, the generators and the two scripts that
// write the sample from their output. To regenerate, from this directory,
// with <ngx_lua> a checkout of lua-nginx-module's v0.10.31 tag:
//
//	python3 testdata/luaoracle/gen.py <dir>/corpus
//	python3 testdata/luaoracle/genmin.py <dir>/min
//	patch -d <ngx_lua> -p1 < testdata/luaoracle/instrumentation.patch
//
// Then run build-and-run.sh twice, each in a pod of debian:trixie with 4
// CPUs, as sh /work/build-and-run.sh >LOG, with /work holding the script,
// openresty-1.29.2.5.tar.gz as or-1.29.2.5.tgz, <ngx_lua> as ngx_lua, and
// as corpus first <dir>/corpus with LOG <dir>/nginx.log, then <dir>/min
// with LOG <dir>/min-nginx.log. The script prints its results base64 on
// stdout and its progress on stderr. Last:
//
//	python3 testdata/luaoracle/pack.py <dir>
//	python3 testdata/luaoracle/sample.py testdata/lua-oracle.txtar \
//	  <dir>/corpus.txtar <dir>/results.txtar.gz
//
// TestNginxLuaOracle reads every case and holds errata to the module's
// answer: the same refusal at the same line, or the same blocks, each at
// its line with the module's Lua as its value; where the module received
// less than the bytes between the braces (it drops a stretch, and keeps
// what came before the token it lost it in), a value errata gives as
// unknown.

const luaOraclePath = "testdata/lua-oracle.txtar"

// luaOracleDecode is a configuration of the corpus as nginx read it, its
// repeated units written out.
func luaOracleDecode(t *testing.T, s string) string {
	t.Helper()
	var b strings.Builder
	for {
		i := strings.Index(s, "@{")
		if i < 0 {
			return b.String() + s
		}
		b.WriteString(s[:i])
		f := strings.SplitN(s[i+2:], ":", 3)
		n, err1 := strconv.Atoi(f[0])
		size, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || len(f[2]) <= size || f[2][size] != '}' {
			t.Fatalf("a repeated unit the corpus does not write: %.40q", s[i:])
		}
		b.WriteString(strings.Repeat(luaOracleDecode(t, f[2][:size]), n))
		s = f[2][size+1:]
	}
}

// luaOracleBlock is a block line of a case's .want.
type luaOracleBlock struct {
	line, size int
	sum        string
}

func TestNginxLuaOracle(t *testing.T) {
	a, err := txtar.ParseFile(luaOraclePath)
	if err != nil {
		t.Fatal(err)
	}
	cases, cut := 0, 0
	for i := 0; i+1 < len(a.Files); i += 2 {
		conf, want := a.Files[i], a.Files[i+1]
		name := strings.TrimSuffix(conf.Name, ".conf")
		if want.Name != name+".want" {
			t.Fatalf("%s is followed by %s, not its .want", conf.Name, want.Name)
		}
		cut += luaOracleCase(t, name, luaOracleDecode(t, string(conf.Data)), string(want.Data))
		cases++
	}
	if cases != luaOracleCases || cut != luaOracleCut {
		t.Errorf("%d cases, %d truncated blocks; the corpus holds %d and %d", cases, cut, luaOracleCases, luaOracleCut)
	}
}

// luaOracleCases and luaOracleCut are the cases of the corpus and the
// blocks among them the module truncated.
const (
	luaOracleCases = 257
	luaOracleCut   = 7
)

// luaOracleCase holds errata's reading of one case to its .want, and
// gives how many of its blocks the module truncated.
func luaOracleCase(t *testing.T, name, data, want string) int {
	t.Helper()
	var blocks []luaOracleBlock
	var refused []string
	for _, l := range strings.Split(strings.TrimSuffix(want, "\n"), "\n") {
		f := strings.SplitN(l, " ", 5)
		n := func(i int) int {
			v, _ := strconv.Atoi(f[i])
			return v
		}
		switch f[0] {
		case "block":
			blocks = append(blocks, luaOracleBlock{n(1), n(3), f[4]})
		case "error":
			for _, skipped := range []int{n(2), n(3)} {
				refused = append(refused, name+".conf:"+strconv.Itoa(n(1)+skipped)+": "+f[4])
			}
		}
	}
	r := &reader{root: accepttest.File(name+".conf", data)}
	tr, err := r.nginx()
	if refused != nil {
		if err == nil || !slices.Contains(refused, err.Error()) {
			t.Errorf("%s: errata gave %v, nginx refused it: %s", name, err, refused[0])
		}
		return 0
	}
	if err != nil {
		t.Errorf("%s: errata refused %v, nginx read it", name, err)
		return 0
	}
	got := luaCode(tr.top)
	if len(got) != len(blocks) {
		t.Errorf("%s: errata read %d Lua blocks, nginx %d", name, len(got), len(blocks))
		return 0
	}
	cut := 0
	for i, b := range blocks {
		if c := luaOracleCompare(got[i], b); c != "" {
			t.Errorf("%s: block %d: %s", name, i, c)
		}
		if got[i].unknown != "" {
			cut++
		}
	}
	return cut
}

// luaOracleCompare is how errata's token for a block differs from what
// the module received, or "".
func luaOracleCompare(tok token, b luaOracleBlock) string {
	if tok.line != b.line {
		return fmt.Sprintf("at line %d, nginx's at %d", tok.line, b.line)
	}
	h := sha256.Sum256([]byte(tok.text))
	whole := len(tok.text) == b.size && hex.EncodeToString(h[:8]) == b.sum
	switch {
	case whole && (tok.unknown != "" || !tok.literal):
		return "unknown, though the module received all of it"
	case whole:
		return ""
	case tok.unknown == "":
		return fmt.Sprintf("errata gives %d bytes, the module received %d others", len(tok.text), b.size)
	case len(tok.text) <= b.size:
		return fmt.Sprintf("unknown, but the module received %d bytes of its %d", b.size, len(tok.text))
	}
	return ""
}

// luaCode is the Lua of every *_by_lua_block directive under n, in the
// file's order.
func luaCode(n *node) []token {
	var out []token
	for _, c := range n.block {
		if strings.HasSuffix(c.name.text, "_by_lua_block") {
			out = append(out, c.args[len(c.args)-1])
		}
		out = append(out, luaCode(c)...)
	}
	return out
}
