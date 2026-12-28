package dockerbuild

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// attrType is how bake decodes and merges an attribute the kind reads.
type attrType int

const (
	_       attrType = iota
	str              // a string; a later definition replaces it
	strList          // a list of strings; a later one replaces it, and bake drops "" and repeats
	strMap           // a map of strings; a later one adds its keys, a null skipped
	ctxMap           // contexts: as strMap, but a null is refused and "" dropped
)

// readAttrs are the attributes of a target the kind reads, by type
// (bake.Target.Merge and normalize, buildx 0.39.1).
var readAttrs = map[string]attrType{
	"context": str, "dockerfile": str, "target": str,
	"tags": strList, "platforms": strList,
	"args": strMap, "labels": strMap, "contexts": ctxMap,
}

// readAttrNames are readAttrs' names in the order a message lists them.
func readAttrNames() []string {
	return []string{"context", "contexts", "dockerfile", "args", "labels", "tags", "target", "platforms"}
}

// resolved is a target as bake resolves it: its attributes the kind reads
// after its blocks and the targets it inherits are merged; whether its
// inherits are a value the file computes, which leaves every value of it
// not literal; and the environment variables that replace its inherits,
// under which every value of it holds.
type resolved struct {
	attrs   map[string]*value
	tainted bool
	env     []string
	at
}

// resolver resolves the targets of a definition, each once.
type resolver struct {
	ev   *evaluator
	done map[string]*resolved
	busy map[string]bool
}

// resolve is the target name as bake resolves it (bake.Config.target): its
// blocks merged in order, then the targets it inherits merged in the order
// it names them, each resolved alike, and its own merged over them; then
// what bake drops dropped and its defaults filled in. A target that
// inherits one it is already resolving inherits nothing from it, as bake
// skips it. A target it names that no file defines is an error, as bake
// refuses it.
func (r *resolver) resolve(name string) (*resolved, error) {
	if t, ok := r.done[name]; ok {
		return t, nil
	}
	r.busy[name] = true
	own, inherits, err := r.own(name)
	if err != nil {
		return nil, err
	}
	t := &resolved{attrs: map[string]*value{}, tainted: own.tainted, env: own.env, at: own.at}
	for _, parent := range inherits {
		if r.busy[parent] {
			continue
		}
		if _, ok := r.ev.d.targets[parent]; !ok {
			return nil, own.errorf("the target %s inherits %s, which no file defines, and bake refuses it", name, strconv.Quote(parent))
		}
		p, err := r.resolve(parent)
		if err != nil {
			return nil, err
		}
		merge(t, p)
		t.tainted, t.env = t.tainted || p.tainted, union(t.env, p.env)
	}
	merge(t, own)
	normalize(t)
	delete(r.busy, name)
	r.done[name] = t
	return t, nil
}

// own is the target name's blocks merged in order, before inheritance,
// and the targets they inherit, in order. A target whose inherits are not
// a list of literal names is tainted and inherits nothing the kind reads.
func (r *resolver) own(name string) (*resolved, []string, error) {
	blocks := r.ev.d.targets[name]
	t := &resolved{attrs: map[string]*value{}, at: blocks[0].at}
	var inherits []string
	for _, b := range blocks {
		bt, names, ok, err := r.block(name, b)
		if err != nil {
			return nil, nil, err
		}
		inherits, t.tainted, t.env = append(inherits, names...), t.tainted || !ok, union(t.env, bt.env)
		merge(t, bt)
	}
	return t, inherits, nil
}

