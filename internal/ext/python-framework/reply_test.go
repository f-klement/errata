package pyframework

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// accepted is the reply to spec and fs at max_bytes maxBytes, failing t when
// errata refuses the reply, as errata counts it against max_bytes.
func accepted(t *testing.T, maxBytes int64, spec string, fs []wire.File) wire.ExtractReply {
	t.Helper()
	p := ext.Within(maxBytes)
	b := p.Build(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	r, _, err := p.Accept(t, b, fs...)
	if err != nil {
		t.Fatalf("max_bytes %d, %s: %v", maxBytes, spec, err)
	}
	return r
}

// literalOrDemoted fails t unless the reply's first value is literal with
// text want, or stands not literal under the text that names setting name.
func literalOrDemoted(t *testing.T, r wire.ExtractReply, want, name string) {
	t.Helper()
	if r.Error != nil || len(r.Values) == 0 {
		t.Fatalf("got %q, want a value", shown(r))
	}
	v := r.Values[0]
	demoted := name + " too long for what max_bytes leaves of the reply"
	if v.NotLiteral && *v.Text != demoted || !v.NotLiteral && *v.Text != want {
		t.Fatalf("got %q, want %d bytes literal or %q not literal", shown(r)[0], len(want), demoted)
	}
}

// pydanticClass is a pydantic settings class reading .env, with field.
func pydanticClass(field string) string {
	return "from pydantic_settings import BaseSettings\nclass S(BaseSettings):\n    model_config = {'env_file': '.env', 'extra': 'ignore'}\n    " + field + "\n"
}

// pydanticSpec is an entry reading the field at path of S, .env as context.
func pydanticSpec(path string) string {
	return `{"framework":"pydantic","class":"S","path":"` + path + `","context":[".env"]}`
}

// A python-framework reply holds its values to max_bytes as errata counts
// them, the conditions a setting adds and every entry file's values
// included, so errata takes every reply: a pydantic .env value near
// max_bytes, a ${K} chain doubling to exactly max_bytes, a str default near
// max_bytes, and two Django entry files each over half of it. A literal
// that does not fit stands not literal; one that fits stays literal with
// the loader's text. Planted breaks: held never called; held counting the
// text without the condition; the room given again for each value; the
// refusal past the room never taken.
func TestTheReplyHoldsAtMostMaxBytes(t *testing.T) {
	for _, maxBytes := range []int64{256, 1024} {
		for _, k := range []int64{1, 10, 30, 60, 80, 100, 120} {
			v := strings.Repeat("x", int(maxBytes-k))
			r := accepted(t, maxBytes, pydanticSpec("port"), files("app/config.py", pydanticClass("port: str = 'd'"), ".env", "PORT="+v+"\n"))
			literalOrDemoted(t, r, v, "port")
			d := strings.Repeat("d", int(maxBytes-k))
			r = accepted(t, maxBytes, pydanticSpec("port"), files("app/config.py", pydanticClass("port: str = '"+d+"'"), ".env", "OTHER=1\n"))
			literalOrDemoted(t, r, d, "port")
		}
	}
	var env strings.Builder
	env.WriteString("K0=ab\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&env, "K%d=${K%d}${K%d}\n", i, i-1, i-1)
	}
	r := accepted(t, 512, pydanticSpec("k8"), files("app/config.py", pydanticClass("k8: str = 'd'"), ".env", env.String()))
	if got, want := strings.Join(shown(r), " | "), ".env:9=k8 too long for what max_bytes leaves of the reply (not literal) [while the environment does not set k8 in any case] | .env:9=k8 (not literal) [while the environment sets k8 in any case]"; got != want {
		t.Errorf("the ${K} chain of 512 bytes:\n got  %s\n want %s", got, want)
	}
	for _, maxBytes := range []int64{256, 1024} {
		z := strings.Repeat("z", int(maxBytes)/2+5)
		m := "DEBUG = '" + z + "'\n"
		r := accepted(t, maxBytes, `{"framework":"django","path":"DEBUG"}`, files("a/settings.py", m, "b/settings.py", m))
		want := []string{"a/settings.py:1=" + z, "b/settings.py:1=DEBUG too long for what max_bytes leaves of the reply (not literal)"}
		if got := shown(r); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("two Django entry files at max_bytes %d:\n got  %q\n want %q", maxBytes, got, want)
		}
	}
}

// Conditions that pass max_bytes even with every value not literal refuse
// the reply, naming the setting, where errata would refuse it whole.
// Planted break: the refusal never taken.
func TestTheReplyRefusesConditionsPastMaxBytes(t *testing.T) {
	name := strings.Repeat("n", 120)
	r := accepted(t, 256, pydanticSpec(name), files("app/config.py", pydanticClass(name+": str = 'd'"), ".env", "OTHER=1\n"))
	want := "error: the values of " + name + " hold more than max_bytes, 256 bytes, in all, counting each condition, even with every literal past it not literal; set max_bytes: higher"
	if got := shown(r); len(got) != 1 || got[0] != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// held takes the room to the byte: a reply of exactly max_bytes keeps its
// literal, and so does a literal that leaves exactly the least the values
// after it hold; a reply whose least form is exactly max_bytes stands
// under the demoted text, and one byte less is refused. Planted breaks:
// each of held's two bounds refusing or demoting at the limit, and
// leastSize taking the demoted text away in place of adding it.
func TestHeldTakesTheRoomToTheByte(t *testing.T) {
	demoted := "N too long for what max_bytes leaves of the reply"
	text := func(s string) *string { return &s }
	short := func() []wire.Value {
		return []wire.Value{{Text: text("abcd"), Condition: text("c1")}, {Text: text("nl"), NotLiteral: true}}
	}
	long := strings.Repeat("v", len(demoted)+10)
	for _, c := range []struct {
		vs       []wire.Value
		maxBytes int64
		want     string // the first value's text, or the refusal
	}{
		{short(), 8, "abcd"},
		{short(), 7, "error"},
		{[]wire.Value{{Text: text(long)}}, int64(len(long)), long},
		{[]wire.Value{{Text: text(long)}}, int64(len(demoted)), demoted},
		{[]wire.Value{{Text: text(long)}}, int64(len(demoted)) - 1, "error"},
	} {
		vs, err := held(c.vs, "N", c.maxBytes)
		got := "error"
		if err == nil {
			got = *vs[0].Text
		}
		if got != c.want {
			t.Errorf("max_bytes %d: got %.60q, want %.60q", c.maxBytes, got, c.want)
		}
	}
}
