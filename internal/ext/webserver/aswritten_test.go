package webserver

import "testing"

// nginx opens an include's path as written, after its prefix, and the
// kernel cleans nothing (#476): nginx 1.29.8 refuses a path whose last
// name is empty, . or .. whatever the tree holds ("open() ... failed (20:
// Not a directory)" for a.conf/, "pread() ... failed (21: Is a
// directory)" for sub/), where the plugin read a.conf for a.conf/. A .. is
// followed only after a name a file errata was sent shows is a directory:
// nginx refuses nosuch/../a.conf and a.conf/../a.conf, and reads
// sub/../a.conf. Planted breaks: keepsWritten false, which read a.conf
// for a.conf/; asWritten without its .. last name, which refused
// a.conf/.. as a .. after a file and not as a directory; isDir always
// false, which left sub/../a.conf unknown; dirBefore without its file
// case, which left a.conf/../a.conf unknown; dirBefore without its
// wildcard case, which named sub* as a directory; dirBefore passing on the
// error of its head, which named /etc/x and not the include's path.
func TestNginxIncludeAsWritten(t *testing.T) {
	inc := []string{"a.conf", "sub/*"}
	sent := func(p string) []string {
		return read(t, specOf("nginx", "x", inc, "/srv", "."), files("nginx.conf", "include "+p+";\n", "a.conf", "x 9;\n", "sub/b.conf", "x 8;\n")...)
	}
	for _, p := range []string{"a.conf/", "a.conf/.", "a.conf/..", "/", ".", "..", "./", "sub/", "/srv/a.conf/", `""`} {
		wantContains(t, sent(p), "error: nginx.conf:1: the include names", "a directory or nothing, which the server refuses")
	}
	wantContains(t, sent("nosuch/../a.conf"), `error: nginx.conf:1 reads "nosuch/../a.conf", whose .. follows nosuch, which no file errata was sent shows is a directory`)
	wantContains(t, sent("a.conf/../a.conf"), `error: nginx.conf:1: the include "a.conf/../a.conf" reads .. after a.conf, a file, which the server refuses`)
	want(t, sent("sub/../a.conf"), "a.conf:1=9")
	want(t, sent("/srv/sub/../a.conf"), "a.conf:1=9")
	wantContains(t, sent("sub*/../a.conf"), "a pattern with .. after a wildcard")
	wantContains(t, sent("/etc/x/../../srv/a.conf"), "error: nginx.conf:1 reads /etc/x/../../srv/a.conf, outside the repository")
}

// A pattern whose last name is empty, . or .. matches directories alone.
// glob(3) lists each, and nginx refuses to read it as a file; where none
// is, nginx reads nothing. So errata refuses it where a file it was sent
// shows such a directory, and is unknown otherwise. A plain pattern that
// matches a directory is refused the same way, for nginx and Caddy, whose
// import refuses it ("Could not import .../sub/x: is a directory"), but a
// directory whose name starts with a dot, which * does not match. Planted
// breaks: dirMatching without its nested check, which took the file
// sub/b.conf for a directory; globLists true, which refused sub/* over
// sub/.h/c.conf; globbed without dirMatching, which read sub/b.conf for
// sub/*; dirPatternError refusing nothing, which left sub/*/ over sub/x
// unknown; dirPatternError without its wildcard case, which took */x/ for
// a pattern it lists; asWritten vetting the .. after dirEnd, which refused
// nosuch/../sub/*/ over sub/x, where nginx 1.29.8 reads nothing, since
// glob(3) cannot open the head.
func TestNginxIncludePatternOfDirectories(t *testing.T) {
	inc := []string{"sub/*", "sub/x/*", "sub/.h/*"}
	sent := func(p string, more ...string) []string {
		fs := files(append([]string{"nginx.conf", "include " + p + ";\n", "sub/b.conf", "x 8;\n"}, more...)...)
		return read(t, specOf("nginx", "x", inc), fs...)
	}
	for _, p := range []string{"sub/*/", "sub/*/.", "sub/*/.."} {
		wantContains(t, sent(p, "sub/x/c.conf", "x 7;\n"), "error: nginx.conf:1: the pattern "+p+" matches the directory sub/x, which nginx's include reads as a file and refuses")
		wantContains(t, sent(p), "error: nginx.conf:1 reads the pattern "+p+", which matches directories alone")
	}
	for _, p := range []string{"nosuch/../sub/*/", "a.conf/../sub/*/"} {
		wantContains(t, sent(p, "sub/x/c.conf", "x 7;\n", "a.conf", "x 9;\n"), "error: nginx.conf:1 reads \""+p+"\", whose .. follows ")
	}
	wantContains(t, sent("*/x/"), "which matches directories alone, and errata lists a pattern whose one wildcard is a * in its last name")
	wantContains(t, sent("sub/*", "sub/x/c.conf", "x 7;\n"), "error: nginx.conf:1: the pattern sub/* matches the directory sub/x, which the server refuses")
	want(t, sent("sub/*"), "sub/b.conf:1=8")
	want(t, sent("sub/*", "sub/.h/c.conf", "x 7;\n"), "sub/b.conf:1=8")
	fs := files("Caddyfile", "x.com {\n\timport sub/*\n}\n", "sub/b.caddy", "x 8\n", "sub/x/c.caddy", "x 7\n")
	wantContains(t, read(t, specOf("caddy", "site('x.com').x", inc), fs...), "error: Caddyfile:2: the pattern sub/* matches the directory sub/x")
}

// Caddy cleans a relative import (filepath.Join), as the plugin does, and
// opens an absolute one as written: caddy adapt 2.11.9 refuses
// /srv/a.caddy/ ("stat ...: not a directory") and /srv/nosuch/../a.caddy
// ("File to import not found"), and imports nothing for /srv/a*.caddy/,
// since Go's glob lists no name for an empty last name. Planted breaks:
// keepsWritten nginx alone, which read a.caddy for /srv/a.caddy/; dirEnd
// without its Caddy case, which left /srv/a*.caddy/ unknown; dirEnd
// without its malformed pattern case, which read nothing for /srv/a[/,
// where Caddy refuses "syntax error in pattern".
func TestCaddyImportAsWritten(t *testing.T) {
	inc := []string{"a.caddy", "a*.caddy", "sub/*"}
	sent := func(p string) []string {
		fs := files("Caddyfile", "x.com {\n\tx 1\n\timport "+p+"\n}\n", "a.caddy", "x 9\n", "sub/b.caddy", "x 8\n")
		return read(t, specOf("caddy", "site('x.com').x", inc, "/srv", "."), fs...)
	}
	wantContains(t, sent("/srv/a.caddy/"), `error: Caddyfile:3: the include names "/srv/a.caddy/", a directory or nothing`)
	wantContains(t, sent("/srv/nosuch/../a.caddy"), `error: Caddyfile:3 reads "/srv/nosuch/../a.caddy", whose .. follows nosuch`)
	want(t, sent("/srv/sub/../a.caddy"), "Caddyfile:2=1", "a.caddy:1=9")
	want(t, sent("/srv/a*.caddy/"), "Caddyfile:2=1")
	wantContains(t, sent("/srv/a[/"), `error: Caddyfile:3: the import pattern "/srv/a[/" is malformed, which Caddy refuses`)
	want(t, sent("a.caddy/"), "Caddyfile:2=1", "a.caddy:1=9")
	want(t, sent("nosuch/../a.caddy"), "Caddyfile:2=1", "a.caddy:1=9")
}
