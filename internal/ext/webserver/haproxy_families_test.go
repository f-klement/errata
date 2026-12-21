package webserver

import (
	"testing"
)

// haRead is the cells of path read over the HAProxy file cfg.
func haRead(t *testing.T, path, cfg string) []string {
	t.Helper()
	return read(t, specOf("haproxy", path, nil), files("h.cfg", cfg)...)
}

// A proxy's line of one member of a family replaces what the defaults
// set with any member, since HAProxy keeps the family in one field; a
// line of another setting leaves it inherited. Planted breaks: haFamily
// returning the setting alone, which inherited httplog beside tcplog;
// haReplaces reporting every line of a family, which let a no of another
// HTTP mode clear the inherited one.
func TestHAProxyOptionFamilies(t *testing.T) {
	for _, c := range []struct {
		name, cfg, path string
		want            []string
	}{
		{"log format replaced", "defaults\n  option httplog\nfrontend f\n  option tcplog\n", "frontend('f').option[*]",
			[]string{"h.cfg:4=tcplog"}},
		{"log format kept", "defaults\n  option httplog\n  option forwardfor\nfrontend f\n  option dontlognull\n", "frontend('f').option[*]",
			[]string{"h.cfg:2=httplog", "h.cfg:3=forwardfor", "h.cfg:5=dontlognull"}},
		{"log-format replaced by an option", "defaults\n  log-format \"%ci\"\nfrontend f\n  option httplog\n", "frontend('f')['log-format']",
			nil},
		{"an option replaced by log-format", "defaults\n  option httpslog\nfrontend f\n  log-format x\n", "frontend('f').option('httpslog')",
			nil},
		{"log-format kept", "defaults\n  log-format \"%ci\"\nfrontend f\n  option forwardfor\n", "frontend('f')['log-format']",
			[]string{"h.cfg:2=%ci"}},
		{"HTTP mode replaced", "defaults\n  option http-server-close\nbackend b\n  option http-keep-alive\n", "backend('b').option[*]",
			[]string{"h.cfg:4=http-keep-alive"}},
		{"HTTP mode replaced in the defaults", "defaults\n  option httpclose\n  option http-keep-alive\nbackend b\n  server s 1.1.1.1\n", "backend('b').option[*]",
			[]string{"h.cfg:3=http-keep-alive"}},
		{"HTTP mode kept past a no of another", "defaults\n  option httpclose\nbackend b\n  no option http-keep-alive\n", "backend('b').option[*]",
			[]string{"h.cfg:2=httpclose"}},
		{"HTTP mode cleared by its no", "defaults\n  option http-keep-alive\nbackend b\n  no option http-keep-alive\n", "backend('b').option[*]",
			nil},
		{"check type replaced", "defaults\n  option httpchk GET /\nbackend b\n  option tcp-check\n", "backend('b').option[*]",
			[]string{"h.cfg:4=tcp-check"}},
		{"check type kept", "defaults\n  option httpchk GET /\nbackend b\n  option redispatch\n", "backend('b').option('httpchk')[2]",
			[]string{"h.cfg:2=/"}},
		{"one bit under two names", "defaults\n  option accept-invalid-http-request\nfrontend f\n  no option accept-unsafe-violations-in-http-request\n", "frontend('f').option[*]",
			nil},
		{"a reply replaced by code", "defaults\n  errorfile 503 /a\n  errorfile 404 /b\nbackend b\n  errorloc 503 http://x/\n", "backend('b').errorfile[*]",
			[]string{"h.cfg:3=404", "h.cfg:3=/b"}},
		{"a reply under a .if", "defaults\n  option httplog\nfrontend f\n.if defined(X)\n  option tcplog\n.endif\n", "frontend('f').option[*]",
			[]string{"h.cfg:2=httplog when unless .if defined(X) (the line at h.cfg:5)", "h.cfg:5=tcplog when .if defined(X)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := haRead(t, c.path, c.cfg)
			if c.want == nil {
				wantContains(t, got, "no value: ")
				return
			}
			want(t, got, c.want...)
		})
	}
}

