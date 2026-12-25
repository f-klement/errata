package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// oldNode and oldPair are Node and Pair as they were read before #424,
// each level through strict, the reference treeReader is held to.
type oldNode struct {
	Line   int       `json:"line"`
	Scalar *string   `json:"scalar,omitempty"`
	Map    []oldPair `json:"map,omitempty"`
	List   []oldNode `json:"list,omitempty"`
}

type oldPair struct {
	Key   string  `json:"key"`
	Value oldNode `json:"value"`
}

func (n *oldNode) UnmarshalJSON(data []byte) error {
	type plain oldNode
	if err := strict(data, (*plain)(n), "line"); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	if len(m) != 2 {
		return errors.New("a node holds line and exactly one of scalar, map and list")
	}
	return nil
}

func (p *oldPair) UnmarshalJSON(data []byte) error {
	type plain oldPair
	return strict(data, (*plain)(p), "key", "value")
}

// oldValue is Value with its data read as before #424, so the place
// encoding/json writes into an error on the way up is compared too.
type oldValue struct {
	Text       *string  `json:"text,omitempty"`
	File       string   `json:"file"`
	Line       int      `json:"line"`
	NotLiteral bool     `json:"not_literal,omitempty"`
	Key        *string  `json:"key,omitempty"`
	Condition  *string  `json:"condition,omitempty"`
	Data       *oldNode `json:"data,omitempty"`
}

func (v *oldValue) UnmarshalJSON(data []byte) error {
	type plain oldValue
	return strict(data, (*plain)(v), "file", "line")
}

// refusal is an error as the comparison reads it: its text, and for a type
// error each of its fields, with the old types' names written as the new
// ones'.
func refusal(err error) string {
	if err == nil {
		return "<nil>"
	}
	news := strings.NewReplacer("wire.oldNode", "wire.Node", "wire.oldPair", "wire.Pair")
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return news.Replace(fmt.Sprintf("%s (value %s, type %v, offset %d, struct %s, field %s)", err, te.Value, te.Type, te.Offset, te.Struct, te.Field))
	}
	return news.Replace(err.Error())
}

// sameAsStrict says how data decodes differently as a Node, a Pair and a
// Value's data than it did through strict, "" when it decodes the same: the
// same refusal, or for one both take the same value.
func sameAsStrict(data []byte) string {
	var n Node
	var on oldNode
	if d := sameDecode(data, &n, &on); d != "" {
		return "as a node: " + d
	}
	var p Pair
	var op oldPair
	if d := sameDecode(data, &p, &op); d != "" {
		return "as a pair: " + d
	}
	reply := []byte(`{"file": "a", "line": 1, "data": ` + string(data) + `}`)
	if !json.Valid(reply) {
		return ""
	}
	var v Value
	var ov oldValue
	if d := sameDecode(reply, &v, &ov); d != "" {
		return "as a value's data: " + d
	}
	return ""
}

// sameDecode decodes data into v and old and says how they differ, "" when
// they do not.
func sameDecode(data []byte, v, old any) string {
	err, oldErr := json.Unmarshal(data, v), json.Unmarshal(data, old)
	if got, want := refusal(err), refusal(oldErr); got != want {
		return fmt.Sprintf("got %s, strict gave %s", got, want)
	}
	if err != nil {
		return ""
	}
	if want := fromOld(old); !reflect.DeepEqual(v, want) {
		got, _ := json.Marshal(v)
		return fmt.Sprintf("decoded %s, strict %+v", got, want)
	}
	return ""
}

// fromOld is old, a pointer to an old type, as a pointer to the new one.
func fromOld(old any) any {
	switch o := old.(type) {
	case *oldNode:
		n := nodeFromOld(*o)
		return &n
	case *oldPair:
		return &Pair{Key: o.Key, Value: nodeFromOld(o.Value)}
	}
	o := old.(*oldValue)
	v := Value{Text: o.Text, File: o.File, Line: o.Line, NotLiteral: o.NotLiteral, Key: o.Key, Condition: o.Condition}
	if o.Data != nil {
		n := nodeFromOld(*o.Data)
		v.Data = &n
	}
	return &v
}

