package rendered

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// keptField is one field of a predicted object that the object the predict
// was sent does not write: its path in errata's path grammar and every
// manager that owns it or a field below it.
type keptField struct {
	path   string
	owners []owner
}

// keptValues are the fields git cannot remove from the objects of objs, a
// predict's, that sel selects: each a field the object's managedFields
// give an owner and the object the predict was sent, among sent, does not
// write. An apply removes only the fields its own manager owns, so such a
// field outlives its removal from git. Each value is a record (keptFields)
// of the field's path and the managers that keep it, at the file the
// object came from, line 0, with the object and how each manager's claim
// ends as its origin. A rule filters by the managers: a controller such as
// kube-controller-manager writes fields by design that no chart writes.
func keptValues(sent []provider.File, objs []provider.Object, sel k8s.Object) ([]check.Value, error) {
	docs, err := sentObjects(sent)
	if err != nil {
		return nil, err
	}
	out := []check.Value{}
	for _, o := range objs {
		if !selects(sel, o) {
			continue
		}
		fields, err := keptIn(o, docs[o.File])
		if err != nil {
			return nil, fmt.Errorf("%s: %s, %s: %w", AppliedKey, o.File, objectName(o), err)
		}
		for _, f := range fields {
			rec := f.record(check.Location{File: o.File})
			out = append(out, check.Value{Text: rec.Show(check.ShownBytes), At: rec.At, Data: rec, Origin: keptOrigin(o, f.owners)})
		}
	}
	return out, nil
}

// keptFields are the keys of a kept field's record: the managers that keep
// it, each a mapping of its name, its operation (Apply or Update) and the
// subresource it wrote through, "" for the object itself; and the field's
// path in errata's path grammar.
var keptFields = []string{"managers", "path"}

// record is f as a value handed to assert whole, at at: a mapping of
// keptFields.
func (f keptField) record(at check.Location) *check.Data {
	scalar := func(s string) *check.Data { return &check.Data{Kind: check.DataScalar, Text: s, At: at} }
	managers := &check.Data{Kind: check.DataList, At: at}
	for _, ow := range f.owners {
		managers.Items = append(managers.Items, &check.Data{Kind: check.DataMap, At: at, Keys: []string{"name", "operation", "subresource"},
			Items: []*check.Data{scalar(ow.manager), scalar(ow.operation), scalar(ow.subresource)}})
	}
	return &check.Data{Kind: check.DataMap, At: at, Keys: keptFields, Items: []*check.Data{managers, scalar(f.path)}}
}

// keptIn are the fields of o that the one object of sent it came from does
// not write.
func keptIn(o provider.Object, sent []map[string]any) ([]keptField, error) {
	doc, err := sentAs(o, sent)
	if err != nil {
		return nil, err
	}
	set, err := managed(o.Doc)
	if err != nil {
		return nil, err
	}
	var out []keptField
	err = walkKept(set, "", doc, o.Doc, &out)
	return out, err
}

// sentAs is the one object of sent that o, a predicted object from the
// same file, came from: of o's apiVersion, kind and name, and of its
// namespace when the object names one. errata does not guess between two.
func sentAs(o provider.Object, sent []map[string]any) (map[string]any, error) {
	found := slices.DeleteFunc(slices.Clone(sent), func(d map[string]any) bool { return !names(d, o) })
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return nil, errors.New("no object the predict was sent from this file is this one, so errata cannot tell which fields git writes")
	}
	return nil, fmt.Errorf("%d objects the predict was sent from this file may be this one, so errata cannot tell which fields git writes", len(found))
}

// names reports whether d, a sent object, is o's: of its apiVersion, kind
// and name, and of its namespace when d names one.
func names(d map[string]any, o provider.Object) bool {
	meta, _ := d["metadata"].(map[string]any)
	ns := str(meta["namespace"])
	id := str(d["apiVersion"]) == o.APIVersion && str(d["kind"]) == o.Kind && str(meta["name"]) == o.Name
	return id && (ns == "" || ns == o.Namespace)
}

// selects reports whether o has each field sel sets.
func selects(sel k8s.Object, o provider.Object) bool {
	return (sel.APIVersion == "" || sel.APIVersion == o.APIVersion) && (sel.Kind == "" || sel.Kind == o.Kind) &&
		(sel.Namespace == "" || sel.Namespace == o.Namespace) && (sel.Name == "" || sel.Name == o.Name)
}

