package webserver

import (
	"strings"
	"testing"
)

// TestOracleCaddyLineRules holds the line tolerances of judgeCaddy to their
// reasons (oracleDeliberate): a token may stand past Caddy's line only
// across line ends Caddy reads as escaped, every one of them, and an
// import's argument only between a placeholder's line and the import's.
// The committed corpus has no case where the plugin's line passes Caddy's
// for another reason, so TestOracle alone would not see either widened
// (the review of #399, finding 6). Planted breaks: heldBack taking a line
// it should refuse, and escapedEnd ignoring comments.
func TestOracleCaddyLineRules(t *testing.T) {
	for _, c := range []struct {
		data     string
		from, to int
		want     bool
	}{
		{"r a \\\n b\n", 1, 2, true},
		{"r a \\ \t\n b\n", 1, 2, true},
		{"r a \\\\\n b\n", 1, 2, false},
		{"r a\n b\n", 1, 2, false},
		{"r a \\\n b \\\n c\n", 1, 3, true},
		{"r a \\\n b\n c\n", 1, 3, false},
		{"r a\n b \\\n c\n", 1, 3, false},
		{"\t#c \"x\\\"y\n\ttext\n", 1, 2, true},
		{"\tr a#b\\\n\tq\n", 1, 2, true},
		{"\tr a#b \\c\n\tq\n", 1, 2, false},
		{"r a \\\n b\n", 2, 2, false},
		{"r a \\\n b\n", 2, 1, false},
		{"r a \\\n b\n", 0, 2, false},
		{"r a \\\n b\n", 1, 9, false},
	} {
		if got := heldBack([]byte(c.data), c.from, c.to); got != c.want {
			t.Errorf("heldBack(%q, %d, %d) = %v, want %v", c.data, c.from, c.to, got, c.want)
		}
	}
	snip := []byte("(s) {\n\tr {args.0}\n}\nx {\n\timport s a\n}\n")
	for _, c := range []struct {
		from, to int
		want     bool
	}{{2, 5, true}, {5, 2, false}, {1, 5, false}, {2, 4, false}, {2, 9, false}, {0, 5, false}} {
		if got := argLine(snip, c.from, c.to); got != c.want {
			t.Errorf("argLine(snippet, %d, %d) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
	files := map[string][]byte{"Caddyfile": []byte("x {\n\tr a\n\tq b\n}\n")}
	want := []caddyTok{{Text: "b", File: oracleRoot + "/Caddyfile", Line: 2}}
	got := []caddyTok{{Text: "b", File: "Caddyfile", Line: 3}}
	for _, k := range []string{"", "caddy-route-line", "caddy-held-line", "caddy-arg-line"} {
		if sameToks(want, got, lineRule(k, files)) {
			t.Errorf("under %q a token a line past Caddy's, with no escape or import between, is taken as the same", k)
		}
	}
	files["Caddyfile"] = []byte("x {\n\tr a \\\n\tb\n}\n")
	if !sameToks(want, got, lineRule("caddy-held-line", files)) {
		t.Error("a token after an escaped line end is not taken as held")
	}
}

// A Caddy case that caddy adapt never answered differs: run.sh once wrote
// every adapt to a relative path from the case's directory, and the judge
// skipped the comparison it had no adapt for. Planted break: judgeCaddy
// without the check.
func TestOracleCaddyNeedsAdapt(t *testing.T) {
	c := oracleCase{name: "caddy/parse-0000", dialect: "caddy", kind: "parse", entry: "Caddyfile",
		files: map[string][]byte{"Caddyfile": []byte("x {\n\tr a\n}\n")}, answer: `{"error":"x"}`}
	if verdict, why := judge(c); verdict != "differ" || !strings.Contains(why, "no adapt") {
		t.Errorf("a case without adapt: %s, %q, want differ naming the missing adapt", verdict, why)
	}
}
