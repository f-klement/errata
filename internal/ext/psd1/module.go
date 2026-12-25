package psd1

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// moduleKeys are the keys of a module specification hashtable, as
// PowerShell's ModuleSpecification takes them, by their folded name.
var moduleKeys = map[string]string{"modulename": "ModuleName", "guid": "GUID", "moduleversion": "ModuleVersion", "requiredversion": "RequiredVersion", "maximumversion": "MaximumVersion"}

// addModules adds a record for each module m selects: each item of an
// array, or m itself, or none for $null, which Test-ModuleManifest reads
// as no module.
func addModules(out *valueList, f *file, m match) error {
	if m.n.isNull() {
		return nil
	}
	if m.n.kind != array {
		return addModule(out, f, m)
	}
	for i, it := range m.n.items {
		if err := addModule(out, f, m.then(it, pathstep.Step{Kind: pathstep.Index, Index: i})); err != nil {
			return err
		}
	}
	return nil
}

// isNull reports whether n is $null.
func (n *node) isNull() bool { return n.kind == scalar && n.literal && !n.quoted && n.text == "" }

// field is one field of a module record: its text, and where the file
// writes it, or the record's own place when it does not.
type field struct {
	text string
	off  int
}

// addModule adds the record of the module specification m selects: a
// module's name, which names no version, or a hashtable of ModuleName and
// a version, as RequiredModules writes them.
func addModule(out *valueList, f *file, m match) error {
	fields, literal, err := moduleOf(f, m)
	if err != nil {
		return err
	}
	line := f.line(m.n.off)
	if err := out.take(1+len(moduleFields), f.path, line); err != nil {
		return err
	}
	pairs := make([]wire.Pair, len(moduleFields))
	for i, name := range moduleFields {
		fd, ok := fields[name]
		if !ok {
			fd = field{off: m.n.off}
		}
		pairs[i] = wire.Pair{Key: name, Value: wire.Node{Line: f.line(fd.off), Scalar: &fd.text}}
	}
	key := paths.Text(m.steps)
	out.values = append(out.values, wire.Value{File: f.path, Line: line, NotLiteral: !literal, Key: &key, Data: &wire.Node{Line: line, Map: pairs}})
	return nil
}

// moduleOf reads the module specification m selects into its fields, and
// whether errata vouches for every one of them. Test-ModuleManifest lists
// no module for an empty name, which errata does not vouch for.
func moduleOf(f *file, m match) (map[string]field, bool, error) {
	n := m.n
	switch {
	case n.kind == scalar && n.quoted || n.kind == scalar && !n.literal:
		return map[string]field{"ModuleName": {text: f.text(n), off: n.off}}, n.literal && n.text != "", nil
	case n.kind == table:
		return moduleTable(f, m)
	}
	return nil, false, fmt.Errorf("%s:%d: %s is no module specification: a module's name in quotes, or a hashtable of ModuleName and its version", f.path, f.line(n.off), paths.Text(m.steps))
}

// moduleTable reads a module specification hashtable. PowerShell refuses
// one with a key it does not take, without ModuleName, without any of
// ModuleVersion, RequiredVersion and MaximumVersion, with RequiredVersion
// beside either of the others, or with a field it cannot convert. A field
// errata vouches for is a string written as PowerShell holds it; a number
// is converted by PowerShell, and a variable is looked up, so neither is
// checked.
func moduleTable(f *file, m match) (map[string]field, bool, error) {
	at := fmt.Sprintf("%s:%d: %s", f.path, f.line(m.n.off), paths.Text(m.steps))
	fields := map[string]field{}
	written := map[string]bool{}
	literal := true
	for _, pr := range m.n.pairs {
		name, ok := moduleKeys[strings.ToLower(pr.key)]
		if !ok {
			return nil, false, fmt.Errorf("%s holds the key %s, which no module specification takes; it takes ModuleName, GUID, ModuleVersion, RequiredVersion and MaximumVersion", at, strconv.Quote(pr.key))
		}
		if pr.value.kind != scalar {
			return nil, false, fmt.Errorf("%s: its %s is no single value", at, name)
		}
		fields[name] = field{text: f.text(pr.value), off: pr.value.off}
		written[name] = pr.value.literal && pr.value.quoted
		literal = literal && written[name]
	}
	if err := moduleNeeds(at, fields, written); err != nil {
		return nil, false, err
	}
	exact, err := moduleChecks(at, fields, written)
	return fields, literal && exact, err
}