// walkKept adds to out each node below n, at path, that manifest, the sent
// object's value at path, does not hold, with every owner of it and below
// it, and walks on below each node it holds, beside server, the predicted
// object's value at path. A node errata cannot place in the manifest is an
// error that names its path.
func walkKept(n *fieldSet, path string, manifest, server any, out *[]keptField) error {
	for _, key := range slices.Sorted(maps.Keys(n.children)) {
		st, err := stepOf(key)
		if err != nil {
			return fmt.Errorf("%s: %w", shownPath(path), err)
		}
		p := path + st.text()
		m, s, in, err := st.find(manifest, server)
		switch {
		case err != nil:
			return fmt.Errorf("%s: %w", shownPath(p), err)
		case !in:
			*out = append(*out, keptField{path: shownPath(p), owners: n.children[key].all()})
		default:
			if err := walkKept(n.children[key], p, m, s, out); err != nil {
				return err
			}
		}
	}
	return nil
}

// shownPath is p, steps as step.text writes them, as a path errata reads:
// without the dot before the first key, or after a $ when it starts with a
// bracket, and "the object" for none.
func shownPath(p string) string {
	switch {
	case p == "":
		return "the object"
	case p[0] == '.':
		return p[1:]
	}
	return "$" + p
}

// step is one path element of fieldsV1.
type step interface {
	// find is the value at the element below manifest and below server,
	// and whether manifest holds it.
	find(manifest, server any) (m, s any, in bool, err error)
	// text is the element as a step of errata's path grammar.
	text() string
}

// stepOf is the step of key, a path element add let through. An index
// names an item by where the server's list holds it, which says nothing of
// where the manifest's list holds it, so it is refused.
func stepOf(key string) (step, error) {
	body := key[2:]
	switch key[0] {
	case 'f':
		if !writable(body) {
			return nil, fmt.Errorf("the field %q holds a character a path cannot", body)
		}
		return fieldStep(body), nil
	case 'k':
		return keyStepOf(body)
	case 'v':
		return valueStepOf(body)
	}
	return nil, fmt.Errorf("the server tracks an item of a list by its index, %s, which places no item of the manifest's list", key)
}

// fieldStep is f:, a field of a mapping.
type fieldStep string

func (f fieldStep) find(manifest, server any) (m, s any, in bool, err error) {
	sm, _ := server.(map[string]any)
	switch mm := manifest.(type) {
	case nil:
		return nil, nil, false, nil
	case map[string]any:
		v, ok := mm[string(f)]
		return v, sm[string(f)], ok, nil
	}
	return nil, nil, false, fmt.Errorf("the manifest writes %s where the server holds the field %q", typeOf(manifest), string(f))
}

func (f fieldStep) text() string {
	if plainKey(string(f)) {
		return "." + string(f)
	}
	return "[" + quoted(string(f)) + "]"
}

// keyStep is k:, the item of a list whose key fields hold key, by names in
// their order.
type keyStep struct {
	names []string
	key   map[string]any
}

// keyStepOf is the keyStep of body, a JSON object of key fields, each a
// scalar a path can compare.
func keyStepOf(body string) (step, error) {
	v, err := decodeJSON(body)
	obj, ok := v.(map[string]any)
	if err != nil || !ok || len(obj) == 0 {
		return nil, fmt.Errorf("k:%s is no JSON object of key fields", body)
	}
	for n, x := range obj {
		if !writable(n) || !scalar(x) {
			return nil, fmt.Errorf("the key field %q of k:%s is no name and scalar a path can compare", n, body)
		}
	}
	return keyStep{names: slices.Sorted(maps.Keys(obj)), key: obj}, nil
}

