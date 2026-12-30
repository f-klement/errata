package webserver

import (
	"slices"
	"testing"
)

const caddyfile = `{
	email ops@example.com
}

(proxy) {
	reverse_proxy {args[0]} {
		header_up Host {upstream_hostport}
	}
}

api.example.com, api.internal {
	import proxy app:8080
	@static path /static/*
	handle /v1/* {
		reverse_proxy v1:9000 v1b:9000
	}
}

www.example.com {
	root * /srv/www
	file_server
}
`

// The ticket's example and the parts around it: a site by one of its
// addresses, a directive from a snippet it imports with its argument in
// place, reported where the import writes it, a block's directive by its
// argument, a matcher by its quoted name, and the global options.
// Planted break: replaceArgs keeping the snippet token's place for a
// whole placeholder, which reported line 6.
func TestCaddyReadsTheTicketsExample(t *testing.T) {
	fs := files("Caddyfile", caddyfile)
	want(t, read(t, specOf("caddy", "site('api.example.com').reverse_proxy[0]", nil), fs...), "Caddyfile:12=app:8080")
	want(t, read(t, specOf("caddy", "site('api.internal').handle('/v1/*').reverse_proxy[*]", nil), fs...), "Caddyfile:15=v1:9000", "Caddyfile:15=v1b:9000")
	want(t, read(t, specOf("caddy", "site('api.example.com')['@static'][*]", nil), fs...), "Caddyfile:13=path", "Caddyfile:13=/static/*")
	want(t, read(t, specOf("caddy", "global.email", nil), fs...), "Caddyfile:2=ops@example.com")
	want(t, read(t, specOf("caddy", "site.root[1]", nil), fs...), "Caddyfile:20=/srv/www")
	want(t, read(t, specOf("caddy", "site('api.example.com').reverse_proxy.header_up[1]", nil), fs...), "Caddyfile:7={upstream_hostport} (not literal)")
}

// An environment placeholder is returned as written and marked not
// literal; unquoted, it may stand for no argument or several, so an
// index past it is unknown. A runtime placeholder is not literal either.
// Planted break: the lexer marking an unquoted placeholder as one
// argument, which read b at index 1.
func TestCaddyPlaceholdersAreNotLiteral(t *testing.T) {
	conf := "{$SITE:example.com} {\n\treverse_proxy {$UP} b\n\trespond \"{$GREETING:hi}\"\n\theader X {http.request.host}\n}\n"
	fs := files("Caddyfile", conf)
	want(t, read(t, specOf("caddy", "site.reverse_proxy[*]", nil), fs...), "Caddyfile:2={$UP} (not literal)", "Caddyfile:2=b")
	wantContains(t, read(t, specOf("caddy", "site.reverse_proxy[1]", nil), fs...), "error: Caddyfile:2: {$UP} may stand for no argument or several")
	wantContains(t, read(t, specOf("caddy", "site.reverse_proxy[0]", nil), fs...), "error: Caddyfile:2: {$UP} may stand for no argument or several")
	want(t, read(t, specOf("caddy", "site.respond", nil), fs...), `Caddyfile:3="{$GREETING:hi}" (not literal)`)
	want(t, read(t, specOf("caddy", "site.header[1]", nil), fs...), "Caddyfile:4={http.request.host} (not literal)")
	wantContains(t, read(t, specOf("caddy", "site('example.com').respond", nil), fs...), "error: Caddyfile:1", "not literal")
	wantContains(t, read(t, specOf("caddy", "site.respond", nil), files("Caddyfile", "a {\n\trespond {$X:a b}\n}\n")...), "error: Caddyfile:2: the placeholder")
}

