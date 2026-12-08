package prometheus

import (
	"strings"
	"testing"
)

// A matcher is read as Alertmanager reads it, and holds of a label set as
// it does there: a regular expression anchored at both ends, and a label
// the set lacks as the empty value. Planted breaks: newMatcher compiling
// the value unanchored; matches reading a missing label as no match.
func TestAMatcherHoldsAsAlertmanagersDoes(t *testing.T) {
	for _, c := range []struct {
		text   string
		labels map[string]string
		want   bool
	}{
		{`severity="critical"`, map[string]string{"severity": "critical"}, true},
		{`severity = critical`, map[string]string{"severity": "critical"}, true},
		{`severity="critical"`, map[string]string{"severity": "critical!"}, false},
		{`severity!="critical"`, map[string]string{}, true},
		{`severity=""`, map[string]string{}, true},
		{`team=~"front.*"`, map[string]string{"team": "frontend"}, true},
		{`team=~"front"`, map[string]string{"team": "frontend"}, false},
		{`team=~"end"`, map[string]string{"team": "frontend"}, false},
		{`team!~"a|b"`, map[string]string{"team": "a"}, false},
		{`team!~"a|b"`, map[string]string{}, true},
		{`{a="1", b=~"2|3"}`, map[string]string{"a": "1", "b": "3"}, true},
		{`{a="1", b=~"2|3"}`, map[string]string{"a": "1", "b": "4"}, false},
		{`a="x\"y\\z\n"`, map[string]string{"a": "x\"y\\z\n"}, true},
		{`a=x/y:z.w-v`, map[string]string{"a": "x/y:z.w-v"}, true},
		{`a=~.+`, map[string]string{"a": "q"}, true},
	} {
		ms, err := parseMatchers(c.text)
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		got := true
		for _, m := range ms {
			got = got && m.matches(c.labels)
		}
		if got != c.want {
			t.Errorf("%s over %v: got %v, want %v", c.text, c.labels, got, c.want)
		}
	}
}

// A matcher the two parsers of Alertmanager may read apart, or that does
// not parse, is refused with the reason. Planted breaks: matcherValue
// taking a plain value with a space; quotedValue taking \t; labelRune
// taking :, which the classic parser reads in a label name and the UTF-8
// one does not.
func TestAMatcherTheParsersReadApartIsRefused(t *testing.T) {
	for text, want := range map[string]string{
		``:             "it holds no matcher",
		`{}`:           "it holds no matcher",
		`{a="b"`:       "the { is not closed",
		`"a"="b"`:      "a matcher starts with a label name",
		`1a="b"`:       "a matcher starts with a label name",
		`a`:            `the label name "a" is followed by none of =, !=, =~ and !~`,
		`a==b`:         "a value written plain is empty or starts with a character the parsers read apart",
		`a=`:           "a value written plain is empty",
		`a=b c`:        "matchers are separated by commas",
		`a="b`:         "the quoted value is not closed",
		`a="b\tc"`:     `in a quoted value a backslash is written \\`,
		`a='b'`:        "a value written plain is empty or starts",
		`a=~"("`:       "error parsing regexp",
		`a="b",`:       "a comma ends the matchers",
		`a="b",,c="d"`: "a matcher starts with a label name",
		`é="b"`:        "a matcher starts with a label name",
		`a:b="x"`:      `the label name "a" is followed by none of =, !=, =~ and !~`,
	} {
		_, err := parseMatchers(text)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
	}
}
