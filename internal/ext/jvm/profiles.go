package jvm

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// activation is what a document's spring.config.activate says: the
// profile expressions of on-profile, any of which activates it, and
// whether on-cloud-platform names a platform.
type activation struct {
	exprs []string
	cloud bool
	line  int
}

func (a activation) none() bool { return len(a.exprs) == 0 && !a.cloud }

// activationOf is d's activation. on-profile is one value, its
// expressions split at commas as the binder splits a value into a list,
// or a list of expressions.
func activationOf(d *sdoc) (activation, error) {
	var a activation
	names, line, err := listIn(d, onProfileKey, "spring.config.activate.on-profile")
	if err != nil {
		return a, err
	}
	if line != 0 && len(names) == 0 {
		return a, fmt.Errorf("%s:%d: spring.config.activate.on-profile names no profile, which Spring Boot refuses", d.file, line)
	}
	a.exprs, a.line = names, line
	cloud, _, err := relatedIn(d, onCloudKey, "spring.config.activate.on-cloud-platform")
	if err != nil {
		return a, err
	}
	if cloud != nil {
		a.cloud = true
		if a.line == 0 {
			a.line = cloud.line
		}
	}
	return a, nil
}

// matches reports whether the profiles activate the document: any of its
// expressions holds.
func (a activation) matches(profiles []string) (bool, error) {
	if len(a.exprs) == 0 {
		return true, nil
	}
	for _, x := range a.exprs {
		ok, err := profileExpr(x, profiles)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// listIn is the names d sets under the name of elements key: its one
// value split at commas, each trimmed, an empty value naming none; or each
// item of its list, trimmed. line is the line of the first, 0 when d sets
// none. A value the plugin cannot read as a name is refused: one that
// holds a placeholder, one YAML restates, an empty name beside others, and
// but in a profile expression, a name of other characters than a profile's.
func listIn(d *sdoc, key []string, name string) ([]string, int, error) {
	one, items, err := relatedIn(d, key, name)
	switch {
	case err != nil:
		return nil, 0, err
	case one != nil:
		items = []*entry{one}
	case items == nil:
		return nil, 0, nil
	}
	var out []string
	for _, e := range items {
		if out, err = namesIn(d, e, key, name, out); err != nil {
			return nil, 0, err
		}
	}
	return out, items[0].line, nil
}

// namesIn adds to out the names of e, a value of d under key, written
// name, each once, refusing what listIn refuses.
func namesIn(d *sdoc, e *entry, key []string, name string, out []string) ([]string, error) {
	if strings.Contains(e.text, "${") || e.restated {
		return nil, fmt.Errorf("%s:%d: %s is %s, which Spring Boot reads as other text, and the plugin does not say which profiles it names", d.file, e.line, name, strconv.Quote(e.text))
	}
	parts := strings.Split(e.text, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if err := checkProfileName(p, len(parts) > 1, !slices.Equal(key, onProfileKey)); err != nil {
			return nil, fmt.Errorf("%s:%d: %s %w", d.file, e.line, name, err)
		}
		if p != "" {
			out = appendNew(out, p)
		}
	}
	return out, nil
}

// checkProfileName refuses p, one name of a list: empty beside others,
// or, when strict, not a profile's name.
func checkProfileName(p string, several, strict bool) error {
	switch {
	case p == "" && several:
		return errors.New("holds an empty name, and the plugin does not say how Spring Boot reads it")
	case p != "" && strict && !profileName.MatchString(p):
		return fmt.Errorf("names %s, not a name of letters, digits, - and _, and the plugin does not say which files Spring Boot reads for it", strconv.Quote(p))
	}
	return nil
}

// listOver is the names the highest document of docs that sets them sets.
func listOver(docs []*sdoc, key []string, name string) ([]string, bool, error) {
	for i := len(docs) - 1; i >= 0; i-- {
		names, line, err := listIn(docs[i], key, name)
		if err != nil || line != 0 {
			return names, line != 0, err
		}
	}
	return nil, false, nil
}

// decideProfiles are the profiles Spring Boot accepts, from the entry's
// profiles, or the files' spring.profiles.active when it names none, and
// the files' includes, groups and default, as Spring's Profiles class
// decides them: the included profiles, from the highest document's first,
// then the active ones, each once; the default ones when there are none;
// then each with its group's profiles after it, depth first.
func (m *springModel) decideProfiles(plain []*sdoc) ([]string, error) {
	active := m.s.profiles
	if !m.s.given {
		var err error
		if active, _, err = listOver(plain, activeKey, "spring.profiles.active"); err != nil {
			return nil, err
		}
	}
	var activated []string
	for i := len(plain) - 1; i >= 0; i-- {
		names, _, err := listIn(plain[i], includeKey, "spring.profiles.include")
		if err != nil {
			return nil, err
		}
		activated = appendNew(activated, names...)
	}
	activated = appendNew(activated, active...)
	if len(activated) == 0 {
		defaults, set, err := listOver(plain, defaultKey, "spring.profiles.default")
		if err != nil {
			return nil, err
		}
		if activated = defaults; !set {
			activated = []string{"default"}
		}
	}
	groups, err := groupsOf(plain)
	if err != nil {
		return nil, err
	}
	return expand(activated, groups)
}

func appendNew(to []string, names ...string) []string {
	for _, n := range names {
		if !slices.Contains(to, n) {
			to = append(to, n)
		}
	}
	return to
}

// groupsOf is each profile group the documents set, from the highest
// document that sets it, as the binder binds a map: each key from the
// highest source.
func groupsOf(docs []*sdoc) (map[string][]string, error) {
	groups := map[string][]string{}
	for i := len(docs) - 1; i >= 0; i-- {
		d := docs[i]
		names, err := groupNames(d)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if _, ok := groups[name]; ok {
				continue
			}
			el, _ := element(name)
			members, _, err := listIn(d, append(slices.Clone(groupKey), el), "spring.profiles.group."+name)
			if err != nil {
				return nil, err
			}
			groups[name] = members
		}
	}
	return groups, nil
}

// groupNames are the groups d sets, by the name the file writes: one of
// lower case letters, digits and -, under spring.profiles.group written
// so. A name written otherwise is refused: the plugin does not say which
// profile Spring Boot reads it as.
func groupNames(d *sdoc) ([]string, error) {
	var out []string
	for _, e := range d.entries {
		name, err := groupOf(d, &e)
		if err != nil {
			return nil, err
		}
		if name != "" {
			out = appendNew(out, name)
		}
	}
	return out, nil
}

// groupOf is the group e sets, "" when it sets none.
func groupOf(d *sdoc, e *entry) (string, error) {
	if e.el == nil {
		if strings.HasPrefix(loose(e.key), "springprofilesgroup") {
			return "", fmt.Errorf("%s:%d: %s, which the plugin does not read as a profile group as Spring Boot does", d.file, e.line, strconv.Quote(e.key))
		}
		return "", nil
	}
	if relate(e.el, groupKey) != member {
		return "", nil
	}
	name, ok := strings.CutPrefix(e.key, "spring.profiles.group.")
	name, _, _ = strings.Cut(name, "[")
	if !ok || !groupName.MatchString(name) || len(e.el) > 5 {
		return "", fmt.Errorf("%s:%d: %s, which the plugin does not read as a profile group as Spring Boot does; write spring.profiles.group.<name> with a name of lower case letters, digits and -", d.file, e.line, strconv.Quote(e.key))
	}
	return name, nil
}

// expand is profiles with each one's group after it, depth first, each
// once (Profiles.expandProfiles), refused when a name is not a profile's.
func expand(profiles []string, groups map[string][]string) ([]string, error) {
	stack := slices.Clone(profiles)
	slices.Reverse(stack)
	var out []string
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if slices.Contains(out, cur) {
			continue
		}
		if !profileName.MatchString(cur) {
			return nil, fmt.Errorf("the profile %s is not a name of letters, digits, - and _, and the plugin does not say which files Spring Boot reads for it", strconv.Quote(cur))
		}
		out = append(out, cur)
		members := slices.Clone(groups[cur])
		slices.Reverse(members)
		stack = append(stack, members...)
	}
	return out, nil
}