// A file import is read relative to the importing file's directory, a
// glob over the files errata sends in byte order; a snippet an imported
// file defines serves the file that imports it. An import errata was not
// sent makes the rule unknown, and a glob that matches a directory a file
// errata was sent shows is refused, as Caddy 2.11.9 refuses to import it
// ("Could not import .../sites/parts: is a directory", #476). Planted
// break: importFiles resolving from the entry's directory, which looked
// for parts/b.part.
func TestCaddyImportsFiles(t *testing.T) {
	fs := files("conf/Caddyfile", "import snippets.caddy\nimport sites/*\n",
		"conf/snippets.caddy", "(tls) {\n\ttls internal\n}\n",
		"conf/sites/b.caddy", "b.example.com {\n\timport tls\n\timport ../parts/b.part\n}\n",
		"conf/parts/b.part", "respond b\n",
		"conf/sites/a.caddy", "a.example.com {\n\trespond a\n}\n")
	inc := []string{"conf/snippets.caddy", "conf/sites/*", "conf/parts/b.part"}
	want(t, read(t, specOf("caddy", "site.respond", inc), fs...), "conf/sites/a.caddy:2=a", "conf/parts/b.part:1=b")
	nested := slices.Concat(fs, files("conf/sites/parts/c.part", "respond c\n"))
	wantContains(t, read(t, specOf("caddy", "site.respond", inc), nested...), "error: conf/Caddyfile:2: the pattern conf/sites/* matches the directory conf/sites/parts")
	want(t, read(t, specOf("caddy", "site('b.example.com').tls", inc), fs...), "conf/snippets.caddy:2=internal")
	wantContains(t, read(t, specOf("caddy", "site.respond", []string{"conf/snippets.caddy"}), fs...), "error: conf/Caddyfile:2 reads the files of conf/sites/*")
}

// Caddy's own refusals make the rule unknown: a snippet declared twice,
// a { on a line of its own, a matcher outside a site, an import with no
// path, imports in a cycle, and a block without an address after the
// first. A {} that starts a line is no refusal of Caddy's, which joins it
// to the directive before (parse.go:702 of 2.11.9, found by the
// differential of #399), but what that directive reads of it is the
// directive's own. Planted break: importGraph.add taking an edge that closes a
// cycle, which ran the imports until the budget stopped them.
func TestCaddyRefusals(t *testing.T) {
	for _, c := range []struct{ conf, err string }{
		{"(a) {\n}\n(a) {\n}\n", "redeclaration of previously declared snippet a"},
		{"x {\n\thandle\n\t{\n\t}\n}\n", "unexpected '{' on a new line"},
		{"@m path /\n", "request matchers may not be defined globally"},
		{"x {\n\timport\n}\n", "wrong argument count"},
		{"(a) {\n\timport a\n}\nx {\n\timport a\n}\n", "a cycle of imports exists between Caddyfile:a and Caddyfile:a"},
		{"x {\n\tr <<EOF\n\tab\n  EOF\n}\n", "mismatched leading whitespace"},
		{"x {\n}\n{\n\ta b\n}\n", "global options block"},
		{"x {\n\tr a\n\t{} b\n}\n", `Caddyfile:3: a {} that starts a line joins the directive "r" before it`},
		{"(a) {\n\timport b\n}\n(b) {\n\timport a\n}\nx {\n\timport a\n}\n", "a cycle of imports"},
	} {
		wantContains(t, read(t, specOf("caddy", "site.r", nil), files("Caddyfile", c.conf)...), "error: ", c.err)
	}
}

// A heredoc is one token at the line of its <<, its text without the
// closing marker's indent; quotes and backticks hold blanks; a site
// without braces holds the rest of the file. Planted break: the lexer
// reporting a heredoc at the line of its closing marker.
func TestCaddyTokens(t *testing.T) {
	conf := "localhost\n\nrespond <<HTML\n\t<p>hi</p>\n\tHTML 200\nheader `a b` \"c d\"\n"
	fs := files("Caddyfile", conf)
	want(t, read(t, specOf("caddy", "site.respond[0]", nil), fs...), "Caddyfile:3=<p>hi</p>")
	want(t, read(t, specOf("caddy", "site.respond[1]", nil), fs...), "Caddyfile:5=200")
	want(t, read(t, specOf("caddy", "site.header[*]", nil), fs...), "Caddyfile:6=a b", "Caddyfile:6=c d")
}
