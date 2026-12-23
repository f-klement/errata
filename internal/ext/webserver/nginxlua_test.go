package webserver

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// A brace inside a Lua string, comment or long bracket is no brace of the
// block, so the block ends at the } that closes it and the directive
// after it is read at its line. Each case holds the Lua that one of
// luaLex's expressions reads. Planted breaks: luaLex without each of the
// string, comment and long bracket expressions, and without the escape
// of a quoted string, each of which ended a case's block early.
func TestNginxLuaBracesInStringsAndComments(t *testing.T) {
	for _, lua := range []string{
		` ngx.say("}") `,
		` ngx.say('}') `,
		` ngx.say("\"}") `,
		` x = "\\" y = "}" `,
		" ngx.say('\\'}', \"'\") ",
		"\n -- }\n",
		"\n --[[\n } ]]\n",
		"\n --[==[\n ]] } ]==]\n",
		" local s = [[\n}\n]] ",
		" local s = [=[ ]] } ]=] ",
		" local s = [[]] .. '}' ",
		" local t = { a = { } } ",
		" local s = \"--[[\" ",
		"\n ---[[ }\n",
		" local s = '[[' ",
	} {
		conf := "server {\n content_by_lua_block {" + lua + "}\n listen 80;\n}\nafter 1;\n"
		before, _, _ := strings.Cut(conf, "after")
		line := strings.Count(before, "\n") + 1
		want(t, read(t, specOf("nginx", "after", nil), files("n.conf", conf)...), "n.conf:"+strconv.Itoa(line)+"=1")
		want(t, read(t, specOf("nginx", "server.listen", nil), files("n.conf", conf)...), "n.conf:"+strconv.Itoa(line-2)+"=80")
		want(t, read(t, specOf("nginx", "server.content_by_lua_block", nil), files("n.conf", conf)...), "n.conf:2="+lua)
	}
}

// A path that looks in a Lua block is unknown, through a step or a
// filter, and so is the end of a file inside one; a path that ends at
// the directive reads its Lua as nginx hands it to the module, after any
// argument before the block. Planted break: ngxLua leaving the block
// readable, which read the step into it as selecting nothing.
func TestNginxLuaBlockIsUnreadInside(t *testing.T) {
	conf := "http {\n  access_by_lua_block { local x = 1 }\n  set_by_lua_block $v { return 1 }\n  listen 80;\n}\n"
	fs := files("n.conf", conf)
	wantContains(t, read(t, specOf("nginx", "http.access_by_lua_block.local", nil), fs...), "error: n.conf:2: the block of access_by_lua_block is Lua, which errata does not read")
	wantContains(t, read(t, specOf("nginx", "http.access_by_lua_block[?@.local == 'x']", nil), fs...), "is Lua, which errata does not read")
	want(t, read(t, specOf("nginx", "http.set_by_lua_block[*]", nil), fs...), "n.conf:3=$v (not literal)", "n.conf:3= return 1 ")
	want(t, read(t, specOf("nginx", "http.listen", nil), fs...), "n.conf:4=80")
}

// What lua-nginx-module refuses is unknown: a file that ends inside the
// block, a long bracket that does not close within nginx's buffer, and a
// stretch of Lua with no token that runs past the buffer's end once less
// than half of it was left. Lua of many short tokens past the buffer is
// read. The buffer moves to a token's start once less than half of it is
// left, so a long bracket that opens with half left must close within the
// buffer, and one that opens a byte later may close past it. A stretch
// without a token that starts with half the buffer left is passed, and
// the next read starts with half left again, so a stretch of 2152 bytes
// is read; one that starts with a byte more left is refused at 2153.
// Planted breaks: luaRefill moving the buffer only once it is read to its
// end, which split the last case's tokens and lost a brace; luaRefill
// refilling at exactly half, which refused the stretch of 2152; and
// luaRefill refusing only a stretch that filled the buffer by itself,
// which read the one of 2153.
func TestNginxLuaRefusals(t *testing.T) {
	for _, c := range []struct{ lua, err string }{
		{"\n \"}\"\n", "n.conf:1: unexpected end of file, expecting terminating characters for lua code block"},
		{" { \n", "n.conf:1: unexpected end of file"},
		{" [[ }\n", `n.conf:1: Lua code block missing the closing long bracket "]]"`},
		{"\n --[=[ " + strings.Repeat("x", 5000) + " ]=] }\n", `n.conf:2: Lua code block missing the closing long bracket "]=]"`},
		{strings.Repeat("x", 5000) + " }\n", "n.conf:1: too long lua code block"},
	} {
		wantContains(t, read(t, specOf("nginx", "a", nil), files("n.conf", "content_by_lua_block {"+c.lua)...), "error: ", c.err)
	}
	far := func(at int) string {
		head := "content_by_lua_block {"
		return head + strings.Repeat("x", at-len(head)-2) + "]][[" + strings.Repeat("x", 2500) + "]] }\na 1;\n"
	}
	wantContains(t, read(t, specOf("nginx", "a", nil), files("n.conf", far(ngxBuffer/2))...), "error: ", `n.conf:1: Lua code block missing the closing long bracket "]]"`)
	want(t, read(t, specOf("nginx", "a", nil), files("n.conf", far(ngxBuffer/2+1))...), "n.conf:2=1")
	stretch := func(at, n int) string {
		head := "content_by_lua_block {"
		return head + "--" + strings.Repeat("c", at-len(head)-2) + "\n" + strings.Repeat("x", n-2) + " }\na 1;\n" + strings.Repeat("# pad\n", 500)
	}
	want(t, read(t, specOf("nginx", "a", nil), files("n.conf", stretch(ngxBuffer/2, 2152))...), "n.conf:3=1")
	wantContains(t, read(t, specOf("nginx", "a", nil), files("n.conf", stretch(ngxBuffer/2-1, 2153))...), "error: ", "n.conf:1: too long lua code block")
	lua := strings.Repeat("a = {'}'} -- {\n", 600)
	conf := "content_by_lua_block {\n" + lua + "}\na 1;\n"
	want(t, read(t, specOf("nginx", "a", nil), files("n.conf", conf)...), "n.conf:603=1")
}

