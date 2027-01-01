package dotenv

import (
	"strings"
)

// Ruby's dotenv 3.2.0 (lib/dotenv/parser.rb) reads a file, its byte order
// mark dropped and every CRLF and CR read as LF, with String#scan and one
// expression, LINE:
//
//	(?:^|\A)\s*(?<export>export\s+)?(?<key>[\w.]+)(?:(?:\s*=\s*?|:\s+?)
//	(?<value>\s*'(?:\\'|[^'])*'|\s*"(?:\\"|[^"])*"|[^\#\n]+)?)?\s*
//	(?:\#.*)?(?:$|\z)
//
// node's LINE but for its key, which holds no -, its separator and value,
// which may both be left out, so a key alone sets "", and its quotes, which
// are no backticks. scanRuby runs it as scanNode runs node's, and refuses a
// skipped line as it does. Each value is then stripped and its quotes taken
// off; a double quoted one reads \n and \r as DOTENV_LINEBREAK_MODE says;
// and a value not in single quotes loses each \ before a character but $,
// then has each $(command) run (substitutions/command.rb) and each $NAME
// and ${NAME} replaced (substitutions/variable.rb).

// isRubySpaceRune is isRubySpace for a rune.
func isRubySpaceRune(r rune) bool { return strings.ContainsRune("\t\n\v\f\r ", r) }

// rubyMatch is one match of LINE: where it starts and ends, its key and
// where it is, whether export comes before it, and the value group, ""
// when the group took part in no match.
type rubyMatch struct {
	start, end int
	key        string
	keyAt      int
	export     bool
	value      string
}

// scanRuby is every match of LINE in text, in order. A skipped line that is
// not blank or a comment is refused.
func scanRuby(text string, b *budget, ls *lines) ([]rubyMatch, error) {
	var out []rubyMatch
	from := 0
	for p := 0; p <= len(text); {
		m, next, ok, err := rubyAttempt(text, p, b)
		if err != nil {
			return nil, err
		}
		if !ok {
			p = nextLineStart(text, next)
			continue
		}
		if err := skipped(text[from:m.start], from, ls, isRubySpaceRune, "ruby's dotenv"); err != nil {
			return nil, err
		}
		out = append(out, m)
		from = m.end
		p = lineStartAtOrAfter(text, m.end)
	}
	if err := skipped(text[from:], from, ls, isRubySpaceRune, "ruby's dotenv"); err != nil {
		return nil, err
	}
	return out, nil
}

// rubyAttempt runs LINE at the line start p, as nodeAttempt runs node's.
func rubyAttempt(text string, p int, b *budget) (m rubyMatch, next int, ok bool, err error) {
	q := skipRunes(text, p, isRubySpaceRune)
	if strings.HasPrefix(text[q:], "export") && q+6 < len(text) && isRubySpace(text[q+6]) {
		if m, ok, err = rubyFromKey(text, p, skipRunes(text, q+6, isRubySpaceRune), b); ok || err != nil {
			m.export = true
			return m, q, ok, err
		}
	}
	m, ok, err = rubyFromKey(text, p, q, b)
	return m, q, ok, err
}

// rubyFromKey runs the rest of LINE from the key at k, for the match that
// starts at p: with the separator and the value, or else with neither,
// when only white space and a comment follow the key on its line.
func rubyFromKey(text string, p, k int, b *budget) (rubyMatch, bool, error) {
	end := k
	for end < len(text) && isRubyKey(text[end]) {
		end++
	}
	if end == k {
		return rubyMatch{}, false, nil
	}
	m := rubyMatch{start: p, key: text[k:end], keyAt: k}
	if r, ok := rubySeparator(text, end); ok {
		var err error
		m.value, m.end, err = nodeValue(text, r, `'"`, isRubySpaceRune, "#\n", b)
		return m, err == nil, err
	}
	var ok bool
	m.end, ok = tail(text, end, isRubySpaceRune)
	return m, ok, nil
}

// rubySeparator is nodeSeparator with Ruby's white space.
func rubySeparator(text string, end int) (int, bool) {
	if end < len(text) && text[end] == ':' {
		if end+1 < len(text) && isRubySpace(text[end+1]) {
			return end + 2, true
		}
		return 0, false
	}
	e := skipRunes(text, end, isRubySpaceRune)
	if e < len(text) && text[e] == '=' {
		return e + 1, true
	}
	return 0, false
}

