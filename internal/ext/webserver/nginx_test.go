package webserver

import (
	"strings"
	"testing"
)

const ngxConf = `user nginx;
events { worker_connections 1024; }
http {
    include mime.types;
    upstream app { server 10.0.0.1:8080; server "10.0.0.2:8080" backup; }
    server {
        listen 80;
        server_name www.example.com;
    }
    server {
        listen 443 ssl;
        server_name api.example.com api.internal;
        location /api {
            proxy_pass http://app;
            proxy_set_header Host $host;
        }
    }
}
`

// The ticket's example: the listen of the server whose server_name is
// api.example.com, at its line, through a filter on a child; an
// argument by its index; a location by its argument. Planted break:
// passes comparing the filter with the directive's own first argument,
// which selected nothing.
func TestNginxReadsTheTicketsExample(t *testing.T) {
	fs := files("nginx.conf", ngxConf, "mime.types", "types { text/html html; }\n")
	inc := []string{"mime.types"}
	want(t, read(t, specOf("nginx", "http.server[?@.server_name == 'api.example.com'].listen[0]", inc), fs...), "nginx.conf:11=443")
	want(t, read(t, specOf("nginx", "http.server[?@.server_name == 'api.example.com'].listen[*]", inc), fs...), "nginx.conf:11=443", "nginx.conf:11=ssl")
	want(t, read(t, specOf("nginx", "http.server.location('/api').proxy_pass", inc), fs...), "nginx.conf:14=http://app")
	want(t, read(t, specOf("nginx", "http.upstream('app').server[0]", inc), fs...), "nginx.conf:5=10.0.0.1:8080", "nginx.conf:5=10.0.0.2:8080")
	want(t, read(t, specOf("nginx", "http.types['text/html']", inc), fs...), "mime.types:1=html")
	want(t, read(t, specOf("nginx", "events.worker_connections", inc), fs...), "nginx.conf:2=1024")
}