// moduleNeeds refuses a module specification without ModuleName, without
// any of the three versions, or with RequiredVersion written beside
// another. PowerShell drops a ModuleVersion or RequiredVersion that is
// $null, so RequiredVersion beside another counts only where both are
// strings. A MaximumVersion that is $null is not dropped: Test-ModuleManifest
// fails on it, and the record errata gives there is not literal.
func moduleNeeds(at string, fields map[string]field, written map[string]bool) error {
	if _, ok := fields["ModuleName"]; !ok {
		return fmt.Errorf("%s names no ModuleName, which a module specification needs", at)
	}
	if !hasAny(fields, "ModuleVersion", "RequiredVersion", "MaximumVersion") {
		return fmt.Errorf("%s names none of ModuleVersion, RequiredVersion and MaximumVersion, one of which a module specification needs", at)
	}
	if written["RequiredVersion"] && (written["ModuleVersion"] || written["MaximumVersion"]) {
		return fmt.Errorf("%s names RequiredVersion beside ModuleVersion or MaximumVersion, which a module specification refuses", at)
	}
	return nil
}

// hasAny reports whether fields holds any of names.
func hasAny(fields map[string]field, names ...string) bool {
	for _, n := range names {
		if _, ok := fields[n]; ok {
			return true
		}
	}
	return false
}

// moduleChecks refuses a field written as a string that PowerShell cannot
// convert, and reports whether each such field is written as PowerShell
// writes what it converts it to.
func moduleChecks(at string, fields map[string]field, written map[string]bool) (bool, error) {
	exact := true
	for _, name := range []string{"ModuleName", "GUID", "ModuleVersion", "RequiredVersion", "MaximumVersion"} {
		if !written[name] {
			continue
		}
		v := fieldCheck(name, fields[name].text)
		if v == invalid {
			return false, fmt.Errorf("%s: its %s %s is %s, which Test-ModuleManifest refuses", at, name, strconv.Quote(fields[name].text), fieldWants[name])
		}
		exact = exact && v == canonical
	}
	return exact, nil
}

// fieldWants is what each field must be, as a message says it.
var fieldWants = map[string]string{
	"ModuleName":      "empty",
	"GUID":            "no GUID",
	"ModuleVersion":   "no version of two to four numbers, such as 1.0 or 1.2.3",
	"RequiredVersion": "no version of two to four numbers, such as 1.0 or 1.2.3",
	"MaximumVersion":  "no version of two to four numbers, such as 1.0, nor one whose last part is *, such as 1.*",
}

// verdict is what PowerShell makes of a field's text: it refuses it, takes
// it, or takes it and writes it as the file does.
type verdict int

const (
	invalid verdict = iota
	converted
	canonical
)

// fieldCheck is the verdict of the field name written as text.
func fieldCheck(name, text string) verdict {
	switch name {
	case "ModuleName":
		if text == "" {
			return invalid
		}
		return canonical
	case "GUID":
		return guidVerdict(text)
	case "MaximumVersion":
		return maximumVersion(text)
	}
	return dotnetVersion(text)
}

// dotnetVersion is the verdict of System.Version's parse of s: two to
// four parts between points, each an Int32 that is not negative as
// int.Parse reads it with blanks around it and a sign, canonical when
// each is its digits alone with no zero before them.
func dotnetVersion(s string) verdict {
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return invalid
	}
	v := canonical
	for _, p := range parts {
		v = min(v, versionPart(p))
	}
	return v
}