// drawnLua are pieces of Lua that hold braces the block must pass over.
var drawnLua = []string{` "}" `, ` '{' `, " -- }\n", "--[[\n}\n]]", " [==[ ]] } ]==] ", " { } ", "\n", ` "\"}" `}

// drawLua writes, when w draws Lua, a Lua block of drawn pieces between
// two directives, counting its lines.
func (w *ngxWriter) drawLua(t *rapid.T) {
	if !w.lua || !rapid.Bool().Draw(t, "lua") {
		return
	}
	w.b.WriteString("content_by_lua_block {")
	for range rapid.IntRange(0, 4).Draw(t, "pieces") {
		s := rapid.SampledFrom(drawnLua).Draw(t, "piece")
		w.b.WriteString(s)
		w.line += strings.Count(s, "\n")
	}
	w.b.WriteString("}")
	w.sep(t)
}

// Lua blocks between the directives of a drawn file change no value a
// path selects that does not look in one, nor its line. Planted break:
// skipTo counting no line end, which put the values after a block of
// several lines too early.
func TestPropertyNginxLuaBlocksLeaveOtherPathsRead(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := &ngxWriter{line: 1, lua: true}
		w.drawLua(t)
		top := drawNginx(t, w, 2)
		names := drawPath(t)
		got := cells(ext.Extract(t, specOf("nginx", strings.Join(names, ".")+"[*]", nil), files("n.conf", w.b.String())...))
		check(t, got, expect("n.conf", top, names), w.b.String())
	})
}

// minLua is the oracle's minimal config of the truncation: a Lua block
// whose { ends at file offset brace, then lua and the block's }.
func minLua(brace int, lua string) string {
	head := "events {}\nhttp {\nserver {\nlocation / {\n"
	d := "content_by_lua_block {"
	return head + "#" + strings.Repeat("p", brace-len(head)-len(d)-2) + "\n" + d + lua + " }\n}\n}\n}\n"
}

// When one token's read passes more than one stretch of the buffer
// without a token, lua-nginx-module keeps only the last stretch in the
// Lua it hands on, which can start in a string: the module received 2153
// of 4201 bytes, 2155 of 4203 and 2205 of 6301 here (the oracle's
// minimal configs, ../i400-oracle.md, now testdata/lua-oracle.txtar). errata
// gives no value for the Lua then, through any path that reads or matches
// it, rather than a literal nginx does not run; everything else reads as
// before, and a { a byte earlier or later is refused as nginx refuses it.
// One pass loses nothing, so its Lua stays literal. Planted break: luaBlock
// keeping the Lua literal after two passes, which gave the 4201 bytes.
func TestNginxLuaTruncatedBlockIsUnknown(t *testing.T) {
	for _, lua := range []string{strings.Repeat("x", 4200), `"` + strings.Repeat("y", 4200) + `"`, strings.Repeat("x", 6300)} {
		fs := files("n.conf", minLua(ngxBuffer/2, lua)+"a 1;\n")
		for _, p := range []string{"location.content_by_lua_block", "location.content_by_lua_block[*]", "location.content_by_lua_block[0]", "location.content_by_lua_block[-1]", "location.content_by_lua_block('x')", "location[?@.content_by_lua_block == 'x']"} {
			wantContains(t, read(t, specOf("nginx", "http.server."+p, nil), fs...), "error: n.conf:6: lua-nginx-module truncates the Lua of this block")
		}
		want(t, read(t, specOf("nginx", "a", nil), fs...), "n.conf:10=1")
		for _, brace := range []int{ngxBuffer/2 - 1, ngxBuffer/2 + 1} {
			wantContains(t, read(t, specOf("nginx", "a", nil), files("n.conf", minLua(brace, lua))...), "error: n.conf:6: too long lua code block")
		}
	}
	one := strings.Repeat("x", 2100)
	want(t, read(t, specOf("nginx", "http.server.location.content_by_lua_block", nil), files("n.conf", minLua(ngxBuffer/2, one))...), "n.conf:6="+one+" ")
}