// block is one block of the target name: the attributes the kind reads,
// evaluated and checked as bake's decode checks them, and the names it
// inherits, with whether they are literal.
func (r *resolver) block(name string, b *block) (*resolved, []string, bool, error) {
	bt := &resolved{attrs: map[string]*value{}, at: b.at}
	var inherits []string
	literal := true
	for attr, n := range b.attrs {
		if readAttrs[attr] == 0 && attr != "inherits" {
			continue
		}
		v, err := r.ev.value(n)
		if err != nil {
			return nil, nil, false, err
		}
		if attr == "inherits" {
			inherits, literal, err = inherited(v, name)
			bt.env = envOf(v)
		} else {
			err = conform(name, attr, v)
			bt.attrs[attr] = v
		}
		if err != nil {
			return nil, nil, false, err
		}
	}
	return bt, inherits, literal, nil
}

// inherited is the names inherits v lists, and whether it is literal: a
// list of literal strings, or null.
func inherited(v *value, target string) ([]string, bool, error) {
	switch v.kind {
	case null:
		return nil, true, nil
	case sequence:
		var names []string
		for _, item := range v.items {
			if item.kind != scalar || !item.literal {
				return nil, false, nil
			}
			names = append(names, item.text)
		}
		return names, true, nil
	case scalar:
		if !v.literal {
			return nil, false, nil
		}
	default:
	}
	return nil, false, v.errorf("the target %s inherits a value that is no list of names, which bake refuses", target)
}

// conform refuses v for the attribute attr of target when bake's decode
// would refuse it: a list or a map for a string, a scalar the file writes
// or a map for a list, a scalar or a list for a map, and a null, a list
// or a map inside a list or a map, but a null in a map that drops it. A
// value the file computes may be any, and is left to be not literal.
func conform(target, attr string, v *value) error {
	typ := readAttrs[attr]
	want := map[attrType]valueKind{str: scalar, strList: sequence, strMap: object, ctxMap: object}[typ]
	if v.kind == null || v.kind == scalar && !v.literal || v.kind == want {
		return conformParts(target, attr, typ, v)
	}
	return v.errorf("the target %s sets %s to %s, where bake takes %s", target, attr, kindText(v.kind), kindText(want))
}

// conformParts refuses a part of a list or a map bake's decode refuses.
func conformParts(target, attr string, typ attrType, v *value) error {
	for _, part := range slices.Concat(v.items, v.vals) {
		if part.kind == scalar || part.kind == null && typ == strMap {
			continue
		}
		return part.errorf("the target %s sets in %s %s, where bake takes a string", target, attr, kindText(part.kind))
	}
	return nil
}

// kindText names a kind of value in a message.
func kindText(k valueKind) string {
	return [...]string{scalar: "a string", sequence: "a list", object: "a map", null: "null"}[k]
}

// merge merges src's attributes into dst's as bake.Target.Merge does: a
// string or a list replaces dst's, unless null; a map adds each key, a
// null value skipped. A map the file computes, on either side, makes the
// merged map one the file computes. A null the environment may replace
// leaves what it skips under the same variables (skip).
func merge(dst, src *resolved) {
	for attr, v := range src.attrs {
		old := dst.attrs[attr]
		if v.kind == null {
			mergeNull(dst, attr, v)
			continue
		}
		switch typ := readAttrs[attr]; {
		case typ != strMap && typ != ctxMap:
			dst.attrs[attr] = v
		case v.kind != object:
			dst.attrs[attr] = v
		case unset(old):
			dst.attrs[attr] = mergeMaps(&value{kind: object, literal: true, at: v.at}, v)
		case old.kind == object:
			dst.attrs[attr] = mergeMaps(old, v)
		}
		// Otherwise old is a map the file computes, which v's keys do not
		// make known, so it stays.
	}
}

// mergeNull merges the null v of attr into dst, which keeps what skip
// keeps.
func mergeNull(dst *resolved, attr string, v *value) {
	if kept := skip(dst.attrs[attr], v); kept != nil {
		dst.attrs[attr] = kept
	}
}

// unset reports whether v sets nothing: nil, or a null a merge kept for
// its condition (skip).
func unset(v *value) bool { return v == nil || v.kind == null }