// nodeFromOld is o as a Node, nil slices kept nil and empty ones empty.
func nodeFromOld(o oldNode) Node {
	n := Node{Line: o.Line, Scalar: o.Scalar}
	if o.Map != nil {
		n.Map = []Pair{}
		for _, p := range o.Map {
			n.Map = append(n.Map, Pair{Key: p.Key, Value: nodeFromOld(p.Value)})
		}
	}
	if o.List != nil {
		n.List = []Node{}
		for _, e := range o.List {
			n.List = append(n.List, nodeFromOld(e))
		}
	}
	return n
}

// treeGen writes node trees that are mostly well formed and now and then
// hold a fault of each kind strict refuses, or a null it lets through, at
// any level.
type treeGen struct{ r *rand.Rand }

// fault says whether to plant a fault here, one time in 25.
func (g treeGen) fault() bool { return g.r.IntN(25) == 0 }

// pick is one of vs.
func (g treeGen) pick(vs ...string) string { return vs[g.r.IntN(len(vs))] }

// odd is a value of the wrong JSON type for any member, or null.
func (g treeGen) odd() string {
	return g.pick(`null`, `true`, `1`, `1.5`, `-0`, `1e2`, `99999999999999999999`, `"s"`, `{}`, `{"line": 1}`, `[]`, `[1]`, `[{"line": 1, "scalar": "x"}]`)
}

// object writes members as an object, with now and then a member the
// level does not define, one written twice, one in another case, or one
// left out, in any order.
func (g treeGen) object(members [][2]string) string {
	if g.fault() && len(members) > 0 {
		members = append(members[:0:0], members...)
		i := g.r.IntN(len(members))
		switch g.r.IntN(4) {
		case 0:
			members = append(members[:i], members[i+1:]...)
		case 1:
			members = append(members, members[i])
		case 2:
			name := members[i][0]
			members[i][0] = g.pick(strings.ToUpper(name), strings.ToUpper(name[:1])+name[1:], strings.Replace(name, "s", "ſ", 1), strings.Replace(name, "k", "K", 1))
		case 3:
			members = append(members, [2]string{g.pick("x", "lines", "LINE ", ""), g.odd()})
		}
	}
	if g.fault() {
		g.r.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
	}
	var b strings.Builder
	b.WriteString("{")
	for i, m := range members {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(m[0]) + ": " + m[1])
	}
	b.WriteString("}")
	return b.String()
}

// value is v, or now and then a value of another type.
func (g treeGen) value(v string) string {
	if g.fault() {
		return g.odd()
	}
	return v
}

// node writes a node of at most depth levels.
func (g treeGen) node(depth int) string {
	if g.fault() {
		return g.odd()
	}
	members := [][2]string{{"line", g.value(strconv.Itoa(g.r.IntN(100)))}}
	kinds := 1
	if g.fault() {
		kinds = 2 * g.r.IntN(2)
	}
	for range kinds {
		k := g.r.IntN(3)
		if depth == 0 {
			k = 0
		}
		switch k {
		case 0:
			members = append(members, [2]string{"scalar", g.value(strconv.Quote(g.pick("", "x", "é", "\x00", "a\"b")))})
		case 1:
			members = append(members, [2]string{"map", g.value(g.list(depth, g.pair))})
		case 2:
			members = append(members, [2]string{"list", g.value(g.list(depth, g.node))})
		}
	}
	return g.object(members)
}

// pair writes a pair whose value is a node of at most depth levels.
func (g treeGen) pair(depth int) string {
	return g.object([][2]string{{"key", g.value(strconv.Quote(g.pick("k", "", "key")))}, {"value", g.node(depth)}})
}

// list writes up to three elements of at most depth-1 levels.
func (g treeGen) list(depth int, elem func(int) string) string {
	var es []string
	for range g.r.IntN(4) {
		es = append(es, elem(depth-1))
	}
	return "[" + strings.Join(es, ", ") + "]"
}