// find places the item in the manifest's list that agrees with the key on
// each key field it writes. An item may leave a key field to the server's
// default, such as a port's protocol, so one that writes fewer is the
// key's item only when exactly one item of the server's list agrees with
// it on the fields it writes: an apply stores every item it sends. Two
// items that may be the key's, or two server items one may be, are an
// error.
func (k keyStep) find(manifest, server any) (m, s any, in bool, err error) {
	items, err := listOf(manifest)
	if err != nil {
		return nil, nil, false, err
	}
	agree, err := agreeing(items, k.key, k.names)
	if err != nil || len(agree) == 0 {
		return nil, nil, false, err
	}
	if len(agree) > 1 {
		return nil, nil, false, fmt.Errorf("the manifest's list holds %d items that may be the server's %s", len(agree), k.text())
	}
	serverItems, _ := server.([]any)
	if err := k.placed(agree[0], serverItems); err != nil {
		return nil, nil, false, err
	}
	return k.filled(agree[0]), k.serverItem(serverItems), true, nil
}

// placed is nil when item, the manifest's, writes every key field, or
// when exactly one of serverItems agrees with it on those it writes, and
// otherwise why errata cannot tell which server item it is.
func (k keyStep) placed(item map[string]any, serverItems []any) error {
	written := writtenOf(item, k.names)
	if len(written) == len(k.names) {
		return nil
	}
	if others, err := agreeing(serverItems, item, written); err == nil && len(others) == 1 {
		return nil
	}
	return fmt.Errorf("the manifest's item writes only %s of the key fields %s, and errata cannot tell which item of the server's list it is", strings.Join(written, ", "), strings.Join(k.names, ", "))
}

// serverItem is the item of serverItems the key names, or nil when it
// names none or more than one.
func (k keyStep) serverItem(serverItems []any) any {
	if exact, _ := agreeing(serverItems, k.key, k.names); len(exact) == 1 {
		return exact[0]
	}
	return nil
}

// filled is item with each key field it leaves to the server's default set
// to the key's: a key field is the item's identity, which git writes when
// it writes the item, so a manager that owns it keeps nothing git does not.
func (k keyStep) filled(item map[string]any) map[string]any {
	out := maps.Clone(item)
	for _, n := range k.names {
		if _, ok := out[n]; !ok {
			out[n] = k.key[n]
		}
	}
	return out
}

func (k keyStep) text() string {
	terms := make([]string, len(k.names))
	for i, n := range k.names {
		terms[i] = "@" + fieldStep(n).text() + " == " + literal(k.key[n])
	}
	return "[?" + strings.Join(terms, " && ") + "]"
}

// agreeing are the items of items, each a mapping, that hold want's value
// in each field of names they write.
func agreeing(items []any, want map[string]any, names []string) ([]map[string]any, error) {
	var out []map[string]any
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("the list holds %s where the server keys its items by fields", typeOf(it))
		}
		if agrees(m, want, names) {
			out = append(out, m)
		}
	}
	return out, nil
}

// agrees reports whether m holds want's value in each field of names m
// writes.
func agrees(m, want map[string]any, names []string) bool {
	for _, n := range names {
		if v, ok := m[n]; ok && !same(v, want[n]) {
			return false
		}
	}
	return true
}

// writtenOf are the names of names that m writes, in their order.
func writtenOf(m map[string]any, names []string) []string {
	var out []string
	for _, n := range names {
		if _, ok := m[n]; ok {
			out = append(out, n)
		}
	}
	return out
}

// valueStep is v:, the item of a set that equals v.
type valueStep struct{ v any }

// valueStepOf is the valueStep of body, a JSON scalar.
func valueStepOf(body string) (step, error) {
	v, err := decodeJSON(body)
	if err != nil || !scalar(v) {
		return nil, fmt.Errorf("v:%s is no JSON scalar a path can compare", body)
	}
	return valueStep{v: v}, nil
}

func (x valueStep) find(manifest, _ any) (m, s any, in bool, err error) {
	items, err := listOf(manifest)
	if err != nil {
		return nil, nil, false, err
	}
	for _, it := range items {
		if same(it, x.v) {
			return it, x.v, true, nil
		}
	}
	return nil, nil, false, nil
}

func (x valueStep) text() string { return "[?@ == " + literal(x.v) + "]" }

// listOf is manifest as the list the server holds there: none for nil.
func listOf(manifest any) ([]any, error) {
	switch l := manifest.(type) {
	case nil:
		return nil, nil
	case []any:
		return l, nil
	}
	return nil, fmt.Errorf("the manifest writes %s where the server holds a list", typeOf(manifest))
}

// scalar reports whether v, as decodeJSON reads it, is a string, a number,
// a boolean or null.
func scalar(v any) bool {
	switch v.(type) {
	case string, json.Number, bool, nil:
		return true
	}
	return false
}