// skip is what is kept where a merge skips the null v over old: old, under
// the environment variables that replace v; or, where old is nil, v itself
// when such a variable may replace it, so a later merge of the blocks it
// stands in still skips what lies under it with that condition; else nil.
func skip(old, v *value) *value {
	if old != nil {
		return old.under(v.env)
	}
	if len(v.env) > 0 {
		return v
	}
	return nil
}

// mergeMaps is old with each key of v set, a null skipped (skip).
func mergeMaps(old, v *value) *value {
	out := *old
	out.keys, out.vals = slices.Clone(old.keys), slices.Clone(old.vals)
	for i, k := range v.keys {
		j := slices.Index(out.keys, k)
		var was *value
		if j >= 0 {
			was = out.vals[j]
		}
		put := v.vals[i]
		if put.kind == null {
			put = skip(was, put)
		}
		switch {
		case put == nil:
		case j >= 0:
			out.vals[j] = put
		default:
			out.keys, out.vals = append(out.keys, k), append(out.vals, put)
		}
	}
	return &out
}

// normalize drops what bake's normalize drops (bake.Target.normalize):
// from a list of tags or platforms each "" and each repeat, and from
// contexts each "" value. A list with an item the file computes may lose any
// item, so every item of it is not literal.
func normalize(t *resolved) {
	for _, attr := range []string{"tags", "platforms"} {
		if v := t.attrs[attr]; v != nil && v.kind == sequence {
			t.attrs[attr] = deduped(v)
		}
	}
	if v := t.attrs["contexts"]; v != nil && v.kind == object {
		out := *v
		out.keys, out.vals = nil, nil
		for i, k := range v.keys {
			if e := v.vals[i]; !e.literal || e.text != "" {
				out.keys, out.vals = append(out.keys, k), append(out.vals, e)
			}
		}
		t.attrs["contexts"] = &out
	}
}

// withDefaults is t with bake's defaults filled in where a target bake
// builds sets none (bake.Config.ResolveTarget): a context of "." and a
// dockerfile of Dockerfile where none is set or it is "", each at the
// line of the target's first block, under the environment variables that
// replace the "". A target it inherits keeps none, so they are filled in
// last.
func withDefaults(t *resolved) *resolved {
	out := *t
	out.attrs = maps.Clone(t.attrs)
	for attr, def := range map[string]string{"context": ".", "dockerfile": "Dockerfile"} {
		if v := out.attrs[attr]; v == nil || v.literal && v.text == "" {
			out.attrs[attr] = (&value{kind: scalar, text: def, literal: true, at: t.at}).under(envOf(v))
		}
	}
	return &out
}

// deduped is the list v without "" and repeats, the first of each kept,
// or with every item not literal when one is not. Where the environment
// may replace an item, it may change what is dropped and so the index of
// every item after it, so each item holds under the variables of all.
func deduped(v *value) *value {
	v = v.under(envOf(v))
	out := *v
	out.items = nil
	if slices.ContainsFunc(v.items, func(e *value) bool { return !e.literal }) {
		for _, e := range v.items {
			c := *e
			c.literal = false
			out.items = append(out.items, &c)
		}
		return &out
	}
	seen := map[string]bool{}
	for _, e := range v.items {
		if e.text != "" && !seen[e.text] {
			seen[e.text] = true
			out.items = append(out.items, e)
		}
	}
	return &out
}

// built is the target name as bake builds it: resolved, with the
// platforms bake checks checked, and its defaults filled in.
func (r *resolver) built(name string) (*resolved, error) {
	t, err := r.resolve(name)
	if err != nil {
		return nil, err
	}
	if err := checkPlatforms(name, t); err != nil {
		return nil, err
	}
	return withDefaults(t), nil
}