// rbVal is a value ruby's dotenv holds for a key, and whether it is the
// same whatever the environment holds.
type rbVal struct {
	s       string
	literal bool
}

// readRuby is what ruby's dotenv's Dotenv.parse holds once it reads text.
func readRuby(text string, b *budget) ([]binding, error) {
	ls := newLines(text)
	ms, err := scanRuby(text, b, ls)
	if err != nil {
		return nil, err
	}
	k := newKeep()
	for _, m := range ms {
		line := ls.at(m.keyAt)
		if m.export && m.value == "" {
			if _, ok := k.by[m.key]; !ok {
				return nil, errAt(line, "export %s with no value, before the file sets %s, which ruby's dotenv refuses", m.key, m.key)
			}
			continue
		}
		v, written, err := rubyValue(m.value, k, line, b)
		if err != nil {
			return nil, err
		}
		k.set(binding{key: m.key, line: line, text: v.s, written: written, literal: v.literal})
	}
	return k.all(), nil
}

// rubyValue is parse_value of a match's value group, with the keys k holds
// so far. written is the value stripped, its quotes taken off.
func rubyValue(group string, k *keep, line int, b *budget) (rbVal, string, error) {
	v, quote := rubyUnquote(group)
	written := v
	if quote == '\'' {
		return rbVal{v, true}, written, nil
	}
	if quote == '"' {
		var ok bool
		if v, ok = rubyNewlines(v, k); !ok {
			return rbVal{}, written, nil
		}
	}
	v = rubyUnescape(v)
	v, ok, err := rubyCommands(v, line, b)
	if err != nil || !ok {
		return rbVal{}, written, err
	}
	r, n := rubyVariables(v, k, b.maxValue)
	if err := b.spend(n + 1); err != nil {
		return rbVal{}, written, err
	}
	return r, written, b.length(line, n)
}

// rubyUnquote is a value group stripped, as String#strip strips white
// space and NUL, and its quotes taken off when it is in ' or ", which it
// returns, or 0.
func rubyUnquote(group string) (string, byte) {
	v := strings.TrimFunc(group, func(r rune) bool { return r == 0 || isRubySpaceRune(r) })
	if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1], v[0]
	}
	return v, 0
}

// rubyNewlines is expand_newlines: in legacy DOTENV_LINEBREAK_MODE, \n and
// \r are line ends; else each becomes \\n and \\r, which the unescape after
// it reads back as \n and \r. The mode is the file's when it sets it
// before, else the environment's, so a value that holds \n or \r is not
// literal then.
func rubyNewlines(v string, k *keep) (string, bool) {
	if !strings.Contains(v, `\n`) && !strings.Contains(v, `\r`) {
		return v, true
	}
	mode, ok := k.by["DOTENV_LINEBREAK_MODE"]
	if !ok || !mode.literal {
		return "", false
	}
	if mode.text == "legacy" {
		return strings.ReplaceAll(strings.ReplaceAll(v, `\n`, "\n"), `\r`, "\r"), true
	}
	return strings.ReplaceAll(strings.ReplaceAll(v, `\n`, `\\n`), `\r`, `\\r`), true
}

// rubyUnescape is gsub(/\\([^$])/, '\1'): each \ before a character other
// than $ dropped.
func rubyUnescape(v string) string {
	var out strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) && v[i+1] != '$' {
			i++
		}
		out.WriteByte(v[i])
	}
	return out.String()
}

// maxParens is how deep the parentheses of a $(command) may nest.
const maxParens = 1000

// rubyCommands is the command substitution of v: each \$(command) written
// as $(command), and false when v runs a $(command), whose output the
// value then holds.
func rubyCommands(v string, line int, b *budget) (string, bool, error) {
	var out strings.Builder
	for i := 0; i < len(v); i++ {
		at := rubyDollar(v, i)
		escaped := at > i
		if v[at] == '$' {
			end, ok, err := balanced(v, at+1, 0, line, b)
			if err != nil {
				return "", false, err
			}
			if ok && !escaped {
				return "", false, nil
			}
			if ok {
				out.WriteString(v[at:end])
				i = end - 1
				continue
			}
		}
		out.WriteByte(v[i])
	}
	return out.String(), true, nil
}