// A variable is returned as written and marked not literal, a $ that
// starts none is literal, and a quoted word is read without its quotes.
// Planted break: ngxVariable taking a digit after $ as no variable.
func TestNginxVariablesAreNotLiteral(t *testing.T) {
	conf := "a \"x $host y\";\nb ${v}s;\nc ^/(.*)$;\nd $1;\n\nf \"q\\\"t\\\\\";\n"
	fs := files("n.conf", conf)
	want(t, read(t, specOf("nginx", "a", nil), fs...), `n.conf:1="x $host y" (not literal)`)
	want(t, read(t, specOf("nginx", "b", nil), fs...), "n.conf:2=${v}s (not literal)")
	want(t, read(t, specOf("nginx", "c", nil), fs...), "n.conf:3=^/(.*)$")
	want(t, read(t, specOf("nginx", "d", nil), fs...), "n.conf:4=$1 (not literal)")
	want(t, read(t, specOf("nginx", "f", nil), fs...), `n.conf:6=q"t\`)
	want(t, read(t, specOf("nginx", "e", nil), files("n.conf", "e 'it''s';\n")...), `error: n.conf:1: unexpected "'"`)
}

// A filter or an argument errata cannot compare makes the rule unknown
// rather than pass a directive over. Planted break: keeps passing over a
// directive whose argument is not literal.
func TestNginxUnknownComparisons(t *testing.T) {
	fs := files("n.conf", "server { server_name $name; listen 80; }\nlocation $l { root /a; }\n")
	wantContains(t, read(t, specOf("nginx", "server[?@.server_name == 'x'].listen", nil), fs...), "error: n.conf:1", "not literal")
	wantContains(t, read(t, specOf("nginx", "location('/x').root", nil), fs...), "error: n.conf:2", "not literal")
}

// An include is read in place, relative to the entry's directory: a
// plain one by its name, a glob over the files errata sends in byte
// order, skipping a dot file, and a glob that matches nothing adds
// nothing. Planted breaks: globbed dropping its sort, which gave b
// before a; globbed matching dot files.
func TestNginxIncludes(t *testing.T) {
	conf := "http {\n  include conf.d/*.conf;\n  include extra/none*.conf;\n}\n"
	fs := files("etc/nginx.conf", conf,
		"etc/conf.d/b.conf", "server { listen 81; }\n",
		"etc/conf.d/a.conf", "server { listen 80; }\n",
		"etc/conf.d/.hidden.conf", "server { listen 99; }\n")
	inc := []string{"etc/conf.d/*.conf", "etc/extra/*"}
	want(t, read(t, specOf("nginx", "http.server.listen", inc), fs...), "etc/conf.d/a.conf:1=80", "etc/conf.d/b.conf:1=81")
}

// An include errata was not sent leaves its block unread: a path that
// looks in that block is unknown, naming what to add, and one elsewhere
// is read. An include the spec lists that is not there is refused, as
// nginx refuses it. Planted break: ngxInclude ignoring an unsent
// include, which read http.server as empty.
func TestNginxUnsentIncludeLeavesItsBlockUnread(t *testing.T) {
	conf := "events { worker_connections 8; }\nhttp {\n  include sites/*.conf;\n  server { listen 80; }\n}\n"
	fs := files("nginx.conf", conf)
	wantContains(t, read(t, specOf("nginx", "http.server.listen", nil), fs...), "error: nginx.conf:3 reads the files of sites/*.conf", "includes names")
	want(t, read(t, specOf("nginx", "events.worker_connections", nil), fs...), "nginx.conf:1=8")
	fs = files("nginx.conf", "include missing.conf;\n")
	wantContains(t, read(t, specOf("nginx", "x", []string{"missing.conf"}), fs...), "error: nginx.conf:1 reads missing.conf, which is not in the repository")
	wantContains(t, read(t, specOf("nginx", "x", nil), fs...), "error: nginx.conf:1 reads missing.conf, which the entry does not send; add missing.conf to includes")
}

// An absolute include is read through the mount of the longest directory
// that holds it, and without one leaves its block unread. Planted break:
// mapped taking the first mount, which looked in deploy/main/nginx.
func TestNginxMounts(t *testing.T) {
	conf := "http {\n  include /etc/nginx/conf.d/*.conf;\n  include /etc/nginx/mime.types;\n}\n"
	fs := files("deploy/nginx.conf", conf,
		"deploy/conf.d/app.conf", "server { listen 8080; }\n",
		"deploy/main/conf.d/app.conf", "server { listen 9090; }\n",
		"deploy/mime.types", "types { text/css css; }\n")
	inc := []string{"deploy/conf.d/*.conf", "deploy/mime.types", "deploy/main/conf.d/*.conf"}
	want(t, read(t, specOf("nginx", "http.server.listen", inc, "/etc", "deploy/main", "/etc/nginx", "deploy"), fs...), "deploy/conf.d/app.conf:1=8080")
	wantContains(t, read(t, specOf("nginx", "http.server.listen", inc), fs...), "error: deploy/nginx.conf:2 reads /etc/nginx/conf.d/*.conf, outside the repository; map its directory")
	wantContains(t, read(t, specOf("nginx", "x", []string{"deploy/x"}, "/srv", "."), files("deploy/nginx.conf", "include /srv/../../x;\n")...), "error: deploy/nginx.conf:1 reads /srv/../../x, outside the repository")
}

// What nginx refuses is unknown: a } with no block open, a file that
// ends inside a block or a directive, an include with a block or two
// arguments, a word longer than nginx's buffer, and Lua. Planted break:
// readToken's buffer check counting from the window, which refused a
// long file of short words.
func TestNginxRefusals(t *testing.T) {
	for _, c := range []struct{ conf, err string }{
		{"a;\n}\n", `n.conf:2: unexpected "}"`},
		{"a {\n", `n.conf:2: unexpected end of file, expecting "}"`},
		{"a b", `n.conf:1: unexpected end of file, expecting ";" or "}"`},
		{"include a b;\n", `n.conf:1: invalid number of arguments in "include" directive`},
		{"include a {\n}\n", `n.conf:1: directive "include" has no opening "{"`},
		{"x " + strings.Repeat("a", 4096) + ";\n", "n.conf:1: too long parameter"},
		{"content_by_lua_block {\n}\n", "content_by_lua_block holds Lua"},
		{"\xef\xbb\xbfa 1;\n", "byte order mark"},
		{"a 1;\rb 2;\n", "CR that ends no CRLF"},
		{";\n", `n.conf:1: unexpected ";"`},
	} {
		got := read(t, specOf("nginx", "a", nil), files("n.conf", c.conf)...)
		wantContains(t, got, "error: ", c.err)
	}
	long := strings.Repeat("a 1;\n", 2000)
	want(t, read(t, specOf("nginx", "b", nil), files("n.conf", long+"b 2;\n")...), "n.conf:2001=2")
}

// A path that ends at a directive with other than one argument, or with
// an expanding argument before the index, is unknown; an index past the
// end selects nothing. Planted break: pickArgs returning the first of
// several arguments.
func TestNginxArgumentPicks(t *testing.T) {
	fs := files("n.conf", "a 1 2;\nb;\nc 1;\n")
	wantContains(t, read(t, specOf("nginx", "a", nil), fs...), "error: n.conf:1: the path ends at \"a\", which has 2 arguments")
	wantContains(t, read(t, specOf("nginx", "b", nil), fs...), "has 0 arguments")
	want(t, read(t, specOf("nginx", "a[-1]", nil), fs...), "n.conf:1=2")
	want(t, read(t, specOf("nginx", "c[3]", nil), fs...), "no value: the path c[3] selects nothing in n.conf")
	want(t, read(t, specOf("nginx", "d", nil), fs...), "no value: the path d selects nothing in n.conf")
}