// groupName is a profile group's name as the plugin reads one.
var groupName = regexp.MustCompile(`^[a-z0-9-]{1,128}$`)

// errMalformed is Spring's refusal of a profile expression.
var errMalformed = errors.New("a malformed profile expression, which Spring Boot refuses")

// profileExpr reports whether the profile expression x holds for the
// accepted profiles, as Spring's ProfilesParser reads it: names, !, & and
// | between them, and parentheses, with & and | never mixed without
// parentheses.
func profileExpr(x string, profiles []string) (bool, error) {
	p := &exprParser{tokens: exprTokens(x), profiles: profiles}
	return p.parse(ctxTop)
}

// exprTokens are x's tokens as StringTokenizer cuts them at ( ) & | and !,
// each trimmed, the empty ones left out.
func exprTokens(x string) []string {
	var out []string
	start := 0
	add := func(t string) {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	for i := range len(x) {
		if strings.IndexByte("()&|!", x[i]) >= 0 {
			add(x[start:i])
			add(x[i : i+1])
			start = i + 1
		}
	}
	add(x[start:])
	return out
}

type exprContext uint8

const (
	ctxTop exprContext = iota
	ctxParen
	ctxNegate
)

type exprParser struct {
	tokens   []string
	profiles []string
}

// exprLevel is one level of an expression as parse reads it: its
// elements so far and the one operator between them.
type exprLevel struct {
	elems []bool
	op    string
}

// parse is ProfilesParser.parseTokens: the elements of one level and the
// one operator between them.
func (p *exprParser) parse(ctx exprContext) (bool, error) {
	var l exprLevel
	for len(p.tokens) > 0 {
		tok := p.tokens[0]
		p.tokens = p.tokens[1:]
		v, done, err := p.token(tok, ctx, &l)
		if err != nil || done {
			return v, err
		}
	}
	return merge(l.elems, l.op)
}

// token reads tok into l; done says the level ends with the value v.
func (p *exprParser) token(tok string, ctx exprContext, l *exprLevel) (v, done bool, err error) {
	switch tok {
	case "(", "!":
		return p.nested(tok, ctx, l)
	case "&", "|":
		if l.op != "" && l.op != tok {
			return false, true, errMalformed
		}
		l.op = tok
	case ")":
		return closeLevel(ctx, l)
	default:
		v := slices.Contains(p.profiles, tok)
		if ctx == ctxNegate {
			return v, true, nil
		}
		l.elems = append(l.elems, v)
	}
	return false, false, nil
}

// closeLevel reads a ): the level's value, which ends a parenthesis, or
// at the top stands as one element of a new level.
func closeLevel(ctx exprContext, l *exprLevel) (v, done bool, err error) {
	v, err = merge(l.elems, l.op)
	if err != nil || ctx == ctxParen {
		return v, true, err
	}
	l.elems, l.op = []bool{v}, ""
	return false, false, nil
}

// nested reads the expression a ( or a ! starts, as one element of l, or
// as the whole of a negation's operand.
func (p *exprParser) nested(tok string, ctx exprContext, l *exprLevel) (v, done bool, err error) {
	sub := ctxParen
	if tok == "!" {
		sub = ctxNegate
	}
	if v, err = p.parse(sub); err != nil {
		return false, true, err
	}
	if tok == "!" {
		v = !v
	} else if ctx == ctxNegate {
		return v, true, nil
	}
	l.elems = append(l.elems, v)
	return false, false, nil
}

// merge is the elements of one level joined by op: & or |, or none for one.
func merge(elems []bool, op string) (bool, error) {
	if len(elems) == 0 {
		return false, errMalformed
	}
	if op == "&" {
		return !slices.Contains(elems, false), nil
	}
	return slices.Contains(elems, true), nil
}