// same reports whether a, a manifest's or the server's value, equals b, a
// scalar of fieldsV1: numbers by value, whatever their type and spelling,
// and strings, booleans and null as they are.
func same(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x.Cmp(y) == 0
	}
	switch a.(type) {
	case string, bool, nil:
		return a == b
	}
	return false
}

// number is v's value when v is a number as YAML or JSON decodes one:
// yaml.v3, which decodes a predict's reply, makes an integer an int, or a
// uint64 past it, and apimachinery's decoder, which decodes the files
// sent, makes every number a float64, in YAML and JSON alike, as it does
// on the plugin's side. An int64 is a number too.
func number(v any) (*big.Rat, bool) {
	switch n := v.(type) {
	case json.Number:
		return new(big.Rat).SetString(n.String())
	case int:
		return new(big.Rat).SetInt64(int64(n)), true
	case int64:
		return new(big.Rat).SetInt64(n), true
	case uint64:
		return new(big.Rat).SetUint64(n), true
	case float64:
		if math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, false
		}
		return new(big.Rat).SetFloat64(n), true
	}
	return nil, false
}

// literal is v, a scalar, as a literal of errata's filters.
func literal(v any) string {
	switch x := v.(type) {
	case string:
		return quoted(x)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return "null"
}

// typeOf names what v is in a message.
func typeOf(v any) string {
	switch v.(type) {
	case map[string]any:
		return "a mapping"
	case []any:
		return "a list"
	}
	return "a scalar"
}

// writable reports whether a path can hold s between quotes: valid UTF-8
// with no control character.
func writable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// plainKey reports whether s can follow a dot in errata's path grammar: a
// letter, _ or a non-ASCII character, then those, digits and -.
func plainKey(s string) bool {
	for i, r := range s {
		if !keyRune(r, i == 0) {
			return false
		}
	}
	return s != ""
}

// keyRune reports whether a plain key may hold r, its first character
// when first is set.
func keyRune(r rune, first bool) bool {
	switch {
	case r == '_', r >= utf8.RuneSelf, 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z':
		return true
	case first:
		return false
	}
	return r == '-' || '0' <= r && r <= '9'
}

// quoted is s between single quotes, with \ and ' escaped.
func quoted(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// keptOrigin is the origin of a kept field of o: the object, and for each
// manager that keeps the field, when its claim ends.
func keptOrigin(o provider.Object, owners []owner) string {
	claims := make([]string, len(owners))
	for i, ow := range owners {
		claims[i] = ow.claim()
	}
	return objectName(o) + ", kept by " + strings.Join(claims, "; ")
}

// claim says who ow is and when its claim on a field git no longer writes
// ends. An apply drops only its own manager's claim, so a manager that
// applied keeps the field until it applies again without it, and one that
// updated until it stops writing it and the field is deleted from the live
// object. The words fit a person's tool and a controller alike: a
// controller that writes the field by design never stops, which a rule
// says by leaving its manager out.
func (ow owner) claim() string {
	m := plain(ow.manager)
	switch {
	case ow.operation == "Apply" && ow.subresource == "":
		return m + ", which applied it: the field stays until " + m + " applies again without it, as kubectl apply --server-side does with --field-manager naming it"
	case ow.subresource != "":
		return m + ", which wrote it through the " + plain(ow.subresource) + " subresource: the field stays until " + m + " no longer writes it and it is deleted from the live object"
	}
	how := "an update"
	if ow.operation != "Update" {
		how = plain(ow.operation)
	}
	return m + ", which wrote it by " + how + ": the field stays until " + m + " no longer writes it and it is deleted from the live object, such as with kubectl edit"
}

// objectName names o in a message: its kind and namespace/name, or name
// for an object of no namespace.
func objectName(o provider.Object) string {
	name := o.Name
	if o.Namespace != "" {
		name = o.Namespace + "/" + name
	}
	return plain(o.Kind) + " " + plain(name)
}

// plain is s when it holds only letters, digits and . _ / : -, and s
// quoted otherwise, so text the server wrote reaches a report as text.
func plain(s string) string {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool {
		return r >= utf8.RuneSelf || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._/:-", r))
	}) {
		return strconv.Quote(s)
	}
	return s
}