// checkPlatforms refuses the target name t when bake refuses a platform
// it sets, as buildx's platformutil.Parse does for every target it builds
// or prints (bake.TargetsToBuildOpt). A platform the file computes is left
// to be not literal.
func checkPlatforms(name string, t *resolved) error {
	v := t.attrs["platforms"]
	if v == nil || v.kind != sequence {
		return nil
	}
	for _, p := range v.items {
		if why := platformRefusal(p.text); p.literal && why != "" {
			return p.errorf("the target %s sets the platform %s, which bake refuses: %s", name, strconv.Quote(p.text), why)
		}
	}
	return nil
}

// platformPart, platformOS, knownOS and knownArch are containerd's
// (platforms.Parse, normalizeOS and normalizeArch, containerd/platforms
// v1.0.0-rc.5, which buildx 0.39.1 pins), copied rather than linked: the
// checks are a few lines, and the module would bring the OCI image spec.
var (
	platformPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	platformOS   = regexp.MustCompile(`^([A-Za-z0-9_-]+)(?:\(([A-Za-z0-9_.%-]*)((?:\+[A-Za-z0-9_.%-]+)*)\))?$`)
	knownOS      = strings.Fields("aix android darwin macos dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris windows zos")
	knownArch    = strings.Fields("386 i386 amd64 x86_64 x86-64 amd64p32 arm armhf armel armbe arm64 aarch64 arm64be ppc64 ppc64le loong64 mips mipsle mips64 mips64le mips64p32 mips64p32le ppc riscv riscv64 s390 s390x sparc sparc64 wasm")
)

// platformRefusal is why bake refuses the platform p, "" when it takes it:
// platforms between commas each, local in any case, and else one as
// containerd parses it, with no *, an OS with an optional version and
// features in parentheses whose % escapes decode, at most two components
// after it, and as a lone component an OS or an architecture containerd
// knows, in any case.
func platformRefusal(p string) string {
	if list := strings.Split(p, ","); len(list) > 1 {
		for _, q := range list {
			if why := platformRefusal(q); why != "" {
				return why
			}
		}
		return ""
	}
	if strings.EqualFold(p, "local") {
		return ""
	}
	return containerdRefusal(p)
}

// containerdRefusal is why containerd's platforms.Parse refuses p, ""
// when it takes it (platformRefusal). Parse checks each component before
// it counts them, so a fourth component it refuses, such as the empty one
// of linux/arm/v7/, is named before the count.
func containerdRefusal(p string) string {
	parts := strings.SplitN(p, "/", 4)
	osPart := platformOS.FindStringSubmatch(parts[0])
	switch {
	case strings.Contains(p, "*"):
		return "containerd takes no wildcard"
	case osPart == nil:
		return strconv.Quote(parts[0]) + " is no OS containerd takes"
	case !escapesDecode(osPart[2] + osPart[3]):
		return fmt.Sprintf("the OS version or features of %s hold a %% that is no escape", strconv.Quote(parts[0]))
	case len(parts) == 1 && !slices.Contains(knownOS, strings.ToLower(osPart[1])) && !slices.Contains(knownArch, strings.ToLower(p)):
		return "containerd knows no OS or architecture of that name"
	}
	if why := componentRefusal(parts[1:]); why != "" || len(parts) < 4 {
		return why
	}
	return "containerd takes an OS, an architecture and a variant at most"
}

// componentRefusal is why containerd refuses one of the components of a
// platform after its OS, "" when it takes them all.
func componentRefusal(parts []string) string {
	for _, part := range parts {
		if !platformPart.MatchString(part) {
			return strconv.Quote(part) + " is no component containerd takes"
		}
	}
	return ""
}

// escapesDecode reports whether each % of s starts an escape of two hex
// digits, as url.PathUnescape requires.
func escapesDecode(s string) bool {
	for i := range len(s) {
		if s[i] == '%' && (i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2])) {
			return false
		}
	}
	return true
}

// isHex reports whether c is a hex digit.
func isHex(c byte) bool { return strings.IndexByte("0123456789abcdefABCDEF", c) >= 0 }
