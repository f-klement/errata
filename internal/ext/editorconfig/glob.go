package editorconfig

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A section's name is a glob, which errata turns into a regular expression
// over the path as editorconfig-core-c does: a path from the root of the
// file system, here the repository's, with a / before it. The grammar
// below is what the three cores match alike; each form they match
// differently is an error naming it, and a section that sets no key the
// spec reads is never matched, so its glob cannot fail the read.

// globChars are the characters a glob reads as more than themselves, and
// which a directory errata puts before a glob may not hold.
const globChars = `*?[]{},\`

// numberRange is the glob {lo..hi}, matched against the digits its capture
// takes.
var numberRange = regexp.MustCompile(`^(-?[0-9]+)\.\.(-?[0-9]+)$`)

// canonical is an integer written as every core reads it: no sign but a
// minus, no leading zero, and at most 9 digits, far inside every core's
// integers. It refuses -0.
var canonical = regexp.MustCompile(`^(0|-?[1-9][0-9]{0,8})$`)

// glob is a section name turned into regular expressions over the path.
type glob struct {
	// re matches as editorconfig-core-js does, whose negated class
	// [!a] never takes a /; loose matches as -c and -py do, whose class
	// takes one. They are the same expression when the glob has no
	// negated class.
	re, loose *regexp.Regexp
	// numbers is the bounds of the glob's {lo..hi}, when it has one.
	numbers *[2]int
	// narrow is whether the glob holds a ? or a class, which
	// editorconfig-core-c matches against one byte and the others
	// against one character.
	narrow bool
}

// translator turns a glob's text into a regular expression, noting what
// the glob holds that matching must know.
type translator struct {
	strict, loose strings.Builder
	wild          bool // a *, a ?, a class or a choice of strings
	narrow        bool
	numbers       [][2]int
}

// compileGlob turns the section name of a file in dir into a glob, or
// names what the cores match differently in it.
func compileGlob(name, dir string) (glob, error) {
	if err := checkGlob(name, dir); err != nil {
		return glob{}, err
	}
	prefix := "/"
	if dir != "." {
		prefix += dir + "/"
	}
	var t translator
	t.both(regexp.QuoteMeta(prefix))
	rest := strings.TrimPrefix(name, "/")
	if !strings.Contains(name, "/") {
		// A glob with no / matches in the file's directory and below it.
		t.both("(?:|.*/)")
	}
	if err := t.translate(rest, 0, true); err != nil {
		return glob{}, err
	}
	g := glob{re: regexp.MustCompile("^" + t.strict.String() + "$"), loose: regexp.MustCompile("^" + t.loose.String() + "$"), narrow: t.narrow}
	switch {
	case len(t.numbers) == 0:
		return g, nil
	case len(t.numbers) > 1 || t.wild:
		return glob{}, errors.New("a {n1..n2} beside a wildcard or another {n1..n2}, which the cores match against different digits")
	}
	g.numbers = &t.numbers[0]
	return g, nil
}

// checkGlob refuses a glob the cores read differently as a whole, or one
// in a directory whose name a core could read as a glob.
func checkGlob(name, dir string) error {
	switch {
	case strings.ContainsAny(dir, globChars):
		return fmt.Errorf("the directory %s holds one of %s, which editorconfig-core-js reads as a glob", dir, globChars)
	case len(name) > maxSectionLen:
		return fmt.Errorf("a section name of %d bytes, past the %d every core reads", len(name), maxSectionLen)
	case strings.Contains(name, `\`):
		return errors.New(`a \, which the cores escape with differently`)
	case strings.Contains(name, "***"):
		return errors.New("three * in a row, which editorconfig-core-js reads as ** and the others do not")
	}
	if err := checkDoubleStar(name); err != nil {
		return err
	}
	return checkNames(name)
}

// checkNames refuses a name ., .. or empty between the /s of a glob.
func checkNames(name string) error {
	names := strings.Split(strings.TrimPrefix(name, "/"), "/")
	for i, n := range names {
		if n == "." || n == ".." || n == "" && i < len(names)-1 {
			return errors.New("a name ., .. or empty between two /, which editorconfig-core-js reads otherwise than the others")
		}
	}
	return nil
}

// both writes s to both expressions.
// starBrace finds a ** beside a brace's {, , or }, which
// editorconfig-core-js expands before it reads a ** that starts a name.
var starBrace = regexp.MustCompile(`[{,}]\*\*|\*\*[{,}]`)

// checkDoubleStar refuses a ** the cores read differently.
// editorconfig-core-py matches a glob with no / as **/ and the glob against
// the whole path, from the file system's root, so a ** other than one that
// starts it can match in a directory above the file's; editorconfig-core-js
// reads a name that is ** as any number of names, none included, so two
// such names in a row, or one a brace's expansion starts, match where the
// others need a /.
func checkDoubleStar(name string) error {
	switch {
	case !strings.Contains(name, "/") && strings.Contains(strings.TrimPrefix(name, "**"), "**"):
		return errors.New("a ** in a name with no / other than one that starts it, which editorconfig-core-py matches against the directories above the file too")
	case strings.Contains(name, "**/**/"):
		return errors.New("two names ** in a row, which editorconfig-core-js matches with no / between them and the others do not")
	case starBrace.MatchString(name):
		return errors.New("a ** beside a brace's {, , or }, which editorconfig-core-js reads as a name ** once the brace is expanded and the others do not")
	}
	return nil
}

func (t *translator) both(s string) {
	t.strict.WriteString(s)
	t.loose.WriteString(s)
}

// translate writes the glob text s, at the depth of braces it stands in.
// afterSlash is whether a / stands before s.
func (t *translator) translate(s string, depth int, afterSlash bool) error {
	for i := 0; i < len(s); {
		n, err := t.token(s, i, depth, afterSlash)
		if err != nil {
			return err
		}
		afterSlash = s[i+n-1] == '/'
		i += n
	}
	return nil
}

// token writes the token at s[i] and returns its length in bytes.
func (t *translator) token(s string, i, depth int, afterSlash bool) (int, error) {
	switch s[i] {
	case '*':
		return t.star(s, i, afterSlash), nil
	case '?':
		t.wild, t.narrow = true, true
		t.both("[^/]")
		return 1, nil
	case '[':
		return t.class(s, i)
	case '{':
		return t.brace(s, i, depth)
	case '}':
		return 0, errors.New("a } that closes no {, which editorconfig-core-js reads otherwise than the others")
	}
	r := []rune(s[i:])[0]
	t.both(regexp.QuoteMeta(string(r)))
	return len(string(r)), nil
}

// star writes the * or ** at s[i] and returns its length. A ** between two
// / also matches a single /, as in a/**/b matching a/b.
func (t *translator) star(s string, i int, afterSlash bool) int {
	t.wild = true
	if !strings.HasPrefix(s[i:], "**") {
		t.both("[^/]*")
		return 1
	}
	if afterSlash && strings.HasPrefix(s[i+2:], "/") {
		t.both("(?:|.*/)")
		return 3
	}
	t.both(".*")
	return 2
}

// class writes the class [...] at s[i] and returns its length. It takes
// ASCII letters, digits, . _ and space, ranges of letters or digits, a -
// at either end, and a ! before them to negate it.
func (t *translator) class(s string, i int) (int, error) {
	end := strings.IndexByte(s[i+1:], ']')
	if end < 0 {
		return 0, errors.New("a [ that no ] closes, which editorconfig-core-js reads as a class and the others do not")
	}
	body := s[i+1 : i+1+end]
	negated := strings.HasPrefix(body, "!")
	set, err := classSet(strings.TrimPrefix(body, "!"))
	if err != nil {
		return 0, err
	}
	t.wild, t.narrow = true, true
	if negated {
		t.strict.WriteString("[^/" + set + "]")
		t.loose.WriteString("[^" + set + "]")
	} else {
		t.both("[" + set + "]")
	}
	return end + 2, nil
}

// classSet is the characters of a class's body as a regular expression's
// class writes them.
func classSet(body string) (string, error) {
	if body == "" {
		return "", errors.New("a class [] or [!] with nothing in it, which the cores read differently")
	}
	var b strings.Builder
	for k := 0; k < len(body); {
		text, n, err := classPiece(body, k)
		if err != nil {
			return "", err
		}
		b.WriteString(text)
		k += n
	}
	return b.String(), nil
}

// classPiece is the piece of the class body that starts at k, as the
// expression writes it, and its length in body: a - at an end, a range
// a-b, or a byte.
func classPiece(body string, k int) (string, int, error) {
	c := body[k]
	switch {
	case c == '-' && (k == 0 || k == len(body)-1):
		return `\-`, 1, nil
	case !classByte(c):
		return "", 0, fmt.Errorf("the class [%s] holds %s, which the cores read differently in a class", body, strconv.QuoteRune(rune(c)))
	case k+2 < len(body) && body[k+1] == '-':
		return body[k : k+3], 3, checkRange(body[k : k+3])
	}
	return string(c), 1, nil
}

// checkRange refuses a range a-b in a class that runs backwards or from
// a letter to a digit or across cases.
func checkRange(r string) error {
	if !sameKind(r[0], r[2]) || r[0] >= r[2] {
		return fmt.Errorf("the range %s in a class, which runs backwards or across letters and digits, and which the cores read differently", r)
	}
	return nil
}

// checkClasses refuses a section name with a class that class refuses: a
// [ no ] closes, a class with nothing in it, or one that holds anything
// but letters, digits, ., _, a space, a - at an end and ranges that run
// forwards within one kind. editorconfig-core-py compiles every section of
// each file it reads, and when one fails it gives no property at all, so
// such a class, on which it fails in most forms, fails the read whatever
// key its section sets.
func checkClasses(name string) error {
	for i := strings.IndexByte(name, '['); i >= 0; {
		end := strings.IndexByte(name[i+1:], ']')
		if end < 0 {
			return errors.New("a [ that no ] closes")
		}
		if _, err := classSet(strings.TrimPrefix(name[i+1:i+1+end], "!")); err != nil {
			return err
		}
		next := strings.IndexByte(name[i+2+end:], '[')
		if next < 0 {
			return nil
		}
		i += 2 + end + next
	}
	return nil
}

// classByte is whether c may stand in a class: an ASCII letter or digit,
// a ., an _ or a space.
func classByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '_' || c == ' '
}

// sameKind is whether a and b are both lower case letters, both upper
// case or both digits, so a range between them holds nothing else.
func sameKind(a, b byte) bool {
	kind := func(c byte) int {
		switch {
		case 'a' <= c && c <= 'z':
			return 1
		case 'A' <= c && c <= 'Z':
			return 2
		case '0' <= c && c <= '9':
			return 3
		}
		return 0
	}
	return kind(a) != 0 && kind(a) == kind(b)
}

// brace writes the {...} at s[i] and returns its length: a choice of
// strings, a range of numbers, or, with no comma in it, itself.
func (t *translator) brace(s string, i, depth int) (int, error) {
	end := closingBrace(s, i)
	if end < 0 {
		return 0, errors.New("a { that no } closes, which editorconfig-core-js reads otherwise than the others")
	}
	inner := s[i+1 : end]
	alts := splitTop(inner)
	if len(alts) > 1 {
		return end - i + 1, t.choice(alts, depth)
	}
	if m := numberRange.FindStringSubmatch(inner); m != nil {
		if depth > 0 {
			return 0, errors.New("a {n1..n2} inside a choice of strings, which the cores read differently")
		}
		return end - i + 1, t.numberRange(m[1], m[2])
	}
	if strings.Contains(inner, "..") || strings.ContainsAny(inner, "*?[{") {
		return 0, fmt.Errorf("the brace {%s}, which the cores read differently", inner)
	}
	t.both(regexp.QuoteMeta("{" + inner + "}"))
	return end - i + 1, nil
}

// closingBrace is the index of the } that closes the { at s[i], or -1.
func closingBrace(s string, i int) int {
	depth := 0
	for k := i; k < len(s); k++ {
		switch s[k] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

// splitTop splits s at each comma outside the braces it holds.
func splitTop(s string) []string {
	var out []string
	depth, from := 0, 0
	for k := range len(s) {
		switch s[k] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[from:k])
				from = k + 1
			}
		}
	}
	return append(out, s[from:])
}

// choice writes a choice of the strings alts, each a glob of its own.
func (t *translator) choice(alts []string, depth int) error {
	t.wild = true
	t.both("(?:")
	for k, a := range alts {
		if strings.Contains(a, "/") || strings.Contains(a, "**") {
			return fmt.Errorf("the choice {%s} holds a / or a **, which the cores read differently", strings.Join(alts, ","))
		}
		if k > 0 {
			t.both("|")
		}
		if err := t.translate(a, depth+1, false); err != nil {
			return err
		}
	}
	t.both(")")
	return nil
}

// numberRange writes the range {lo..hi}, whose bounds the match then
// holds the captured digits to.
func (t *translator) numberRange(lo, hi string) error {
	if !canonical.MatchString(lo) || !canonical.MatchString(hi) {
		return fmt.Errorf("the range {%s..%s} has a bound with a leading zero, -0 or more than 9 digits, which the cores read differently", lo, hi)
	}
	l, _ := strconv.Atoi(lo)
	h, _ := strconv.Atoi(hi)
	if l > h {
		return fmt.Errorf("the range {%s..%s} runs backwards, which editorconfig-core-js matches and the others do not", lo, hi)
	}
	t.numbers = append(t.numbers, [2]int{l, h})
	t.both(`([+-]?[0-9]+)`)
	return nil
}

// match reports whether g matches path, a path from the root, or names
// why the cores would not all agree.
func (g glob) match(path string) (bool, error) {
	subject := "/" + path
	if g.narrow && strings.ContainsFunc(path, func(r rune) bool { return r > 0x7f }) {
		return false, errors.New("a ? or a class, against a path that is not ASCII, which editorconfig-core-c matches a byte at a time and the others a character at a time")
	}
	m := g.re.FindStringSubmatch(subject)
	if (m != nil) != g.loose.MatchString(subject) {
		return false, errors.New("a class [!...] at a /, which editorconfig-core-js does not match and the others do")
	}
	if m == nil || g.numbers == nil {
		return m != nil, nil
	}
	// editorconfig-core-c and -py refuse a number that starts with 0, the
	// number 0 too, and -js matches it.
	if m[1] == "0" || !canonical.MatchString(m[1]) {
		return false, fmt.Errorf("the number %s against {%d..%d}, with a sign, a leading zero, or more than 9 digits, or the number 0, which the cores read differently", m[1], g.numbers[0], g.numbers[1])
	}
	n, _ := strconv.Atoi(m[1])
	return g.numbers[0] <= n && n <= g.numbers[1], nil
}
