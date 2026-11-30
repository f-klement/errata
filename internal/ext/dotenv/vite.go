package dotenv

import (
	"slices"
	"strings"
)

// Vite 7.3.8's loadEnv (dist/node/chunks/config.js) parses each file with
// the dotenv 17.2.3 it bundles, whose parse is node's, and then expands
// the merged keys with its bundled dotenv-expand 12.0.3, patched, against
// a copy of process.env that dotenv did not fill. Before it copies
// process.env, it sets BROWSER and BROWSER_ARGS there to the file's values
// as dotenv parsed them, and VITE_USER_NODE_ENV to NODE_ENV's, each when
// the file gives it one and the environment does not. Which files it
// merges, and in which order, depends on the mode; this reads one.

// readVite is what Vite's loadEnv holds for text read alone.
func readVite(text string, b *budget) ([]binding, error) {
	k, err := parseNode(text, b)
	if err != nil {
		return nil, err
	}
	v := newViteKeys(k)
	for _, key := range jsOrder(k.order) {
		if k.by[key], err = v.settle(k.by[key], b); err != nil {
			return nil, err
		}
	}
	for _, key := range viteBrowserKeys {
		if env, ok := v.env[key]; ok && k.by[key].text != env {
			bd := k.by[key]
			bd.literal = false
			k.by[key] = bd
		}
	}
	return k.all(), nil
}

// viteBrowserKeys are the keys Vite copies from the file into process.env
// before it expands, so their values stay as dotenv parsed them.
var viteBrowserKeys = []string{"BROWSER", "BROWSER_ARGS"}

// newViteKeys are the keys of k as Vite holds them before it expands: the
// file's values as dotenv parsed them, and in process.env the values it
// copies there, each when the file gives one that is not empty.
func newViteKeys(k *keep) viteKeys {
	v := viteKeys{parsed: map[string]jsVal{}, env: map[string]string{}}
	for _, key := range k.order {
		v.parsed[key] = jsVal{k.by[key].text, true}
	}
	for _, key := range viteBrowserKeys {
		if bd := k.by[key]; bd.text != "" {
			v.env[key] = bd.text
		}
	}
	if bd := k.by["NODE_ENV"]; bd.text != "" {
		v.env["VITE_USER_NODE_ENV"] = bd.text
	}
	return v
}

// settle is bd with the value Vite holds for its key, which then becomes
// the key's running value. Vite keeps a value process.env holds, when it
// is not the file's, and expands the file's value otherwise:
// VITE_USER_NODE_ENV holds NODE_ENV's, or the environment's, so it is
// never literal. A key Object.prototype names is refused.
func (v viteKeys) settle(bd binding, b *budget) (binding, error) {
	key := bd.key
	if slices.Contains(inherited, key) {
		return bd, errAt(bd.line, "the key %s, which Vite looks up in a copy of process.env, finds on Object.prototype and fails on", key)
	}
	r := jsVal{v.parsed[key].s, true}
	if env, ok := v.env[key]; !ok || env == r.s {
		var err error
		if r, err = v.expandValue(r.s, bd.line, b); err != nil {
			return bd, err
		}
	} else {
		r.s = env
	}
	r.s = strings.ReplaceAll(r.s, `\$`, "$")
	r.literal = r.literal && key != "VITE_USER_NODE_ENV"
	v.parsed[key] = r
	bd.text, bd.literal = r.s, r.literal
	return bd, nil
}

// viteKeys are the keys as Vite's dotenv-expand holds them: parsed, the
// running values, and env, what its copy of process.env holds for a key
// the file sets. VITE_USER_NODE_ENV is the environment's, or NODE_ENV's
// when the environment does not set it, so a value that reads it is not
// literal, and neither is the key's own value when the file sets it, which
// loadEnv then replaces.
type viteKeys struct {
	parsed map[string]jsVal
	env    map[string]string
}

// lookup is what the merged object { ...parsed, ...processEnv } holds for
// key, and whether it is the same whatever the environment holds. A key
// the file does not set, and VITE_USER_NODE_ENV, which the environment may
// set, read the environment: the value is the one an empty environment
// gives, not literal.
func (v viteKeys) lookup(key string, line int) (jsVal, error) {
	if s, ok := v.env[key]; ok {
		return jsVal{s, key != "VITE_USER_NODE_ENV"}, nil
	}
	if p, ok := v.parsed[key]; ok {
		return jsVal{p.s, p.literal && key != "VITE_USER_NODE_ENV"}, nil
	}
	if slices.Contains(inherited, key) {
		return jsVal{}, refusedName(line, key)
	}
	return jsVal{}, nil
}

