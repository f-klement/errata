package githubactions

import "testing"

// A value under a tag errata does not know is not literal, at its line, in
// a job's key, a step's key, an env variable and a matrix value; one under
// !!str reads literal. retyped marks every tag but !!str, as GitHub types
// a tagged scalar, so the reader marked !Ref before the yaml reader did.
// Planted break: retyped reading any tag as !!str.
func TestUnknownTagIsNotLiteral(t *testing.T) {
	body := `on: push
jobs:
  build:
    runs-on: !Ref ubuntu-latest
    timeout-minutes: !!str 10
    env:
      A: !ENV x
      B: ${{ matrix.os }}
    strategy:
      matrix:
        os: [!Ref linux, mac]
    steps:
      - name: s
        uses: !Ref actions/checkout@v4
`
	for _, c := range []struct{ step, name, want string }{
		{"", "runs-on", "ubuntu-latest!@4"},
		{"", "timeout-minutes", "10@5"},
		{"", "A", "x!@7"},
		{"", "B", "linux!@11[build (linux)] mac@11[build (mac)]"},
		{"s", "uses", "actions/checkout@v4!@14"},
	} {
		if got := see(t, body, "build", c.step, c.name); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A tagged scalar that holds a matrix reference goes out as written, not
// literal, since GitHub does not read the tag's text as the expression;
// a matrix value below a sequence under a tag errata does not know, such
// as !If, is not literal where a value references it. Planted breaks:
// expand building a retyped scalar's combinations; retyped leaving the
// node's mark out.
func TestTaggedExpressionIsNotLiteral(t *testing.T) {
	body := `on: push
jobs:
  build:
    runs-on: !Ref ${{ matrix.os }}
    env:
      A: !Ref pre-${{ matrix.os }}
      B: ${{ matrix.arch }}
    strategy:
      matrix:
        os: [linux]
        arch: !If [x86, arm]
`
	for _, c := range []struct{ name, want string }{
		{"runs-on", "${{ matrix.os }}!@4"},
		{"A", "pre-${{ matrix.os }}!@6"},
		{"B", "x86!@11[build (linux, x86)] arm!@11[build (linux, arm)]"},
	} {
		if got := see(t, body, "build", "", c.name); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
