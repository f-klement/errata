package webserver

import "testing"

// A snippet's {args...} takes the import's arguments as Caddy takes them:
// an index, a dotted index, a range with either end left out, and text
// around one or two placeholders in a token. One that is out of range or
// is no index is left for Caddy to leave in place, so it is not literal.
// Planted break: variadic taking a range whose end is past the last
// argument.
func TestCaddySnippetArgumentForms(t *testing.T) {
	snip := func(r string) []string {
		conf := "(s) {\n\tr " + r + "\n}\nx {\n\timport s a b c\n}\n"
		return read(t, specOf("caddy", "site.r[*]", nil), files("Caddyfile", conf)...)
	}
	want(t, snip("{args[1:]}"), "Caddyfile:5=b", "Caddyfile:5=c")
	want(t, snip("{args[:2]}"), "Caddyfile:5=a", "Caddyfile:5=b")
	want(t, snip("{args[0:3]}"), "Caddyfile:5=a", "Caddyfile:5=b", "Caddyfile:5=c")
	want(t, snip("{args[1:1]} z"), "Caddyfile:2=z")
	want(t, snip("{args.2}"), "Caddyfile:5=c")
	want(t, snip("p{args[0]}q"), "Caddyfile:2=paq")
	want(t, snip("{args[0]}{args[1]}"), "Caddyfile:2=ab")
	want(t, snip("{args[0]"), "Caddyfile:2={args[0]")
	for _, p := range []string{"{args[3]}", "{args[-1]}", "{args[2:1]}", "{args[0:4]}", "{args[x:]}", "{args[:y]}", "{args.}", "{args[]}"} {
		want(t, snip(p), "Caddyfile:2="+p+" (not literal)")
	}
}

// The line after a token that runs over line ends, by an escaped line
// end, a quoted one, a backtick one or a heredoc, is counted from the
// lines the token took; a heredoc's errors name its own line. Planted
// break: the lexer counting a skipped line twice.
func TestCaddyLinesAfterLongTokens(t *testing.T) {
	for _, conf := range []string{
		"x {\n\tr a \\\n b\n\tq 1\n}\n",
		"x {\n\tr \"a\\\n b\"\n\tq 1\n}\n",
		"x {\n\tr `a\n b`\n\tq 1\n}\n",
	} {
		want(t, read(t, specOf("caddy", "site.q", nil), files("Caddyfile", conf)...), "Caddyfile:4=1")
	}
	want(t, read(t, specOf("caddy", "site.q", nil), files("Caddyfile", "x {\n\tr <<EOF\na\nEOF\n\tq 1\n}\n")...), "Caddyfile:5=1")
	// Caddy counts two line ends for any heredoc besides those it holds,
	// so after an empty one the next line joins the directive.
	want(t, read(t, specOf("caddy", "site.r[*]", nil), files("Caddyfile", "x {\n\tr <<E\n\tE\n\tq 1\n}\n")...),
		"Caddyfile:2=", "Caddyfile:4=q", "Caddyfile:4=1")
	for _, c := range []struct{ conf, err string }{
		{"x {\n\tr <<\n}\n", "Caddyfile:2: missing opening heredoc marker"},
		{"x {\n\tr <<<EOF\n}\n", "Caddyfile:2: too many '<' for heredoc"},
		{"x {\n\tr <<E.F\n}\n", `Caddyfile:2: heredoc marker must contain only alphanumeric characters, dashes and underscores; got "E.F"`},
		{"x {\n\tr {}\n\tq {\n\t\tz 1\n\t}\n}\n", "Caddyfile:2: unexpected '{}' at end of line"},
	} {
		wantContains(t, read(t, specOf("caddy", "site.r", nil), files("Caddyfile", c.conf)...), "error: ", c.err)
	}
}

// A heredoc ends at the first place its marker ends, as Caddy's lexer
// ends it, though a line holds more before it. Planted break: the
// marker's match restarting from 0 on a mismatch, which ran past ABAB.
func TestCaddyHeredocEndsAtItsMarker(t *testing.T) {
	conf := "x {\n\tr <<ABAB\nABAABAB\n\tABAB\n}\n"
	want(t, read(t, specOf("caddy", "site.r[1]", nil), files("Caddyfile", conf)...), "Caddyfile:4=ABAB")
}

// Braces in a token are a runtime placeholder only around a key: {} and
// a { with no } are literal, and so is a quoted token that ends in {.
// Planted break: hasPlaceholder taking {} as a placeholder.
func TestCaddyBracesInTokens(t *testing.T) {
	want(t, read(t, specOf("caddy", "site.r[*]", nil), files("Caddyfile", "x {\n\tr {} {a} x{\n}\n")...),
		"Caddyfile:2={}", "Caddyfile:2={a} (not literal)", "Caddyfile:2=x{")
	want(t, read(t, specOf("caddy", "site.r", nil), files("Caddyfile", "x {\n\tr \"a{\"\n}\n")...), "Caddyfile:2=a{")
	want(t, read(t, specOf("caddy", "site.r", nil), files("Caddyfile", "x {\n\tr \"\"\n}\n")...), "Caddyfile:2=")
}
