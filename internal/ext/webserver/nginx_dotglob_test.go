package webserver

import "testing"

// An nginx include whose pattern's last name matches . or .., such as
// conf.d/.*, reads the directory itself as a file, since glob(3) lists
// both, and nginx 1.29.8 stops on it ("pread() ... failed (21: Is a
// directory)", found by the differential of #399). errata refuses it
// where a file it was sent shows the directory exists, and is unknown
// where none does; Caddy's import, through Go's glob, lists neither.
// Planted breaks: globbed without the dotDirs case, which read 9 and 10;
// dotDirs matching . alone, which read conf.d/..*; dotDirs without its
// leading dot, which refused conf.d/*.
func TestNginxIncludeOfDotDirs(t *testing.T) {
	inc := []string{"conf.d/.*", "conf.d/..*", "none/.*"}
	fs := files("nginx.conf", "include conf.d/.*;\n", "conf.d/.a", "x 9;\n", "conf.d/.b", "x 10;\n")
	wantContains(t, read(t, specOf("nginx", "x", inc), fs...), "error: nginx.conf:1: the pattern conf.d/.* matches the directory conf.d itself")
	fs = files("nginx.conf", "include conf.d/..*;\n", "conf.d/.a", "x 9;\n")
	wantContains(t, read(t, specOf("nginx", "x", inc), fs...), "error: nginx.conf:1: the pattern conf.d/..* matches the directory conf.d itself")
	fs = files("nginx.conf", "include none/.*;\nx 1;\n")
	wantContains(t, read(t, specOf("nginx", "x", inc), fs...), "error: nginx.conf:1 reads the pattern none/.*, which matches the directory none itself where it exists")
	fs = files("nginx.conf", "include conf.d/.a*;\n", "conf.d/.a", "x 9;\n")
	want(t, read(t, specOf("nginx", "x", []string{"conf.d/.a*"}), fs...), "conf.d/.a:1=9")
	fs = files("nginx.conf", "include conf.d/*;\n", "conf.d/a", "x 9;\n")
	want(t, read(t, specOf("nginx", "x", []string{"conf.d/*"}), fs...), "conf.d/a:1=9")
	fs = files("Caddyfile", "x.com {\n\timport conf.d/.*\n}\n", "conf.d/.a", "x 9\n")
	want(t, read(t, specOf("caddy", "site('x.com').x", []string{"conf.d/.*"}), fs...), "conf.d/.a:1=9")
}