// expandValue is the patched dotenv-expand 12.0.3's expandValue of value:
// it replaces the first reference again and again, from the start each
// time, until none is left, or the result is the running value of the key
// it replaced.
func (v viteKeys) expandValue(value string, line int, b *budget) (jsVal, error) {
	result, literal := value, true
	seen := map[string]bool{}
	for {
		start, end, expr := viteReference(result)
		if start < 0 {
			return jsVal{result, literal}, nil
		}
		if err := b.spend(len(result) + 1); err != nil {
			return jsVal{}, err
		}
		seen[result] = true
		key, rest, sp := splitExpression(expr)
		found, err := v.lookup(key, line)
		if err != nil {
			return jsVal{}, err
		}
		literal = literal && found.literal
		result = jsReplaceFirst(result, result[start:end], viteReplacement(sp, rest, found.s, seen))
		if err := b.value(line, result); err != nil {
			return jsVal{}, err
		}
		if done, held := v.settled(key, result); done {
			return jsVal{result, literal && held}, nil
		}
	}
}

// settled reports whether result is the running value of key, which ends
// an expansion, and whether that value is literal.
func (v viteKeys) settled(key, result string) (bool, bool) {
	p, ok := v.parsed[key]
	return ok && result == p.s, p.literal
}

// viteReplacement is what Vite's dotenv-expand puts for a reference whose
// splitter is sp, whose text after it is rest and whose key holds found:
// rest for :+ and + when found is set, nothing when it is not; found, for
// any other splitter, when it is set and not a value the expansion has
// held, and rest otherwise.
func viteReplacement(sp, rest, found string, seen map[string]bool) string {
	switch {
	case sp == ":+" || sp == "+":
		if found == "" {
			return ""
		}
	case found != "" && !seen[found]:
		return found
	}
	return rest
}

// viteReference is the first match in s of
//
//	(?<!\\)\${([^{}]+)}|(?<!\\)\$([A-Za-z_][A-Za-z0-9_]*)
//
// where it starts and ends and its expression, or a start of -1.
func viteReference(s string) (int, int, string) {
	for i := range len(s) {
		if s[i] != '$' || i > 0 && s[i-1] == '\\' {
			continue
		}
		if end, expr := viteBraced(s, i); end > 0 {
			return i, end, expr
		}
		if j := viteNameEnd(s, i+1); j > i+1 {
			return i, j, s[i+1 : j]
		}
	}
	return -1, -1, ""
}

// viteBraced is where the reference \${([^{}]+)} that starts at s[i] ends,
// and its expression, or an end of -1.
func viteBraced(s string, i int) (int, string) {
	if i+1 < len(s) && s[i+1] == '{' {
		if j := strings.IndexAny(s[i+2:], "{}"); j > 0 && s[i+2+j] == '}' {
			return i + 3 + j, s[i+2 : i+2+j]
		}
	}
	return -1, ""
}

// viteNameEnd is where [A-Za-z_][A-Za-z0-9_]* that starts at s[from] ends,
// from itself when s holds no name there.
func viteNameEnd(s string, from int) int {
	j := from
	for j < len(s) && isWord(s[j]) && (j > from || s[j] < '0' || s[j] > '9') {
		j++
	}
	return j
}

// splitExpression splits a reference's expression as Vite's dotenv-expand
// does: at the first of :+, +, :- and - it finds, leftmost first, and when
// it finds none, at the first "null", since it then splits the expression
// with null, which JavaScript's String.prototype.split reads as the text
// "null". It returns the key, the text after the splitter, and the
// splitter.
func splitExpression(expr string) (key, rest, sp string) {
	sp = "null"
	for i := range len(expr) {
		if c := expr[i]; c == '+' || c == '-' {
			sp = expr[i : i+1]
		} else if c == ':' && i+1 < len(expr) && (expr[i+1] == '+' || expr[i+1] == '-') {
			sp = expr[i : i+2]
		} else {
			continue
		}
		break
	}
	i := strings.Index(expr, sp)
	if i < 0 {
		return expr, "", sp
	}
	return expr[:i], expr[i+len(sp):], sp
}

// jsReplaceFirst is s.replace(pattern, repl) with a string pattern: the
// first occurrence of pattern replaced, with repl's $$, $&, $` and $' read
// as JavaScript's GetSubstitution reads them.
func jsReplaceFirst(s, pattern, repl string) string {
	at := strings.Index(s, pattern)
	var out strings.Builder
	out.WriteString(s[:at])
	for i := 0; i < len(repl); i++ {
		if repl[i] != '$' || i+1 == len(repl) {
			out.WriteByte(repl[i])
			continue
		}
		switch repl[i+1] {
		case '$':
			out.WriteByte('$')
		case '&':
			out.WriteString(pattern)
		case '`':
			out.WriteString(s[:at])
		case '\'':
			out.WriteString(s[at+len(pattern):])
		default:
			out.WriteByte('$')
			continue
		}
		i++
	}
	out.WriteString(s[at+len(pattern):])
	return out.String()
}