// errorfiles and http-error set replies errata does not read off the
// line, so an inherited errorfile beside them is unknown. Planted break:
// haErrorSet returning nil.
func TestHAProxyErrorSetsUnknown(t *testing.T) {
	cfg := "defaults\n  errorfile 503 /a\nbackend b\n  errorfiles site\n"
	wantContains(t, haRead(t, "backend('b').errorfile('503')[1]", cfg), "error: ", "sets replies with errorfiles at h.cfg:4")
	cfg = "defaults\n  http-error status 503\n  errorloc 503 http://x/\nbackend b\n  server s 1.1.1.1\n"
	wantContains(t, haRead(t, "backend('b').errorloc('503')[1]", cfg), "error: ", "sets replies with http-error at h.cfg:2")
	want(t, haRead(t, "backend('b').errorloc('503')[1]", "defaults\n  errorloc 503 http://x/\nbackend b\n  server s 1.1.1.1\n"), "h.cfg:2=http://x/")
}

// The sections are those of HAProxy 3.3: a log-profile section ends the
// backend before it, and healthcheck, http-hardening and program start
// none. Planted break: haSections without log-profile.
func TestHAProxySections(t *testing.T) {
	cfg := "backend api\n  server s 1.1.1.1\nlog-profile p\n  on any format x\n"
	want(t, haRead(t, "backend('api').*[0]", cfg), "h.cfg:2=s")
	for _, k := range []string{"healthcheck", "http-hardening", "program"} {
		wantContains(t, haRead(t, "global.x", k+" h\n"), "error: ", "unknown keyword \""+k+"\" out of section")
	}
}

// option tcpka sets the bits of clitcpka and srvtcpka, and each
// accept-invalid option is another name of an accept-unsafe-violations
// one, so a path through one of those names is unknown where the section
// or its defaults chain names another of its group, and the message names
// the line. A * step with an argument keeps an option line by it, so it
// goes through that option too. Planted breaks: haOverlap returning nil;
// haThrough ignoring the step's argument; haThrough taking the argument of
// option alone; haOtherName taking name itself as another; haOverlap
// reading the section alone, not its defaults chain.
func TestHAProxyOverlappingOptions(t *testing.T) {
	for _, c := range []struct{ name, cfg, path, err string }{
		{"inherited tcpka beside no clitcpka", "defaults\n  option tcpka\nfrontend f\n  no option clitcpka\n", "frontend('f').option('tcpka')",
			"h.cfg:4: the \"frontend\" at h.cfg:3 sets option clitcpka, which shares its setting with option tcpka"},
		{"every option beside no clitcpka", "defaults\n  option tcpka\nfrontend f\n  no option clitcpka\n", "frontend('f').option[*]",
			"sets option clitcpka, which shares its setting with option tcpka"},
		{"inherited tcpka beside no srvtcpka", "defaults\n  option tcpka\nbackend b\n  no option srvtcpka\n", "backend('b').option('tcpka')",
			"h.cfg:4: the \"backend\" at h.cfg:3 sets option srvtcpka"},
		{"clitcpka looked up beside tcpka", "frontend f\n  option tcpka\n", "frontend('f').option('clitcpka')",
			"h.cfg:2: the \"frontend\" at h.cfg:1 sets option tcpka, which shares its setting with option clitcpka"},
		{"clitcpka looked up beside the defaults' no", "defaults\n  no option clitcpka\nfrontend f\n  option tcpka\n", "frontend('f').option('clitcpka')",
			"h.cfg:4: the \"frontend\" at h.cfg:3 sets option tcpka"},
		{"clitcpka looked up beside an inherited tcpka", "defaults\n  option tcpka\nfrontend f\n  bind :80\n", "frontend('f').option('clitcpka')",
			"h.cfg:2: the \"defaults\" at h.cfg:1 sets option tcpka, which shares its setting with option clitcpka in HAProxy, so errata cannot tell what the \"frontend\" at h.cfg:3 gives"},
		{"an alias looked up", "frontend f\n  option accept-invalid-http-request\n", "frontend('f').option('accept-unsafe-violations-in-http-request')",
			"sets option accept-invalid-http-request, which shares its setting with option accept-unsafe-violations-in-http-request"},
		{"tcpka through * beside no clitcpka", "frontend f\n  option tcpka\n  no option clitcpka\n", "frontend('f').*('tcpka')",
			"h.cfg:3: the \"frontend\" at h.cfg:1 sets option clitcpka, which shares its setting with option tcpka"},
		{"clitcpka through * beside tcpka", "frontend f\n  option tcpka\n", "frontend('f').*('clitcpka')",
			"h.cfg:2: the \"frontend\" at h.cfg:1 sets option tcpka, which shares its setting with option clitcpka"},
		{"an alias through *", "frontend f\n  option accept-invalid-http-request\n", "frontend('f').*('accept-unsafe-violations-in-http-request')",
			"sets option accept-invalid-http-request, which shares its setting with option accept-unsafe-violations-in-http-request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantContains(t, haRead(t, c.path, c.cfg), "error: ", c.err)
		})
	}
	cfg := "defaults\n  option tcpka\n  option httplog\nfrontend f\n  no option clitcpka\n  option accept-invalid-http-response\n"
	want(t, haRead(t, "frontend('f').option('httplog')", cfg), "h.cfg:3=httplog")
	want(t, haRead(t, "frontend('f').option('accept-invalid-http-response')", cfg), "h.cfg:6=accept-invalid-http-response")
	want(t, haRead(t, "frontend('f').option('tcpka')", "defaults\n  option tcpka\nfrontend f\n  bind :80\n"), "h.cfg:2=tcpka")
}

