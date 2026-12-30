package core

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

func name(s string) selector { return selector{kind: selName, name: s} }

func index(n int) selector { return selector{kind: selIndex, index: n} }

var wild = selector{kind: selWild}

func TestParsePath(t *testing.T) {
	for in, want := range map[string][]selector{
		"$":                  nil,
		"a":                  {name("a")},
		"$.a":                {name("a")},
		".a":                 {name("a")},
		"spec.replicas":      {name("spec"), name("replicas")},
		"$.spec.max-pods":    {name("spec"), name("max-pods")},
		"agent.node-label":   {name("agent"), name("node-label")},
		"a._x9":              {name("a"), name("_x9")},
		"['0b']":             {name("0b")},
		`['say "hi"']`:       {name(`say "hi"`)},
		`["it's"]`:           {name("it's")},
		`['a\nb\t\r\b\f\/']`: {name("a\nb\t\r\b\f/")},
		`["\u00e9\u00E9"]`:   {name("éé")},
		`["\ud83d\ude00"]`:   {name("😀")},
		"['\x7f\ufffd']":     {name("\x7f\ufffd")},
		"métadonnées.clé":    {name("métadonnées"), name("clé")},
		"$['a.b']":           {name("a.b")},
		`$["a b"]`:           {name("a b")},
		`['it\'s']`:          {name("it's")},
		`["say \"hi\""]`:     {name(`say "hi"`)},
		`['back\\slash']`:    {name(`back\slash`)},
		"['']":               {name("")},
		"[0]":                {index(0)},
		"a[12]":              {name("a"), index(12)},
		"a[-1]":              {name("a"), index(-1)},
		"a[*].b":             {name("a"), wild, name("b")},
		"$[*][*]":            {wild, wild},
		"metadata.labels['app.kubernetes.io/name']": {name("metadata"), name("labels"), name("app.kubernetes.io/name")},
	} {
		got, err := parsePath(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if !reflect.DeepEqual(got.sels, want) {
			t.Errorf("%s: got %+v, want %+v", in, got.sels, want)
		}
	}
}

// Each path is a planted break of the grammar; the refusal names the problem
// and the column where it starts. The rows from a.0b on are what an earlier
// grammar accepted and this one refuses.
func TestParsePathRefuses(t *testing.T) {
	for in, want := range map[string]string{
		"":                        `path "": column 1: path is empty`,
		"a.":                      `path "a.": column 3: expected a key name but the path ends`,
		"a..b":                    `path "a..b": column 3: recursive descent (..) is not supported`,
		"a.*":                     `path "a.*": column 3: write [*] for every member, not .*`,
		"a.b c":                   `path "a.b c": column 4: expected . or [ but found ' '`,
		"a.b/c":                   `path "a.b/c": column 4: expected . or [ but found '/'`,
		"a.bé/":                   `path "a.bé/": column 5: expected . or [ but found '/'`,
		"a./":                     `path "a./": column 3: expected a key name but found '/'; write ['...'] for a key with that character`,
		"/a":                      `path "/a": column 1: expected a key name but found '/'`,
		"\t$":                     `path "\t$": column 1: control character U+0009 is not allowed in a path`,
		"$a":                      `path "$a": column 2: expected . or [ but found 'a'`,
		"a[":                      `path "a[": column 3: expected a quoted key, an index or * after [ but the path ends`,
		"a[b]":                    `path "a[b]": column 3: expected a quoted key, an index or * after [ but found 'b'`,
		"a[1:2]":                  `path "a[1:2]": column 4: slices are not supported`,
		"a[1":                     `path "a[1": column 4: expected ] but the path ends`,
		"a[*x":                    `path "a[*x": column 4: expected ] but found 'x'`,
		"a['b'":                   `path "a['b'": column 6: expected ] but the path ends`,
		"a['b":                    `path "a['b": column 3: unterminated quoted key`,
		`a['b\`:                   `path "a['b\\": column 3: unterminated quoted key`,
		`a['\q']`:                 `path "a['\\q']": column 4: unsupported escape \q in a single-quoted key`,
		"a[-]":                    `path "a[-]": column 3: expected digits after -`,
		"a[01]":                   `path "a[01]": column 3: an index has no leading zero`,
		"a[-0]":                   `path "a[-0]": column 3: -0 is not an index; write 0`,
		"a[99999999999999999999]": `path "a[99999999999999999999]": column 3: index 99999999999999999999 is out of range`,
		"é.":                      `path "é.": column 3: expected a key name but the path ends`,
		`["\u12"]`:                `path "[\"\\u12\"]": column 3: \u takes four hex digits`,
		`["\u12g4"]`:              `path "[\"\\u12g4\"]": column 3: \u takes four hex digits`,
		`["\udc00"]`:              `path "[\"\\udc00\"]": column 3: \uDC00 is a low surrogate without a high one`,
		`["\ud800"]`:              `path "[\"\\ud800\"]": column 3: \uD800 is a high surrogate without a low one after it`,
		`["\ud800\u0041"]`:        `path "[\"\\ud800\\u0041\"]": column 3: \uD800 is a high surrogate without a low one after it`,
		"a.0b":                    `path "a.0b": column 3: a key after . cannot start with a digit; write [n] for an index, or ['0b'] for a key`,
		"spec.containers.0.image": `path "spec.containers.0.image": column 17: a key after . cannot start with a digit; write [n] for an index, or ['0'] for a key`,
		"0":                       `path "0": column 1: a key cannot start with a digit; write [n] for an index, or ['0'] for a key`,
		"200.x":                   `path "200.x": column 1: a key cannot start with a digit; write [n] for an index, or ['200'] for a key`,
		"-x":                      `path "-x": column 1: a key cannot start with -; write ['-x']`,
		"*":                       `path "*": column 1: write [*] for every member, not *`,
		"$a.b":                    `path "$a.b": column 2: expected . or [ but found 'a'`,
		"a.-x":                    `path "a.-x": column 3: a key after . cannot start with -; write ['-x']`,
		`['say \"hi\"']`:          `path "['say \\\"hi\\\"']": column 7: unsupported escape \" in a single-quoted key`,
		`["it\'s"]`:               `path "[\"it\\'s\"]": column 5: unsupported escape \' in a double-quoted key`,
		"a\tb":                    `path "a\tb": column 2: control character U+0009 is not allowed in a path`,
		"['a\nb']":                `path "['a\nb']": column 4: control character U+000A is not allowed in a path`,
		"['a\x00']":               `path "['a\x00']": column 4: control character U+0000 is not allowed in a path`,
		"a.\xff":                  `path "a.\xff": column 3: the path is not valid UTF-8`,
		"['\xffa']":               `path "['\xffa']": column 3: the path is not valid UTF-8`,
	} {
		_, err := parsePath(in)
		if err == nil {
			t.Errorf("%q parsed, want %s", in, want)
			continue
		}
		if !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: got %q, want it to start with %q", in, err, want)
		}
	}
}

// A path refuses a control character below U+0020 alone, in a quoted key
// too, and holds U+007F and U+0080 to U+009F, as RFC 9535 does: the rule
// pathstep holds for the cfn, prometheus and hcl plugins' paths as well.
// Planted break: checkPathText refusing every unicode.IsControl.
func TestAPathRefusesTheControlCharactersBelowU0020Alone(t *testing.T) {
	for r := rune(0); r < 0xA0; r++ {
		p, err := parsePath("['a" + string(r) + "']")
		switch {
		case r < 0x20 && (err == nil || !strings.HasSuffix(err.Error(), fmt.Sprintf(": column 4: control character U+%04X is not allowed in a path", r))):
			t.Errorf("U+%04X: got %v, want it refused", r, err)
		case r >= 0x20 && r != '\'' && r != '\\' && (err != nil || !reflect.DeepEqual(p.sels, []selector{name("a" + string(r))})):
			t.Errorf("U+%04X: got %v, %v, want the one key", r, p.sels, err)
		}
	}
}

func scalarNode(s string) *Node { return &Node{Text: s, Line: 1} }

func TestEval(t *testing.T) {
	inner := NewMapping(1)
	inner.Set("x", scalarNode("1"))
	inner.Set("y", scalarNode("2"))
	list := &Node{Shape: Sequence, Items: []*Node{scalarNode("a"), scalarNode("b"), inner}}
	root := NewMapping(1)
	root.Set("list", list)
	root.Set("m", inner)
	root.Set("s", scalarNode("v"))
	for in, want := range map[string][]string{
		"s":          {"v"},
		"list[0]":    {"a"},
		"list[-1].x": {"1"},
		"list[-3]":   {"a"},
		"list[3]":    nil,
		"list[-4]":   nil,
		"list[*].x":  {"1"},
		"m[*]":       {"1", "2"},
		"absent":     nil,
		"s.x":        nil, // a key on a scalar
		"s[0]":       nil, // an index on a scalar
		"m[0]":       nil, // an index on a mapping
		"list.x":     nil, // a key on a sequence
		"s[*]":       nil,
	} {
		p, err := parsePath(in)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		nodes, err := p.Eval(root)
		if err != nil {
			t.Fatalf("%s: over the limit", in)
		}
		for _, n := range nodes {
			got = append(got, n.Text)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

// filter is a filter selector of terms.
func filter(cs ...term) selector {
	sel := selector{kind: selFilter, filter: cs}
	for _, c := range cs {
		sel.cost += c.cost()
	}
	return sel
}

// eq is the comparison of the path from @ with lit.
func eq(lit literal, current ...selector) term {
	return term{current: current, lit: lit}
}

// has is the query that tests the path from @ selects a node.
func has(current ...selector) term {
	return term{current: current, query: true}
}

// hasNot is the query that tests the path from @ selects none.
func hasNot(current ...selector) term {
	return term{current: current, query: true, not: true}
}

func str(s string) literal { return literal{typ: TypeString, str: s} }

func num(s string) literal {
	d, ok := parseDecimal(s)
	if !ok {
		panic(s)
	}
	f, _ := strconv.ParseFloat(s, 64)
	return literal{typ: TypeNumber, num: d, text: s, float: strings.ContainsAny(s, ".eE"), f: f}
}

// numWritten is the literal a path writes as text, whose value is the
// number value, written another way.
func numWritten(text, value string) literal {
	l := num(text)
	l.num = num(value).num
	return l
}

var (
	litTrue  = literal{typ: TypeBool, b: true}
	litFalse = literal{typ: TypeBool}
	litNull  = literal{typ: TypeNull}
)

func TestParseFilter(t *testing.T) {
	for in, want := range map[string][]selector{
		"a[?@.key == 'value']":                    {name("a"), filter(eq(str("value"), name("key")))},
		`a[?@.key == "value"]`:                    {name("a"), filter(eq(str("value"), name("key")))},
		"a[?@.a.b == 'v']":                        {name("a"), filter(eq(str("v"), name("a"), name("b")))},
		"a[?@['k.x'] == 'v']":                     {name("a"), filter(eq(str("v"), name("k.x")))},
		"a[?@.args[0] == 'x']":                    {name("a"), filter(eq(str("x"), name("args"), index(0)))},
		"a[?@[-1] == 'x']":                        {name("a"), filter(eq(str("x"), index(-1)))},
		"a[?@ == 80]":                             {name("a"), filter(eq(num("80")))},
		"a[?'api' == @.name]":                     {name("a"), filter(eq(str("api"), name("name")))},
		"a[?@.name-x == 'v']":                     {name("a"), filter(eq(str("v"), name("name-x")))},
		"a[?@.a == 'x' && @.b == 1]":              {name("a"), filter(eq(str("x"), name("a")), eq(num("1"), name("b")))},
		"a[?@.a=='x'&&@.b==1]":                    {name("a"), filter(eq(str("x"), name("a")), eq(num("1"), name("b")))},
		"a[?  @.a  ==  'x'  ]":                    {name("a"), filter(eq(str("x"), name("a")))},
		"a[?@.n == -1.5e+3]":                      {name("a"), filter(eq(numWritten("-1.5e+3", "-1500"), name("n")))},
		"a[?@.n == -0]":                           {name("a"), filter(eq(numWritten("-0", "0"), name("n")))},
		"a[?@.n == 0.0E-2]":                       {name("a"), filter(eq(numWritten("0.0E-2", "0"), name("n")))},
		"a[?@.b == true]":                         {name("a"), filter(eq(litTrue, name("b")))},
		"a[?@.b == false]":                        {name("a"), filter(eq(litFalse, name("b")))},
		"a[?@.b == null]":                         {name("a"), filter(eq(litNull, name("b")))},
		"a[?null == @.b]":                         {name("a"), filter(eq(litNull, name("b")))},
		`a[?@.s == 'it\'s é']`:                    {name("a"), filter(eq(str("it's é"), name("s")))},
		"a[?@.s == '']":                           {name("a"), filter(eq(str(""), name("s")))},
		"a[?@.s == ']'].b":                        {name("a"), filter(eq(str("]"), name("s"))), name("b")},
		"$[?@.x == 1][?@.y == 2]":                 {filter(eq(num("1"), name("x"))), filter(eq(num("2"), name("y")))},
		"a[?@.n == 1e999999999999]":               {name("a"), filter(eq(num("1e999999999999"), name("n")))},
		"a[?@.n == 1e-1000000000000]":             {name("a"), filter(eq(numWritten("1e-1000000000000", "0.1e-999999999999"), name("n")))},
		"a[?@.n == 1e1000000000000]":              {name("a"), filter(eq(num("1e1000000000000"), name("n")))},
		"a[?@.n == 0.1e-999999999999]":            {name("a"), filter(eq(numWritten("0.1e-999999999999", "1e-1000000000000"), name("n")))},
		"a[?@ .b == 1]":                           {name("a"), filter(eq(num("1"), name("b")))},
		"a[?@.a ['b'] [0] == 1]":                  {name("a"), filter(eq(num("1"), name("a"), name("b"), index(0)))},
		"a[ ?@.b == 1 ]":                          {name("a"), filter(eq(num("1"), name("b")))},
		"a[ 0 ]":                                  {name("a"), index(0)},
		"a[ 'k' ][ * ]":                           {name("a"), name("k"), wild},
		"$.a[?@.b == 'kilo']":                     {name("a"), filter(eq(str("kilo"), name("b")))},
		"a[?@.b]":                                 {name("a"), filter(has(name("b")))},
		"a[?@]":                                   {name("a"), filter(has())},
		"a[?!@.b]":                                {name("a"), filter(hasNot(name("b")))},
		"a[? ! @ .b ]":                            {name("a"), filter(hasNot(name("b")))},
		"a[?@.b && !@.c[1]]":                      {name("a"), filter(has(name("b")), hasNot(name("c"), index(1)))},
		"a[?@.b == 1 && @.c]":                     {name("a"), filter(eq(num("1"), name("b")), has(name("c")))},
		"a[?@[*]]":                                {name("a"), filter(has(wild))},
		"a[?@.tags[?@ == 'docker']]":              {name("a"), filter(has(name("tags"), filter(eq(str("docker")))))},
		"a[?@.ports[?@.port == 6443]].to":         {name("a"), filter(has(name("ports"), filter(eq(num("6443"), name("port"))))), name("to")},
		"a[?@.x[*][?!@.y && @ == 1]]":             {name("a"), filter(has(name("x"), wild, filter(hasNot(name("y")), eq(num("1")))))},
		"a[?@[?@[?@[?@ == 1]]]]":                  {name("a"), filter(has(filter(has(filter(has(filter(eq(num("1")))))))))},
		"spec.containers[?@.name == 'api'].image": {name("spec"), name("containers"), filter(eq(str("api"), name("name"))), name("image")},
	} {
		got, err := parsePath(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if !reflect.DeepEqual(got.sels, want) {
			t.Errorf("%s: got %+v, want %+v", in, got.sels, want)
		}
	}
}

// Each path is a planted break of the filter grammar: a construct of RFC
// 9535's filters outside the equality subset, or a malformed literal. The
// refusal names the construct and the column where it starts.
func TestParseFilterRefuses(t *testing.T) {
	for in, want := range map[string]string{
		"a[?@.b || @.c == 1]":          `column 8: || is not supported in a filter; only && joins terms`,
		"a[?@.b == False]":             `column 11: write false in lower case`,
		"a[?@.b == true1]":             `column 11: expected @ or a literal in the filter but found true1; quote a string`,
		"a[?@.b":                       `column 7: expected ] but the path ends`,
		"a[?@.b ":                      `column 8: expected ] but the path ends`,
		"a[?@.b == 'x' || @.c == 'y']": `column 15: || is not supported in a filter; only && joins terms`,
		"a[?(@.b == 'kilo')]":          `column 4: parentheses are not supported in a filter; join terms with &&`,
		"a[?@.b != 'x']":               `column 8: operator != is not supported in a filter; only == is`,
		"a[?@.b < 1]":                  `column 8: operator < is not supported in a filter; only == is`,
		"a[?@.b <= 1]":                 `column 8: operator <= is not supported in a filter; only == is`,
		"a[?@.b > 1]":                  `column 8: operator > is not supported in a filter; only == is`,
		"a[?@.b >= 1]":                 `column 8: operator >= is not supported in a filter; only == is`,
		"a[?@.b = 1]":                  `column 8: write == to compare, not =`,
		"a[?@.b 'x']":                  `column 8: expected == but found '\''`,
		"a[?'x']":                      `column 7: expected == but found ']'`,
		"a[?'x'":                       `column 7: expected == but the path ends`,
		"a[?@.b == $.x]":               `column 11: $ is not supported in a filter; a comparison starts its path from the member, @`,
		"a[?$.x == 1]":                 `column 4: $ is not supported in a filter`,
		"a[?length(@.b) == 1]":         `column 4: function length() is not supported in a filter`,
		"a[?@.b == match(@.c)]":        `column 11: function match() is not supported in a filter`,
		"a[?@.b == @.c]":               `column 11: a filter compares a path from @ with a literal, not with another path`,
		"a[?@ == @]":                   `column 9: a filter compares a path from @ with a literal, not with another path`,
		"a[?1 == 1]":                   `column 9: a filter compares a path from @ with a literal, not two literals`,
		"a[?@[*] == 1]":                `column 6: [*] selects many nodes, and a comparison takes one; after @ write only .key, ['key'] or [n], or leave out the == to test that the path selects a node`,
		"a[?1 == @.b[*]]":              `column 13: [*] selects many nodes, and a comparison takes one`,
		"a[?@.b[?@.c == 1] == 1]":      `column 8: a filter after @ selects many nodes, and a comparison takes one; leave out the == to test that the path selects a node`,
		"a[?@.b[*].c[?@ == 1] == 1]":   `column 8: [*] selects many nodes`,
		"a[?!@.b == 1]":                `column 4: ! takes a path from @ alone, not a comparison`,
		"a[?!(@.b == 1)]":              `column 5: parentheses are not supported in a filter; ! takes a path from @, such as !@.key`,
		"a[?!'x']":                     `column 4: ! takes a path from @, such as !@.key, and tests that it selects nothing`,
		"a[?!":                         `column 4: ! takes a path from @`,
		"a[?!!@.b]":                    `column 4: ! takes a path from @`,
		"a[?@.b == !@.c]":              `column 11: ! is not supported in a comparison`,
		"a[?!@.b 'x']":                 `column 4: ! takes a path from @ alone, not a comparison`,
		"a[?@.b[?@.c]":                 `column 13: expected ] but the path ends`,
		"a[?@.b[?@ == 1 || @ == 2]]":   `column 16: || is not supported in a filter`,
		"a[?@.b[?$.c]]":                `column 9: $ is not supported in a filter`,
		"a[?@.b[?@.c[1:2]]]":           `column 14: slices are not supported`,
		"a[?@..b == 1]":                `column 6: recursive descent (..) is not supported`,
		"a[?@.* == 1]":                 `column 6: write [*] for every member, not .*`,
		"a[?@.b[1:2] == 1]":            `column 9: slices are not supported`,
		"a[?@.b == True]":              `column 11: write true in lower case`,
		"a[?@.b == NULL]":              `column 11: write null in lower case`,
		"a[?@.b == api]":               `column 11: expected @ or a literal in the filter but found api; quote a string`,
		"a[?@.b == zeta]":              `column 11: expected @ or a literal in the filter but found zeta; quote a string`,
		"a[?@.b == Alpha]":             `column 11: expected @ or a literal in the filter but found Alpha; quote a string`,
		"a[?@.b == Zed]":               `column 11: expected @ or a literal in the filter but found Zed; quote a string`,
		"a[?@.b == `x`]":               "column 11: expected @ or a literal in the filter but found '`'",
		"a[?@.b == {x}]":               `column 11: expected @ or a literal in the filter but found '{'`,
		"a[?@.b == [x]]":               `column 11: expected @ or a literal in the filter but found '['`,
		"a[?@.b == +1]":                `column 11: expected @ or a literal in the filter but found '+'`,
		"a[?@.b == .5]":                `column 11: expected @ or a literal in the filter but found '.'`,
		"a[?@.b == 01]":                `column 11: a number has no leading zero`,
		"a[?@.b == -01]":               `column 11: a number has no leading zero`,
		"a[?@.b == -]":                 `column 11: expected digits after -`,
		"a[?@.b == -":                  `column 11: expected digits after -`,
		"a[?@.b == 1.":                 `column 13: expected digits after the . of a number`,
		"a[?@.b == 1e":                 `column 13: expected digits in the exponent of a number`,
		"a[?@.b == true":               `column 15: expected ] but the path ends`,
		"a[?@.b == 1.]":                `column 13: expected digits after the . of a number`,
		"a[?@.b == 1.e3]":              `column 13: expected digits after the . of a number`,
		"a[?@.b == 1e]":                `column 13: expected digits in the exponent of a number`,
		"a[?@.b == 1e+]":               `column 14: expected digits in the exponent of a number`,
		"a[?@.b == 'x":                 `column 11: unterminated quoted string`,
		`a[?@.b == '\q']`:              `column 12: unsupported escape \q in a single-quoted string`,
		`a[?@.b == "\'"]`:              `column 12: unsupported escape \' in a double-quoted string`,
		"a[?@.b == 'x'":                `column 14: expected ] but the path ends`,
		"a[?@.b == 'x' @.c]":           `column 15: expected && or ] after a comparison but found '@'`,
		"a[?@.b == 1, ?@.c == 2]":      `column 12: expected && or ] after a comparison but found ','`,
		"a[?@.b == 1 &&]":              `column 15: expected @ or a literal in the filter but found ']'`,
		"a[?]":                         `column 4: expected @ or a literal in the filter but found ']'`,
		"a[?":                          `column 4: expected @ or a literal in the filter but the path ends`,
		"a[?@.b ==":                    `column 10: expected @ or a literal in the filter but the path ends`,
		"a[?@.b == 1]x":                `column 13: expected . or [ but found 'x'`,
		"a[?@.b == 1 && @.c == 'x'":    `column 26: expected ] but the path ends`,
		"containers[?@.name != 'api']": `path "containers[?@.name != 'api']": column 20: operator != is not supported in a filter; only == is`,
	} {
		_, err := parsePath(in)
		if err == nil {
			t.Errorf("%q parsed, want %s", in, want)
			continue
		}
		prefix := `path ` + strconv.Quote(in) + `: `
		if !strings.HasPrefix(err.Error(), prefix) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %q, want %q", in, err, want)
		}
	}
}

func TestParseDecimal(t *testing.T) {
	for in, want := range map[string]decimal{
		"0":       {},
		"-0":      {},
		"0.000":   {},
		"0e99":    {},
		"1":       {digits: "1", exp: "1"},
		"10":      {digits: "1", exp: "2"},
		"1000":    {digits: "1", exp: "4"},
		"1e3":     {digits: "1", exp: "4"},
		"1E+3":    {digits: "1", exp: "4"},
		"1e003":   {digits: "1", exp: "4"},
		"10e2":    {digits: "1", exp: "4"},
		"1000.00": {digits: "1", exp: "4"},
		"0.1":     {digits: "1", exp: "0"},
		"1e-1":    {digits: "1", exp: "0"},
		".1":      {digits: "1", exp: "0"},
		"0.001":   {digits: "1", exp: "-2"},
		"123.45":  {digits: "12345", exp: "3"},
		"-1.5":    {neg: true, digits: "15", exp: "1"},
		"+1.5":    {digits: "15", exp: "1"},
		"007.5":   {digits: "75", exp: "1"},
		"1.":      {digits: "1", exp: "1"},
		// A zero is zero whatever its exponent, and any other exponent is
		// kept exactly, however long.
		"0e1000000000000000":            {},
		"-0.0E-99999999999999999999":    {},
		"1e999999999999999":             {digits: "1", exp: "1000000000000000"},
		"1e999999999999999999":          {digits: "1", exp: "1000000000000000000"},
		"10e999999999999999999":         {digits: "1", exp: "1000000000000000001"},
		"0.001e1000000000000000000":     {digits: "1", exp: "999999999999999998"},
		"0.001e1000000000000000002":     {digits: "1", exp: "1000000000000000000"},
		"1e-1000000000000000000":        {digits: "1", exp: "-999999999999999999"},
		"0.01e-999999999999999999":      {digits: "1", exp: "-1000000000000000000"},
		"99e9999999999999999999999999":  {digits: "99", exp: "10000000000000000000000001"},
		"1e1234567890123456788":         {digits: "1", exp: "1234567890123456789"},
		"-5e-9999999999999999999999999": {neg: true, digits: "5", exp: "-9999999999999999999999998"},
	} {
		got, ok := parseDecimal(in)
		if !ok || got != want {
			t.Errorf("%s: got %+v %v, want %+v", in, got, ok, want)
		}
	}
	// The planted breaks: text that is no decimal.
	for _, in := range []string{"", "-", ".", "e3", "1e", "1e+", "1x", "1.2.3", "inf", "nan", "0x1F", "1_000"} {
		if got, ok := parseDecimal(in); ok {
			t.Errorf("%q: got %+v, want no decimal", in, got)
		}
	}
}

// A number scalar's value, read as its format reads it.
func TestNumberOf(t *testing.T) {
	for in, want := range map[string]string{
		"8080":                    "8080",
		"8_080":                   "8080", // TOML and YAML separators
		"0x1F90":                  "8080", // TOML and YAML hexadecimal
		"0o17":                    "15",   // TOML and YAML octal
		"017":                     "15",   // YAML 1.1 octal, as yaml.v3 reads it
		"0b101":                   "5",    // TOML and YAML binary
		"-0x1F":                   "-31",  // YAML only
		"+12":                     "12",   // TOML and YAML
		"8.08e3":                  "8080", // every format
		"8080.0":                  "8080",
		"-0":                      "0",
		"18446744073709551615":    "18446744073709551615",
		"18446744073709551616":    "18446744073709551616",
		"9223372036854775807":     "9223372036854775807",
		"-9223372036854775808":    "-9223372036854775808",
		"12345678901234567890123": "12345678901234567890123",
		"0b+101":                  "5", // yaml.v3 parses what follows 0b with its sign
		"0b-101":                  "-5",
		"0o+17":                   "15",
		"0o-17":                   "-15",
		"0xFFFFFFFFFFFFFFFF":      "18446744073709551615", // YAML: above int64, through ParseUint
	} {
		got, ok := numberOf(in)
		w, _ := parseDecimal(want)
		if !ok || got != w {
			t.Errorf("%s: got %+v %v, want %s", in, got, ok, want)
		}
	}
	for _, in := range []string{"inf", "+inf", "-nan", ".inf", "-.Inf", ".NaN", "-0o-17", "0b2"} {
		if got, ok := numberOf(in); ok {
			t.Errorf("%s: got %+v, want no value", in, got)
		}
	}
}

// The planted breaks: a string and a number one byte past maxLiteral. An
// escape counts as the byte it decodes to.
func TestFilterLiteralLimit(t *testing.T) {
	for _, c := range []struct{ lit, want string }{
		{"'" + strings.Repeat("x", MaxLiteral) + "'", ""},
		{"'" + strings.Repeat(`\n`, MaxLiteral) + "'", ""},
		{"'" + strings.Repeat("x", MaxLiteral+1) + "'", "column 11: a string in a filter holds more than 2048 bytes, the limit"},
		{`"` + strings.Repeat("é", MaxLiteral/2) + `x"`, "column 11: a string in a filter holds more than 2048 bytes, the limit"},
		{"1" + strings.Repeat("0", MaxLiteral-1), ""},
		{"1" + strings.Repeat("0", MaxLiteral), "column 11: a number in a filter is written in more than 2048 bytes, the limit"},
		{"-0." + strings.Repeat("0", MaxLiteral-4) + "1", ""},
		{"-0." + strings.Repeat("0", MaxLiteral-3) + "1", "column 11: a number in a filter is written in more than 2048 bytes, the limit"},
	} {
		_, err := parsePath("a[?@.b == " + c.lit + "]")
		if c.want == "" {
			if err != nil {
				t.Errorf("a literal of %d bytes: %v", len(c.lit), err)
			}
			continue
		}
		extracttest.WantError(t, err, c.want)
	}
}

// The planted breaks: one comparison past maxComparisons, and a filter over
// more members than maxFilterBytes allows. Each comparison looks a key of
// maxLiteral bytes up and compares a literal of 565, so testing a member
// costs 200000 bytes and the limit comes at 20000 members, which cost
// maxFilterBytes exactly: the planted break >= refuses them. Dear
// comparisons keep the members few; TestFilterLimitsAtTheCheapestCost
// reaches the limit with the cheapest.
func TestFilterLimits(t *testing.T) {
	if _, err := parsePath(comparisons(MaxComparisons)); err != nil {
		t.Errorf("%d comparisons: %v", MaxComparisons, err)
	}
	_, err := parsePath(comparisons(MaxComparisons + 1))
	extracttest.WantError(t, err, fmt.Sprintf("column %d: a filter joins more than 64 terms, the limit", 4+10*MaxComparisons))

	dear := "@['" + strings.Repeat("k", MaxLiteral) + "'] == '" + strings.Repeat("v", 565) + "'"
	filterAtTheLimit(t, "a[?"+strings.Repeat(dear+" && ", MaxComparisons-1)+dear+"]", 20000)
}

// At the limit with the cheapest comparisons, @ == 1 on every member, the
// filter tests the most members, 64 times each: 0.8 s plain, and over 60 s
// under -race, so make slow runs it.
func TestFilterLimitsAtTheCheapestCost(t *testing.T) {
	slowOnly(t)
	filterAtTheLimit(t, comparisons(MaxComparisons), 242248)
}

// comparisons is a filter of n comparisons, @ == 1 and then @ == 2, which
// every member of 1 tests in full.
func comparisons(n int) string {
	return "a[?" + strings.Repeat("@ == 1 && ", n-1) + "@ == 2]"
}

// filterAtTheLimit evaluates the filter of path over a list of as many
// members as maxFilterBytes allows, want of them, and refuses one more.
func filterAtTheLimit(t *testing.T, path string, want int) {
	t.Helper()
	p, err := parsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	one := &Node{Type: TypeNumber, Text: "1", Line: 1}
	list := &Node{Shape: Sequence}
	for range MaxFilterBytes / p.sels[1].cost {
		list.Items = append(list.Items, one)
	}
	if len(list.Items) != want {
		t.Fatalf("%d members at the limit, want %d", len(list.Items), want)
	}
	root := NewMapping(1)
	root.Set("a", list)
	if got, err := p.Eval(root); err != nil || len(got) != 0 {
		t.Fatalf("at the limit: %d nodes, %v", len(got), err)
	}
	list.Items = append(list.Items, one)
	_, err = Source{File: "f", Limit: DefaultMaxBytes}.Values(p, root)
	msg := "f: path " + Quote(p.text) + ": its filters would hash and compare more than 4000000000 bytes, the limit; narrow the path before the filter, or compare fewer or shorter keys and literals"
	if err == nil || err.Error() != msg {
		t.Errorf("error of %d bytes %.300q, want %q", len(fmt.Sprint(err)), fmt.Sprint(err), msg)
	}
}

// The filter work refusal quotes the first maxQuote bytes of the path, which
// can be as long as the configuration: the path of TestFilterLimits is
// 168 KB. The planted break is the message quoting all of it.
func TestFilterWorkMessageQuotesAShortPartOfThePath(t *testing.T) {
	dear := "@['" + strings.Repeat("k", MaxLiteral) + "'] == '" + strings.Repeat("v", 565) + "'"
	p, err := parsePath("a[?" + strings.Repeat(dear+" && ", MaxComparisons-1) + dear + "]")
	if err != nil {
		t.Fatal(err)
	}
	list := &Node{Shape: Sequence}
	one := &Node{Type: TypeNumber, Text: "1", Line: 1}
	for range MaxFilterBytes/p.sels[1].cost + 1 {
		list.Items = append(list.Items, one)
	}
	root := NewMapping(1)
	root.Set("a", list)
	_, err = Source{File: "f", Limit: DefaultMaxBytes}.Values(p, root)
	want := `f: path "a[?@['` + strings.Repeat("k", maxQuote-6) + `"...: its filters would hash and compare more than 4000000000 bytes`
	if err == nil || !strings.HasPrefix(err.Error(), want) || len(err.Error()) > 4*maxQuote+len(ErrFilterWork.Error()) {
		t.Errorf("error of %d bytes %.300q, want one that starts %q", len(fmt.Sprint(err)), fmt.Sprint(err), want)
	}
}

// A filter is charged, for each member it tests, the bytes its keys hash
// and its literals compare, and stepBytes for each comparison and each step
// after @, which is what the work of one costs beside its bytes.
func TestFilterCost(t *testing.T) {
	long := strings.Repeat("k", MaxLiteral)
	for in, want := range map[string]int64{
		"a[?@ == 1]":                           StepBytes + 2,
		"a[?@ == 1.25e3]":                      StepBytes + 4,
		"a[?@.ab == 'xyz']":                    StepBytes + 2 + StepBytes + 3,
		"a[?@[0] == true]":                     2 * StepBytes,
		"a[?@['" + long + "'] == null]":        2*StepBytes + MaxLiteral,
		"a[?@.a.b == '' && @[-1] == 'x']":      3*StepBytes + 2 + 2*StepBytes + 1,
		"a[?@.ab]":                             StepBytes,
		"a[?!@.ab.cd[?@ == 'xyz']]":            StepBytes,
		"a[?@.ab && @.c == 1]":                 StepBytes + 2*StepBytes + 2 + 1,
		"a[?'" + long + "' == @." + long + "]": 2*StepBytes + 2*MaxLiteral,
	} {
		p, err := parsePath(in)
		if err != nil {
			t.Fatalf("%.40s: %v", in, err)
		}
		if got := p.sels[1].cost; got != want {
			t.Errorf("%.40s: cost %d, want %d", in, got, want)
		}
	}
}

// The planted breaks: a key after @ one byte past maxLiteral, written after
// a dot and in brackets. A key is hashed on every member, as a literal is
// compared.
func TestFilterKeyLimit(t *testing.T) {
	for _, c := range []struct{ key, want string }{
		{"." + strings.Repeat("k", MaxLiteral), ""},
		{"['" + strings.Repeat("k", MaxLiteral) + "']", ""},
		{"." + strings.Repeat("k", MaxLiteral+1), "column 5: a key in a filter holds more than 2048 bytes, the limit"},
		{"['" + strings.Repeat("k", MaxLiteral+1) + "']", "column 5: a key in a filter holds more than 2048 bytes, the limit"},
		{".a['" + strings.Repeat("é", MaxLiteral/2) + "x']", "column 7: a key in a filter holds more than 2048 bytes, the limit"},
	} {
		_, err := parsePath("a[?@" + c.key + " == 1]")
		if c.want == "" {
			if err != nil {
				t.Errorf("a key of %d bytes: %v", len(c.key), err)
			}
			continue
		}
		extracttest.WantError(t, err, c.want)
	}
}

// Filters nest MaxFilterDepth deep and no deeper: the planted break is the
// depth test removed, after which a path of nested filters as long as the
// configuration recurses once for each. The refusal comes at the filter
// past the limit, so a far deeper path is refused at the same column.
func TestFilterDepthLimit(t *testing.T) {
	nested := func(depth int) string {
		return "a" + strings.Repeat("[?@", depth) + " == 1" + strings.Repeat("]", depth)
	}
	if _, err := parsePath(nested(MaxFilterDepth)); err != nil {
		t.Errorf("filters %d deep: %v", MaxFilterDepth, err)
	}
	want := fmt.Sprintf("column %d: filters nest more than %d deep, the limit", 3+3*MaxFilterDepth, MaxFilterDepth)
	for _, depth := range []int{MaxFilterDepth + 1, 100000} {
		_, err := parsePath(nested(depth))
		extracttest.WantError(t, err, want)
	}
}

// A query is charged StepBytes and its key for each step it takes, so a
// query whose steps fan out through shared nodes stops at MaxFilterBytes.
// Here 24 levels of a sequence that holds the level below twice, the shape
// YAML aliases build, give 2^25 steps down, about twice the 15.6 million
// that MaxFilterBytes pays for, and no way down ends in the key z. The
// planted break is a query that charges nothing, which walks them all and
// selects nothing. Under -race the walk to the limit takes about a minute,
// so it runs in make slow, as TestQueryChargesItsSteps, which pins the
// charge itself, does.
func TestQueryWorkIsBounded(t *testing.T) {
	slowOnly(t)
	level := &Node{Shape: Sequence, Items: []*Node{{Text: "1"}, {Text: "1"}}}
	for range 24 {
		level = &Node{Shape: Sequence, Items: []*Node{level, level}}
	}
	root := NewMapping(1)
	root.Set("a", &Node{Shape: Sequence, Items: []*Node{level}})
	p, err := parsePath("a[?@" + strings.Repeat("[*]", 24) + ".z]")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Eval(root); !errors.Is(err, ErrFilterWork) {
		t.Fatalf("got %v, want the filter work refusal", err)
	}
}

// A filter inside a query charges its cost for each member it tests,
// against the same total as the filter of the path. The outer list holds
// k references to one mapping whose list b holds 100 members, and the inner
// filter's 64 terms cost 200000 bytes as in TestFilterLimits, so the
// limit falls at an exact k: k members are tested and k+1 refused. The
// planted break is the inner filter charging nothing, which the k+1 pass.
func TestNestedFilterWorkIsBounded(t *testing.T) {
	dear := "@['" + strings.Repeat("k", MaxLiteral) + "'] == '" + strings.Repeat("v", 565) + "'"
	p, err := parsePath("a[?@.b[?" + strings.Repeat(dear+" && ", MaxComparisons-1) + dear + "]]")
	if err != nil {
		t.Fatal(err)
	}
	inner := p.sels[1].filter[0].current[1].cost
	if inner != 200000 {
		t.Fatalf("the inner filter costs %d, want 200000", inner)
	}
	member := NewMapping(1)
	list := &Node{Shape: Sequence}
	for range 100 {
		list.Items = append(list.Items, &Node{Type: TypeNumber, Text: "1", Line: 1})
	}
	member.Set("b", list)
	// For each member: the query's term, its step .b, and 100 inner tests.
	per := p.sels[1].cost + StepBytes + 1 + 100*inner
	outer := &Node{Shape: Sequence}
	for range MaxFilterBytes / per {
		outer.Items = append(outer.Items, member)
	}
	root := NewMapping(1)
	root.Set("a", outer)
	if got, err := p.Eval(root); err != nil || len(got) != 0 {
		t.Fatalf("%d members at the limit: %d nodes, %v", len(outer.Items), len(got), err)
	}
	outer.Items = append(outer.Items, member)
	if _, err := p.Eval(root); !errors.Is(err, ErrFilterWork) {
		t.Fatalf("one member past the limit: got %v, want the filter work refusal", err)
	}
}

// A step of a query charges StepBytes and the bytes of its key against
// the filter work left before it is taken: work left that pays for the
// step takes it, and one byte less refuses it. TestQueryChargesItsSteps
// pins the same charge over 1.5 million members in make slow; this test
// starts the meter at the limit's edge, so make test and the mutation run
// it. Planted break: a step charged StepBytes less its key, which took the
// step it could not pay for.
func TestQueryStepChargeAtTheLimit(t *testing.T) {
	n := NewMapping(1)
	n.Set("key", &Node{Type: TypeNumber, Text: "1", Line: 1})
	sels := []selector{{kind: selName, name: "key"}}
	left := meter(MaxFilterBytes - StepBytes - len("key"))
	short := left + 1 // a step charges the meter, so take it before one does
	if found, err := left.exists(n, sels); err != nil || !found {
		t.Errorf("the step's cost left: found %v, %v; want the key found", found, err)
	}
	if found, err := short.exists(n, sels); !errors.Is(err, ErrFilterWork) {
		t.Errorf("a byte short: found %v, %v; want the filter work refusal", found, err)
	}
}

// A query charges StepBytes and the bytes of its key for each step it
// takes, on top of the StepBytes of its term, so a query whose key holds
// MaxLiteral bytes costs 2560 bytes a member and the limit falls at an
// exact count: that many scalar members pass, one more is refused. The
// planted breaks: a step charged StepBytes less its key, which never
// reaches the limit, and a step charged nothing. Its 1.5 million members
// took 8.8 s under -race with coverage on the build node, so it runs in
// make slow.
func TestQueryChargesItsSteps(t *testing.T) {
	slowOnly(t)
	key := strings.Repeat("k", MaxLiteral)
	p, err := parsePath("a[?@['" + key + "']]")
	if err != nil {
		t.Fatal(err)
	}
	per := int64(StepBytes + StepBytes + MaxLiteral)
	one := &Node{Type: TypeNumber, Text: "1", Line: 1}
	list := &Node{Shape: Sequence}
	for range MaxFilterBytes / per {
		list.Items = append(list.Items, one)
	}
	if len(list.Items) != 1562500 {
		t.Fatalf("%d members at the limit, want 1562500", len(list.Items))
	}
	root := NewMapping(1)
	root.Set("a", list)
	if got, err := p.Eval(root); err != nil || len(got) != 0 {
		t.Fatalf("at the limit: %d nodes, %v", len(got), err)
	}
	list.Items = append(list.Items, one)
	if _, err := p.Eval(root); !errors.Is(err, ErrFilterWork) {
		t.Fatalf("one member past the limit: got %v, want the filter work refusal", err)
	}
}