// balanced matches \((?:[^()]|\g<cmd>)+\) at j, and returns where it ends.
func balanced(v string, j, depth, line int, b *budget) (int, bool, error) {
	if j >= len(v) || v[j] != '(' {
		return 0, false, nil
	}
	if depth > maxParens {
		return 0, false, errAt(line, "a $( with parentheses nested more than %d deep, the limit", maxParens)
	}
	k, items, ok, err := balancedBody(v, j+1, depth, line, b)
	if err != nil || !ok {
		return 0, false, err
	}
	if items == 0 || k == len(v) {
		return 0, false, nil
	}
	return k + 1, true, nil
}

// balancedBody runs (?:[^()]|\g<cmd>)* at k, inside a $( depth deep: it
// returns where it stops, at a ) or the end of v, and how many items it
// read, or false when a ( inside it does not close. It spends the bytes
// it read and the ( before it.
func balancedBody(v string, k, depth, line int, b *budget) (int, int, bool, error) {
	from, items := k, 0
	for k < len(v) && v[k] != ')' {
		if v[k] == '(' {
			end, ok, err := balanced(v, k, depth+1, line, b)
			if err != nil || !ok {
				return 0, 0, false, err
			}
			k = end
		} else {
			k++
		}
		items++
	}
	return k, items, true, b.spend(k - from + 1)
}

// rubyDollar is where the $ of a reference at v[i] would be: after the \
// of \$, else at i.
func rubyDollar(v string, i int) int {
	if v[i] == '\\' && i+1 < len(v) && v[i+1] == '$' {
		return i + 1
	}
	return i
}

// rubyVariables is the variable substitution of v: each \$ before a name
// written as $, and each $NAME, ${NAME}, ${NAME and $NAME} replaced with
// the value the file set the name to before, or else the environment's,
// which makes the value not literal. A $ before ( or before no name is
// kept. n is the substituted value's length. Past maxValue the value is
// not built further and comes back empty and not literal, and the caller
// refuses it by n.
func rubyVariables(v string, k *keep, maxValue int64) (rbVal, int) {
	var out strings.Builder
	n := 0
	for i := 0; i < len(v); i++ {
		at := rubyDollar(v, i)
		piece := v[i : i+1]
		if v[at] == '$' && (at+1 == len(v) || v[at+1] != '(') {
			end, name := rubyReference(v, at)
			r, ok := rubySubstitute(v[i:end], at > i, name, k)
			if !ok {
				return rbVal{}, 0
			}
			piece, i = r, end-1
		}
		if n += len(piece); int64(n) <= maxValue {
			out.WriteString(piece)
		}
	}
	if int64(n) > maxValue {
		return rbVal{}, n
	}
	return rbVal{out.String(), true}, n
}

// rubyReference is where the reference whose $ is v[at] ends, taking a {
// and a } around its name when they are there, and the name, "" when no
// name follows.
func rubyReference(v string, at int) (int, string) {
	end := at + 1
	if end < len(v) && v[end] == '{' {
		end++
	}
	nameAt := end
	for n := rubyNameRune(v[end:]); n > 0; n = rubyNameRune(v[end:]) {
		end += n
	}
	name := v[nameAt:end]
	if end < len(v) && v[end] == '}' {
		end++
	}
	return end, name
}

// rubyFolded are the runes besides [A-Za-z0-9_] that ruby's [A-Z0-9_]
// matches under /i, as Onigmo folds them: KELVIN SIGN, to k, and LATIN
// SMALL LETTER LONG S, to s. A scan of every code point under Ruby 3.3
// finds these two alone. No key the file sets can hold one, so a name
// with one in it reads the environment.
var rubyFolded = []string{"\u212a", "\u017f"}

// rubyNameRune is the length of the name character that s starts with,
// or 0 when it starts with none.
func rubyNameRune(s string) int {
	if s != "" && isWord(s[0]) {
		return 1
	}
	for _, f := range rubyFolded {
		if strings.HasPrefix(s, f) {
			return len(f)
		}
	}
	return 0
}

// rubySubstitute is what the reference ref, \ before it when escaped,
// becomes: itself without the \ when escaped, itself when it names
// nothing, else the value the file set name to before. It is false when
// the file did not set name, or set it to a value that is not literal,
// as the environment then decides it.
func rubySubstitute(ref string, escaped bool, name string, k *keep) (string, bool) {
	switch {
	case escaped:
		return ref[1:], true
	case name == "":
		return ref, true
	}
	bd, ok := k.by[name]
	if !ok || !bd.literal {
		return "", false
	}
	return bd.text, true
}