// HAProxy refuses a no or a default before a keyword that does not take
// one, or before an option it does not take that one for, a from naming
// two defaults sections, a defaults section taking the name a from named,
// two sections whose names HAProxy holds apart (any two proxies, a proxy
// and a defaults line's first word, a log-forward section and a proxy, a
// log-forward section and a later defaults section, two log-forward
// sections), a proxy line that is not a name and maybe from and a defaults
// section's name, a log-forward line that is not one name, and a defaults
// from NAME line after a defaults section named from (HAProxy refuses it
// or drops that section, so a later from from finds none); errata makes
// the rule unknown on each. errata also refuses that last line where
// HAProxy loads the file, with a later proxy named from: it errs toward
// unknown. A defaults section before a log-forward section of its name
// loads, with a warning. Planted breaks: haModifier returning
// nil; haOptionModifier returning nil; haOptionModifier taking default
// wherever it takes no; haNamed taking the last section of the name;
// haRenamed returning nil; haSharedName returning nil; listenName reading
// the first argument as the name whatever follows; haClashes without a
// proxy's clash with a proxy, a proxy's or a defaults line's with a
// log-forward section, or a log-forward section's with a proxy, or with a
// log-forward section's clash with a defaults section, or a log-forward
// section's with a log-forward section; haNameKind looking a defaults line
// up by the name it gives; logForwardName reading the first word whatever
// the count; haRenamed without its loop over the defaults named from.
func TestHAProxyRefusesWhatHAProxyRefuses(t *testing.T) {
	for _, c := range []struct{ cfg, err string }{
		{"defaults\n  timeout connect 5s\nbackend b\n  no timeout connect\n", "h.cfg:4: HAProxy takes no only before option, log"},
		{"defaults\n  default mode http\n", "h.cfg:2: HAProxy takes default only before option"},
		{"global\n  no\n", "h.cfg:2: HAProxy takes no only"},
		{"global\n  no \"${X}\" a\n", "the keyword \"${X}\" after no is not literal"},
		{"no frontend f\n", "h.cfg:1: HAProxy takes no only"},
		{"defaults d\n  timeout connect 1s\ndefaults d\n  timeout connect 2s\nbackend b from d\n",
			"h.cfg:5: backend takes its defaults from \"d\", which the defaults sections at h.cfg:1 and h.cfg:3 both name"},
		{"defaults d\nbackend b from d\ndefaults d\n", "h.cfg:3: a defaults section takes the name \"d\", which the backend at h.cfg:2 takes its defaults from"},
		{"defaults d\nfrontend from d\n", "h.cfg:2: HAProxy takes a frontend line as a name, then from"},
		{"backend b x\n", "h.cfg:1: HAProxy takes a backend line as a name"},
		{"backend b from d x\n", "h.cfg:1: HAProxy takes a backend line as a name"},
		{"listen\n", "h.cfg:1: listen gives no name"},
		{"defaults\n  option forwardfor\nbackend b\n  no option forwardfor\n", "h.cfg:4: HAProxy takes no and default only before the options of its option tables and redispatch, and no alone before httpclose, http-server-close, http-keep-alive and forwarded, so it refuses no option forwardfor"},
		{"frontend f\n  no option httplog\n", "h.cfg:2: HAProxy takes no and default only before the options of its option tables and redispatch, and no alone before httpclose, http-server-close, http-keep-alive and forwarded, so it refuses no option httplog"},
		{"backend b\n  default option httpclose\n", "so it refuses default option httpclose"},
		{"backend b\n  default option forwarded\n", "so it refuses default option forwarded"},
		{"frontend f\n  no option tcpka\n", "so it refuses no option tcpka"},
		{"frontend f\n  no option accept-invalid-http-request\n", "so it refuses no option accept-invalid-http-request"},
		{"frontend f\n  no option\n", "h.cfg:2: no option names no option"},
		{"frontend f\n  no option \"${X}\"\n", "the option \"${X}\" after no is not literal"},
		{"defaults d\nbackend d\n", "h.cfg:2: backend \"d\" has the name of the defaults at h.cfg:1, and HAProxy refuses it"},
		{"listen d\ndefaults d\n", "h.cfg:2: defaults \"d\" has the name of the listen at h.cfg:1"},
		{"frontend x\nbackend x\n", "h.cfg:2: backend \"x\" has the name of the frontend at h.cfg:1, and HAProxy refuses it"},
		{"backend x\nfrontend x\n", "h.cfg:2: frontend \"x\" has the name of the backend at h.cfg:1"},
		{"listen x\nbackend x\n", "h.cfg:2: backend \"x\" has the name of the listen at h.cfg:1"},
		{"frontend x\nlisten x\n", "h.cfg:2: listen \"x\" has the name of the frontend at h.cfg:1"},
		{"backend x\nbackend x\n", "h.cfg:2: backend \"x\" has the name of the backend at h.cfg:1"},
		{"frontend x\nfrontend x\n", "h.cfg:2: frontend \"x\" has the name of the frontend at h.cfg:1"},
		{"listen x\nlisten x\n", "h.cfg:2: listen \"x\" has the name of the listen at h.cfg:1"},
		{"backend from\n  server s 1.1.1.1\ndefaults e\ndefaults from e\n", "h.cfg:4: defaults \"from\" has the name of the backend at h.cfg:1"},
		{"log-forward x\nbackend x\n", "h.cfg:2: backend \"x\" has the name of the log-forward at h.cfg:1"},
		{"backend x\nlog-forward x\n", "h.cfg:2: log-forward \"x\" has the name of the backend at h.cfg:1"},
		{"log-forward x\ndefaults x\n", "h.cfg:2: defaults \"x\" has the name of the log-forward at h.cfg:1"},
		{"log-forward \"${X}\"\n", "the section line log-forward \"${X}\" holds \"${X}\", which is not literal"},
		{"log-forward x\n  dgram-bind 127.0.0.1:5514\nlog-forward x\n  dgram-bind 127.0.0.1:5515\n", "h.cfg:3: log-forward \"x\" has the name of the log-forward at h.cfg:1"},
		{"log-forward\n  dgram-bind 127.0.0.1:5514\n", "h.cfg:1: log-forward gives no name, and HAProxy refuses the line"},
		{"log-forward x y\nbackend y\n", "h.cfg:1: HAProxy takes a log-forward line as one name, and refuses this one"},
		{"defaults e\n  mode http\ndefaults from\n  mode tcp\nbackend b from from\n  server s 1.1.1.1\ndefaults from e\nbackend c\n  server t 2.2.2.2\n",
			"h.cfg:7: HAProxy reads defaults from e as replacing the defaults section named \"from\" at h.cfg:3"},
		{"defaults e\n  mode http\ndefaults from\n  mode tcp\ndefaults from e\nbackend b from from\n  server s 1.1.1.1\n",
			"h.cfg:5: HAProxy reads defaults from e as replacing the defaults section named \"from\" at h.cfg:3"},
		// HAProxy loads this one: errata errs toward unknown.
		{"defaults e\n  mode http\ndefaults from\ndefaults from e\nbackend from\n  server s 1.1.1.1\n", "h.cfg:4: HAProxy reads defaults from e"},
	} {
		wantContains(t, haRead(t, "global.x", c.cfg), "error: ", c.err)
	}
	ok := "defaults d\n  mode tcp\n  no option dontlognull\n  default option redispatch\n  no log\n  no option http-keep-alive\n  default option srvtcpka\n" +
		"defaults e\n  mode http\ndefaults from e\n" +
		"backend from from d\n  server s 1.1.1.1\nbackend c\n  server t 2.2.2.2\n"
	want(t, haRead(t, "backend('from').mode", ok), "h.cfg:2=tcp")
	want(t, haRead(t, "backend('c').mode", ok), "h.cfg:9=http")
	warned := "defaults lf\n  mode tcp\nlog-forward lf\n  dgram-bind 127.0.0.1:5514\nbackend b\n  server s 1.1.1.1\n"
	want(t, haRead(t, "backend('b').mode", warned), "h.cfg:2=tcp")
	named := "defaults from\n  mode tcp\ndefaults d\n  mode http\ndefaults\n  mode http\nbackend b from from\n  server s 1.1.1.1\n"
	want(t, haRead(t, "backend('b').mode", named), "h.cfg:2=tcp")
}