// A tree is read in one pass and refused exactly as strict refused it,
// level by level: the same error, with the same text, type, offset and
// place, for trees with every fault strict refuses at any level, and the
// same tree for one it takes. Planted breaks: the decode's error ahead of
// a name written twice (verdict); the members after a failed one decoded,
// so the last error is kept, not the first (object); a node's count of members unchecked; a null scalar
// refused; a type error's offset counted from the start of the input, not
// of its node (mistyped); a pair's value not required.
func TestTheTreeIsRefusedAsStrictDid(t *testing.T) {
	g := treeGen{rand.New(rand.NewPCG(424, 1))}
	refused := 0
	for i := range 4000 {
		data := []byte(g.node(4))
		if d := sameAsStrict(data); d != "" {
			t.Fatalf("case %d, %s: %s", i, data, d)
		}
		var n Node
		if json.Unmarshal(data, &n) != nil {
			refused++
		}
	}
	// Both kinds are met often: a generator that always faults would
	// compare refusals alone.
	if refused < 1000 || refused > 3000 {
		t.Fatalf("%d of 4000 trees refused, want both kinds often", refused)
	}
}

// FuzzTheTreeIsRefusedAsStrictDid holds treeReader to strict over any
// input, as a node, a pair and a value's data.
func FuzzTheTreeIsRefusedAsStrictDid(f *testing.F) {
	g := treeGen{rand.New(rand.NewPCG(424, 2))}
	for range 64 {
		f.Add([]byte(g.node(3)))
	}
	f.Add([]byte(`{"key": "k", "value": {"line": 1, "scalar": "x"}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		if d := sameAsStrict(data); d != "" {
			t.Fatalf("%q: %s", data, d)
		}
	})
}

// deepReply is an extract reply whose one value holds a tree of mapping
// nodes depth levels deep around a scalar of size bytes, as a plugin's
// `as: map` over nested maps returns it.
func deepReply(depth, size int) []byte {
	var b strings.Builder
	b.WriteString(`{"values": [{"file": "a", "line": 1, "data": `)
	for range depth {
		b.WriteString(`{"line": 1, "map": [{"key": "k", "value": `)
	}
	b.WriteString(`{"line": 2, "scalar": "` + strings.Repeat("x", size) + `"}`)
	b.WriteString(strings.Repeat(`}]}`, depth))
	b.WriteString(`}]}`)
	return []byte(b.String())
}

// readDeep decodes a deep reply and checks it holds the whole tree.
func readDeep(t *testing.T, data []byte, depth, size int) {
	t.Helper()
	var r ExtractReply
	if err := Decode(data, &r); err != nil {
		t.Fatal(err)
	}
	n := r.Values[0].Data
	for range depth {
		n = &n.Map[0].Value
	}
	if n.Scalar == nil || len(*n.Scalar) != size {
		t.Fatalf("the tree's leaf came back as %+v", n)
	}
}

// deepMemoryBound is how many times its own size a deep reply may
// allocate to decode. Measured on 2026-12-25 with Go 1.27.2 on amd64 for
// 999 levels around 10 KB, a reply of 55 KB: 33 times, 1.8 MB, against
// 10172 times, 560 MB, through strict level by level.
const deepMemoryBound = 64

// A reply nested 999 levels deep allocates a bounded multiple of its own
// size to decode, the tree read once rather than once for each level
// above it. Planted break: Node and Pair read through strict level by
// level, as before #424.
func TestADeepReplyCostsLinearMemory(t *testing.T) {
	const depth, size = 999, 10_000
	data := deepReply(depth, size)
	got := extracttest.Allocated(func() { readDeep(t, data, depth, size) })
	t.Logf("%d levels around %d bytes: %d bytes allocated for a reply of %d, %.1f times", depth, size, got, len(data), float64(got)/float64(len(data)))
	if got > deepMemoryBound*uint64(len(data)) {
		t.Fatalf("decoding a reply of %d bytes allocated %d, over %d times its size", len(data), got, deepMemoryBound)
	}
}

// A reply nested 999 levels deep takes CPU time linear in its size: at
// most a few times what a quarter of it takes, a quarter as deep around a
// quarter of the scalar. Planted break: Node and Pair read through strict
// level by level, as before #424.
func TestADeepReplyIsReadInLinearTime(t *testing.T) {
	read := func(depth, size int) func() {
		data := deepReply(depth, size)
		return func() { readDeep(t, data, depth, size) }
	}
	extracttest.WithinTime(t, 0, read(999, 10_000), read(250, 2_500))
}
