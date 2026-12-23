package webserver

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzFiles is the request a fuzz target sends: the entry's file and one
// file it may include or import, which the spec's includes list.
func fuzzFiles(root string, main, inc []byte) []wire.File {
	return []wire.File{{Path: root, Data: main}, {Path: "conf.d/a.conf", Data: inc}}
}

// fuzzExtract builds spec and extracts it over fs, holding the reply to
// errata's acceptance (each value in a file sent, on a line it has) and,
// with raw, each value not literal to text its file writes starting on
// that line.
func fuzzExtract(t *testing.T, spec string, fs []wire.File, raw bool) {
	t.Helper()
	b := ext.Build(t, spec)
	if b.Error != nil {
		return
	}
	reply := ext.Within(1<<16).ExtractBuilt(t, b, fs...)
	for _, v := range reply.Values {
		if !raw || !v.NotLiteral {
			continue
		}
		data := fileOf(fs, v.File)
		start := lineend.Starts(data)[v.Line-1]
		end := lineend.Next(data, start)
		if i := strings.Index(string(data[start:]), *v.Text); i < 0 || start+i >= end {
			t.Fatalf("the value %q at %s:%d is not written starting on its line", *v.Text, v.File, v.Line)
		}
	}
}

// fileOf is the bytes of the file of fs at p.
func fileOf(fs []wire.File, p string) []byte {
	for _, f := range fs {
		if f.Path == p {
			return f.Data
		}
	}
	return nil
}

// Whatever an nginx file and the file it includes hold, and whatever the
// path, the reply is one errata takes, each value on a line of its file,
// and a value not literal is written there. Planted break: readToken
// keeping a word at the line its directive starts on, which the seed of
// a variable on the line after its directive fails.
func FuzzNginx(f *testing.F) {
	f.Add([]byte("http {\n include conf.d/*.conf;\n server { listen\n 80; }\n}\n"), []byte("server { listen \"$port\"; }\n"), "http.server.listen")
	f.Add([]byte("a \"x\\\"y\" 'z'\n;\nb { c $v; }\n"), []byte(""), "b.c[*]")
	f.Add([]byte("s { n a; l 1; }\ns { n b; l 2; }\n"), []byte("x;"), "s[?@.n == 'b'].l")
	f.Add([]byte("include /etc/x/*.conf;\n# c\nm ~^/a$ ${x}y;\n"), []byte("{"), "m[-1]")
	f.Add([]byte("a\n $x;\n"), []byte(""), "a")
	f.Add([]byte("s {\n content_by_lua_block { x(\"}\", '{') -- }\n --[==[ } ]==] [[\n{]] }\n l $p;\n}\n"), []byte(""), "s.l")
	f.Add([]byte("set_by_lua_block $v { return \"\\\"}\" }\nb 1;\n"), []byte("init_by_lua_block {"), "set_by_lua_block[*]")
	f.Fuzz(func(t *testing.T, main, inc []byte, path string) {
		spec := specOf("nginx", path, []string{"conf.d/*.conf"}, "/etc/x", "conf.d")
		fuzzExtract(t, spec, fuzzFiles("nginx.conf", main, inc), true)
	})
}

// Whatever a Caddyfile and the file it imports hold, and whatever the
// path, the reply is one errata takes, each value on a line of its file.
// Planted break: rune counting each line end twice, which put the seed's
// r 2 past the end of its file.
func FuzzCaddy(f *testing.F) {
	f.Add([]byte("(s) {\n\tr {args[0]}\n}\na.com {\n\timport s x\n\timport conf.d/a.conf\n}\n"), []byte("respond \"a\nb\"\nr 2\n"), "site.r")
	f.Add([]byte("{\n\temail a@b\n}\nx {\n\trespond <<T\n\thi\n\tT 200\n}\n"), []byte(""), "site.respond[*]")
	f.Add([]byte("{$S:a} {\n\th `a b` {$X}\n}\n"), []byte("#"), "site('a').h[0]")
	f.Add([]byte("x\nr \\\n  y\n"), []byte("}"), "site.r")
	f.Fuzz(func(t *testing.T, main, inc []byte, path string) {
		fuzzExtract(t, specOf("caddy", path, []string{"conf.d/a.conf"}), fuzzFiles("Caddyfile", main, inc), false)
	})
}

// Whatever an HAProxy file holds, and whatever the path, the reply is one
// errata takes, each value on a line of its file, and a value not literal
// is written there. Planted break: haWords giving a word the line after
// its own, which the seed of a server's address in an environment
// variable fails.
func FuzzHAProxy(f *testing.F) {
	f.Add([]byte("defaults\n mode http\n timeout connect 5s\nbackend b\n server s \"${H}\" check\n"), "backend('b').server[1]")
	f.Add([]byte("global\n.if defined(X)\n a 'x y' \\x41\n.else\n a 2 # c\n.endif\n"), "global.a[*]")
	f.Add([]byte("defaults d\n option a\ndefaults e from d\n no option a\nlisten l from e\n bind :1\n"), "listen.option[0]")
	f.Fuzz(func(t *testing.T, main []byte, path string) {
		fuzzExtract(t, specOf("haproxy", path, nil), []wire.File{{Path: "haproxy.cfg", Data: main}}, true)
	})
}