// numberBlanks are the blanks int.Parse takes around a number.
const numberBlanks = "\t\n\v\f\r "

// versionPart is the verdict of one part of a version, as int.Parse reads
// it in the invariant culture: blanks, a sign, ASCII digits, blanks and
// NULs. Its value must be from 0 to the largest Int32.
func versionPart(p string) verdict {
	value, ok := int32Part(strings.TrimRight(strings.TrimRight(strings.TrimLeft(p, numberBlanks), "\x00"), numberBlanks))
	switch {
	case !ok:
		return invalid
	case p != strconv.FormatUint(value, 10):
		return converted
	}
	return canonical
}

// int32Part is the value of t, a sign and ASCII digits, and whether it is
// from 0 to the largest Int32, -0 being 0.
func int32Part(t string) (uint64, bool) {
	digits, negative := strings.CutPrefix(t, "-")
	if !negative {
		digits = strings.TrimPrefix(digits, "+")
	}
	if digits == "" || strings.ContainsFunc(digits, notDigit) {
		return 0, false
	}
	value, err := strconv.ParseUint(digits, 10, 64)
	return value, err == nil && value <= maxInt32 && (!negative || value == 0)
}

// maxInt32 is the largest Int32, the largest part of a version.
const maxInt32 = 1<<31 - 1

// notDigit reports whether r is no ASCII digit.
func notDigit(r rune) bool { return r < '0' || r > '9' }

// maximumVersion is the verdict of a MaximumVersion. PowerShell takes a
// version, or text whose last character is *, which it replaces with
// 999999999 and pads with .999999999 to four parts before it parses it.
// Such text is canonical when the parts before its * are canonical.
func maximumVersion(s string) verdict {
	if v := dotnetVersion(s); v != invalid {
		return v
	}
	stem, ok := strings.CutSuffix(s, "*")
	if !ok {
		return invalid
	}
	padded := stem + "999999999" + strings.Repeat(".999999999", max(0, 3-strings.Count(stem, ".")))
	if dotnetVersion(padded) == invalid {
		return invalid
	}
	if stem == "" {
		return canonical
	}
	before, ok := strings.CutSuffix(stem, ".")
	if !ok {
		return converted
	}
	v := canonical
	for _, p := range strings.Split(before, ".") {
		v = min(v, versionPart(p))
	}
	return v
}

// guidVerdict is the verdict of a GUID as Guid.Parse reads it: 32
// hexadecimal digits in groups of 8, 4, 4, 4 and 12 between hyphens, in
// braces or parentheses or not, or the 32 alone. PowerShell takes blanks
// around it and the form of hexadecimal numbers in braces, {0x...}, which
// errata does not check, so it vouches for neither.
func guidVerdict(s string) verdict {
	t := strings.TrimSpace(s)
	switch {
	case guidDigits(unbracketed(t)) && t == s:
		return canonical
	case guidDigits(unbracketed(t)), strings.HasPrefix(t, "{") && strings.Contains(strings.ToLower(t), "0x"):
		return converted
	}
	return invalid
}

// unbracketed is t without the braces or parentheses around it.
func unbracketed(t string) string {
	if len(t) == 38 && (t[0] == '{' && t[37] == '}' || t[0] == '(' && t[37] == ')') {
		return t[1:37]
	}
	return t
}

// guidDigits reports whether s is a GUID's 32 hexadecimal digits, with
// hyphens between their groups or without.
func guidDigits(s string) bool { return len(s) == 36 && hyphenated(s) || len(s) == 32 && allHex(s) }

// hyphenated reports whether s is 8, 4, 4, 4 and 12 hexadecimal digits
// with a hyphen between each group.
func hyphenated(s string) bool {
	for i := range len(s) {
		if (i == 8 || i == 13 || i == 18 || i == 23) != (s[i] == '-') {
			return false
		}
	}
	return allHex(strings.ReplaceAll(s, "-", ""))
}

// allHex reports whether s holds hexadecimal digits alone.
func allHex(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) })
}
