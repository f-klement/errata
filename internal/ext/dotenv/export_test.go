package dotenv

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// PythonValues reads a file as python-dotenv does by default, with its
// interpolation: each key at its line, a value that reads the
// environment not literal, and a key with no value not literal. Planted
// break: PythonValues reading without expand, which gave B the text ${A}.
func TestPythonValuesReadsAsPythonDotenvDoes(t *testing.T) {
	vs, err := PythonValues(wire.File{Path: ".env", Data: []byte("# c\nA=1\nB=${A}x\nC=${HOME}\nD\n")}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		key, text  string
		line       int
		notLiteral bool
	}{{"A", "1", 2, false}, {"B", "1x", 3, false}, {"C", "${HOME}", 4, true}, {"D", "", 5, true}}
	if len(vs) != len(want) {
		t.Fatalf("got %d values, want %d", len(vs), len(want))
	}
	for i, w := range want {
		v := vs[i]
		if *v.Key != w.key || v.Line != w.line || v.NotLiteral != w.notLiteral || !w.notLiteral && *v.Text != w.text {
			t.Errorf("value %d: %s=%q at %d, not literal %v; want %s=%q at %d, not literal %v", i, *v.Key, *v.Text, v.Line, v.NotLiteral, w.key, w.text, w.line, w.notLiteral)
		}
	}
	if _, err := PythonValues(wire.File{Path: ".env", Data: []byte("A='open\n")}, 1<<20); err == nil {
		t.Error("an unclosed quote: no error, want the loader's refusal")
	}
}
