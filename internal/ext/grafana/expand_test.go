package grafana

import (
	"os"
	"strings"
	"testing"
)

// grafanaExpand is what Grafana 12.3.1's provisioning does to s, as its
// values package writes it, with os.Expand in place of os.ExpandEnv and a
// mapping that only records that it was asked: s split at each $$, each
// part expanded, the parts joined with $. ok is false when a part's
// expansion asked for a name or dropped bytes, so the environment decides
// the text. $__env{}, $__file{} and $__vault{} are expanded before
// os.ExpandEnv, and each starts $_, which asks for a name too.
func grafanaExpand(s string) (string, bool) {
	parts := strings.Split(s, "$$")
	for _, p := range parts {
		asked := false
		if os.Expand(p, func(string) string { asked = true; return "" }) != p || asked {
			return s, false
		}
	}
	return strings.Join(parts, "$"), true
}

// expand reads each string as Grafana's expansion does, in the cases the
// oracle showed. Planted breaks: startsName leaving out the special names;
// expand joining the parts with $$.
func TestExpandReadsAStringAsGrafanaDoes(t *testing.T) {
	for in, want := range map[string]string{
		"plain": "plain", "$$": "$", "$$$": "$$", "a$": "a$", "$.b": "$.b", "c$ d": "c$ d", "$${__value.raw}": "${__value.raw}",
		"$FOO": "", "${FOO}": "", "$__env{FOO}": "", "e${}f": "", "g$1h": "", "i$-j": "", "${FOO": "", "$é": "$é",
	} {
		got, ok := expand(in)
		if want == "" && ok || want != "" && (!ok || got != want) {
			t.Errorf("expand(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// Whatever a string holds, expand says what grafanaExpand says: the same
// text, and literal exactly when no part asks the environment.
func FuzzExpand(f *testing.F) {
	for _, s := range []string{"$$", "a$b", "${x}", "$", "$$$x", "${", "$__env{X}", "$.", "$ ", "$1", "$*", "$é"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, ok := expand(s)
		want, wok := grafanaExpand(s)
		if got != want || ok != wok {
			t.Fatalf("expand(%q) = %q, %v; Grafana's %q, %v", s, got, ok, want, wok)
		}
	})
}

// wholeRef names the variable a string is one reference to, as Grafana's
// template service matches one, and nothing for a reference with a field
// path or a format, or with text around it. Planted break: wholeRef
// accepting a format.
func TestWholeRefNamesOneVariable(t *testing.T) {
	for in, want := range map[string]string{"$ds": "ds", "${ds}": "ds", "[[ds]]": "ds", "${ds:text}": "", "[[ds:raw]]": "", "${ds.x}": "", "a$ds": "", "$ds b": "", "mimir": "", "$": ""} {
		if got := wholeRef(in); got != want {
			t.Errorf("wholeRef(%q) = %q, want %q", in, got, want)
		}
	}
}
