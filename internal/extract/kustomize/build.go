package kustomize

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
)

// stream is the objects of one origin on their way through kustomize
// build: the objects one kustomization file makes, which pass through
// the transformers of the files above it, or one ConfigMap a generator
// makes. It holds the value the field has so far.
type stream struct {
	// val is the value a file gave the field, nil while none has: the
	// namespace, the name prefix so far, the image's newName, or the
	// ConfigMap's value of the key.
	val *check.Value
	// unsure is whether something errata does not read may have changed
	// the field, or which object a later step matches.
	unsure bool
	// image is the image's name as it stands, starting at the spec's, and
	// tag and digest the tag and digest a file gave it. tail is whether a
	// file has set them, so errata knows what follows the name; suffix is
	// the tagSuffix appended to the manifest's tag before that.
	image       string
	tag, digest *check.Value
	tail        bool
	suffix      *check.Value
	// id is the ConfigMap's name and namespace, ids those it had before,
	// and made where its generator stands. For the objects of an origin,
	// id.name is the prefix and suffix their names have taken, and
	// id.namespace the namespace a file gave them, "" for none.
	id   resID
	ids  []resID
	made check.Location
	// origin is where the objects enter the build, for every stream but a
	// generated ConfigMap: the file, then a NUL, then what in it makes
	// them, with {} for the file. ghost is whether the read's field is none of theirs: the read
	// is a generator's key, or its transformer passes over them.
	origin string
	ghost  bool
	// guess is whether errata only takes the file to make objects: it is
	// a Kustomization that names no resource.
	guess bool
	// idUnsure is whether something errata does not read may have renamed
	// the objects.
	idUnsure bool
	// objs are the objects of the origin errata reads, with their ids as
	// they stand, and opaque is whether it holds objects errata cannot
	// read: a remote's, a chart's, a plugin's, or a manifest's it cannot
	// parse or that is over the limits.
	objs   []resource
	opaque bool
}

// resID is a ConfigMap's name and namespace, the namespace as kustomize's
// EffectiveNamespace reads it.
type resID struct{ name, namespace string }

// effective is the namespace ns as kustomize compares it: none is default.
func effective(ns string) string {
	if ns == "" {
		return "default"
	}
	return ns
}

// unsure marks every object of ss as one something errata does not read
// may change, its names included.
func unsure(ss []*stream) {
	for _, s := range ss {
		s.unsure, s.idUnsure = true, true
	}
}

// origin is the objects that enter the build at file by what, a ghost
// when the read's field is none of theirs.
func (w *walk) origin(file, what string, ghost bool) *stream {
	return &stream{image: w.x.spec.Name, origin: file + "\x00" + what, ghost: ghost || w.x.spec.Read == readConfigMap}
}

// unseen are the objects a remote or a generator plugin adds at file,
// which errata does not read, by what: of unknown content, but the same
// objects on every route to file.
func (w *walk) unseen(file, what string) []*stream {
	s := w.origin(file, what, false)
	s.unsure, s.opaque = true, true
	return []*stream{s}
}

// grow is ss with more after it, refused past core.MaxValues at file.
func (w *walk) grow(file string, ss []*stream, more ...*stream) ([]*stream, error) {
	if len(ss)+len(more) > core.MaxValues {
		return nil, core.TooManyValues(file)
	}
	return append(ss, more...), nil
}

// join is ss with sub, the objects of a resource, after it, as kustomize's
// MergeAccumulator appends them; file is the resource's. Objects that
// reach the build twice with the same names and namespaces are refused,
// as kustomize's Append refuses an id it holds already.
func (w *walk) join(file string, ss, sub []*stream) ([]*stream, error) {
	if err := w.spend(file, len(ss)+len(sub)); err != nil {
		return nil, err
	}
	have := map[string][]*stream{}
	for _, s := range ss {
		have[idKey(s)] = append(have[idKey(s)], s)
	}
	for _, s := range sub {
		for _, o := range have[idKey(s)] {
			if err := clash(file, o, s); err != nil {
				return nil, err
			}
		}
	}
	return w.grow(file, ss, sub...)
}

// idKey is what two streams share when their objects may have one id: a
// generated ConfigMap's name and namespace, or an origin and the prefix
// and suffix its objects' names have taken.
func idKey(s *stream) string {
	if s.origin == "" {
		return "\x00" + s.id.name + "\x00" + s.id.namespace
	}
	return s.origin + "\x00" + s.id.name
}

// clash refuses o and s, which share an idKey at file, when their objects have
// one id. Objects of one origin in two namespaces may still clash, since
// a cluster scoped object takes no namespace, so their values are not
// literal, though their names are sure; objects that something errata
// does not read may rename may clash too, and their names stay unsure.
func clash(file string, o, s *stream) error {
	switch {
	case s.origin == "":
		return fmt.Errorf("%s: the ConfigMap %s in the namespace %s, which %s and %s make, comes in twice, which kustomize refuses", file, core.Quote(s.id.name), core.Quote(s.id.namespace), o.made, s.made)
	case o.guess || s.guess:
		return nil
	case o.idUnsure || s.idUnsure:
		unsure([]*stream{o, s})
		return nil
	case o.id.namespace != s.id.namespace:
		o.unsure, s.unsure = true, true
		return nil
	}
	at, what, _ := strings.Cut(s.origin, "\x00")
	return fmt.Errorf("%s: %s reach the build twice, on two routes that give them the same names and namespace, which kustomize refuses", file, strings.ReplaceAll(what, "{}", at))
}

// generate runs the generator step of k, the file of l, over ss: the
// objects the file makes enter here, when it makes any, with own, those of
// its manifest files and remotes, and its configMapGenerator and
// secretGenerator entries run over them (creates), as do, for a read of a
// generator's key, the values of its configMapGenerator entries. A
// generator plugin may change every object and add its own.
func (w *walk) generate(l level, k *kfile, ss []*stream, own held) ([]*stream, error) {
	var err error
	o := w.made(l.file, k, own)
	if o != nil {
		ss, err = w.join(l.file, ss, []*stream{o})
	}
	if err == nil && w.x.spec.Read == readConfigMap {
		ss, err = w.configMaps(l, k, ss)
	}
	if err == nil {
		err = w.creates(l.file, k, ss, o)
	}
	if o != nil && k.helm {
		o.opaque = true
	}
	if err != nil || !k.unread.generators {
		return ss, err
	}
	unsure(ss)
	return w.join(l.file, ss, w.unseen(l.file, "the objects the generators plugins of {} make"))
}

// made is the objects k, the file file, makes, nil for none: the objects
// of own, its manifest files and remotes, a generated ConfigMap or Secret,
// or the objects a chart renders, which errata cannot read and which
// kustomize's HelmChartInflationGenerator adds after the ConfigMaps and
// Secrets. A
// Kustomization that names no resource errata takes to hold objects for a
// read of a field the transformers set, a guess that two routes to it do
// not clash on, since kustomize may build it to none.
func (w *walk) made(file string, k *kfile, own held) *stream {
	ghost := !w.makes(k, own.direct)
	switch {
	case own.direct || k.configMaps || k.helm:
		o := w.origin(file, "the objects {} makes", ghost)
		o.objs, o.opaque = own.objs, own.opaque
		return o
	case ghost || w.x.spec.Read == readConfigMap:
		return nil
	}
	o := w.origin(file, "the objects {} makes", false)
	o.guess = true
	return o
}

// creates runs the configMapGenerator and then the secretGenerator
// entries of k, the file file, over the objects of ss, each as kustomize's
// appendReplaceOrMerge absorbs what it generates, and adds the objects
// they make to o, the file's own. An entry matches an object of its kind,
// name and namespace by any id it has had. One with the behavior merge or
// replace must match one object, and one with none or create, none.
func (w *walk) creates(file string, k *kfile, ss []*stream, o *stream) error {
	for _, g := range k.made {
		if err := w.create(file, g, ss, o); err != nil {
			return err
		}
	}
	return nil
}

// create runs the entry g of the file file over ss. An entry whose name,
// namespace or behavior errata cannot read makes an object of an id it
// cannot tell, and one whose match errata cannot tell leaves no value
// literal.
func (w *walk) create(file string, g madeEntry, ss []*stream, o *stream) error {
	if !g.known {
		o.opaque, w.loose = true, true
		return nil
	}
	n, known, err := w.tally(file, ss, g.id.equals)
	if err == nil {
		err = absorbed(fmt.Sprintf("%s:%d: the %s generator %s", file, g.line, g.id.kind, core.Quote(g.id.name)), g, n, known)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		o.objs = append(o.objs, resource{cur: g.id})
	}
	w.loose = w.loose || !known
	return nil
}

// absorbed refuses the entry g, at at, as appendReplaceOrMerge refuses it
// when n objects of the build match its id: more than one, one for an
// entry that creates, and none, where errata knows every id, for one that
// merges or replaces.
func absorbed(at string, g madeEntry, n int, known bool) error {
	switch {
	case n > 1:
		return fmt.Errorf("%s matches %d objects of the build, which kustomize refuses", at, n)
	case n == 1 && !g.changes:
		return fmt.Errorf("%s makes again a %s the build holds, which kustomize refuses unless its behavior is merge or replace", at, g.id.kind)
	case n == 0 && g.changes && known:
		return fmt.Errorf("%s merges into or replaces a %s in the namespace %s that no object of the build is, which kustomize refuses", at, g.id.kind, core.Quote(g.id.space()))
	}
	return nil
}

// makes reports whether k, whose resources name a manifest or a remote
// when direct, makes objects the read's transformer acts on: a manifest,
// a generated ConfigMap or Secret, the objects a chart renders, or, for a
// Kustomization that names no resource, objects errata takes it to hold.
// kustomize's NamespaceTransformer passes over the objects a chart
// renders, and no image is in a generated ConfigMap.
func (w *walk) makes(k *kfile, direct bool) bool {
	if direct || k.kind != kindComponent && len(k.resources) == 0 {
		return true
	}
	switch w.x.spec.Read {
	case readNamespace:
		return k.configMaps
	case readPrefix:
		return k.configMaps || k.helm
	}
	return k.helm
}

// configMaps runs the configMapGenerator entries of k, the file of l,
// over ss, each in turn as kustomize's appendReplaceOrMerge absorbs what
// it generates: an entry matches the ConfigMap of its name and namespace,
// by any name and namespace that ConfigMap has had. With no match, an
// entry of the spec's name makes a ConfigMap; with one, merge sets the
// keys the entry gives over the ConfigMap's, replace sets the entry's
// alone, and any other behavior is refused, as kustomize refuses it. A
// merge or replace with no match changes a ConfigMap errata does not read,
// so the value it gives is not literal; one that matches two ConfigMaps
// is refused.
func (w *walk) configMaps(l level, k *kfile, ss []*stream) ([]*stream, error) {
	if len(k.generators) == 0 {
		return ss, nil
	}
	by, err := w.index(l.file, ss)
	if err != nil {
		return nil, err
	}
	for _, g := range k.generators {
		id := resID{g.name, effective(g.namespace)}
		made, err := w.absorb(l, g, by[id])
		if err != nil {
			return nil, err
		}
		if made != nil {
			if ss, err = w.grow(l.file, ss, made); err != nil {
				return nil, err
			}
			by[id] = append(by[id], made)
		}
	}
	return ss, nil
}

// index is the ConfigMaps of ss by each name and namespace they have had.
func (w *walk) index(file string, ss []*stream) (map[resID][]*stream, error) {
	by := map[resID][]*stream{}
	for _, s := range ss {
		if err := w.spend(file, 1+len(s.ids)); err != nil {
			return nil, err
		}
		if s.origin != "" {
			continue
		}
		seen := map[resID]bool{}
		for _, id := range append(s.ids, s.id) {
			if !seen[id] {
				seen[id] = true
				by[id] = append(by[id], s)
			}
		}
	}
	return by, nil
}

// absorb runs the entry g of the file of l over matches, the ConfigMaps
// it matches, and returns the ConfigMap it makes, if any.
func (w *walk) absorb(l level, g generator, matches []*stream) (*stream, error) {
	at := check.Location{File: l.file, Line: g.line}
	if err := conflict(at, g, matches); err != nil {
		return nil, err
	}
	if len(matches) == 0 && g.name != w.x.spec.Name {
		return nil, nil
	}
	v, err := w.generated(l, g)
	if err != nil {
		return nil, err
	}
	if len(matches) == 1 {
		if s := matches[0]; g.behavior == "replace" || v != nil {
			s.val = v
		}
		return nil, nil
	}
	return &stream{val: v, unsure: changes(g), id: resID{g.name, effective(g.namespace)}, made: at}, nil
}

// changes reports whether g changes a ConfigMap made before it: its
// behavior is merge or replace.
func changes(g generator) bool { return g.behavior == "merge" || g.behavior == "replace" }

// conflict refuses the entry g, at at, matching more than one ConfigMap,
// or matching one with a behavior other than merge or replace, as
// kustomize's appendReplaceOrMerge refuses it.
func conflict(at check.Location, g generator, matches []*stream) error {
	switch {
	case len(matches) > 1:
		return fmt.Errorf("%s: the ConfigMap generator %s matches the ConfigMaps %s and %s make, which kustomize refuses", at, core.Quote(g.name), matches[0].made, matches[1].made)
	case len(matches) == 1 && !changes(g):
		return fmt.Errorf("%s: the ConfigMap generator %s makes again the ConfigMap %s makes, which kustomize refuses unless its behavior is merge or replace", at, core.Quote(g.name), matches[0].made)
	}
	return nil
}

// generated is the value the entry g of the file of l gives the spec's
// key, from its literals and its env files, nil when it gives none. A key
// it sets twice is refused, as kustomize refuses it, and so is one a
// files item sets, whose value is that file's whole text.
func (w *walk) generated(l level, g generator) (*check.Value, error) {
	if len(g.files) > 0 {
		f := g.files[0]
		return nil, fmt.Errorf("%s:%d: the key %s of the ConfigMap generator %s is the whole text of the file %s; read that file with another extractor", l.file, f.line, core.Quote(w.x.spec.Key), core.Quote(g.name), core.Quote(f.text))
	}
	vs := g.literals
	for _, e := range g.envs {
		got, err := w.envFile(l, e)
		if err != nil {
			return nil, err
		}
		vs = append(vs, got...)
	}
	switch len(vs) {
	case 0:
		return nil, nil
	case 1:
		return &vs[0], nil
	}
	return nil, fmt.Errorf("%s:%d: the ConfigMap generator %s sets the key %s more than once, at %s and %s, which kustomize refuses", l.file, g.line, core.Quote(g.name), core.Quote(w.x.spec.Key), vs[0].At, vs[1].At)
}

// transform runs k's transformers, the file of l's, over ss in kustomize's
// order (the builtin list of configureBuiltinTransformers, then
// transformers): patchesStrategicMerge and patches, namespace, namePrefix,
// nameSuffix, labels and patchesJson6902, replicas, images, then
// replacements and transformers. Each object and each images entry over
// each is a step. A patch may change any field, and only a strategic
// merge patch with no target, no options and no $patch keeps every id.
// An object on which kustomize refuses the walk of a builtin transformer
// the file runs, or of the name reference transformer, which every build
// runs, leaves no value literal (breaks).
func (w *walk) transform(l level, k *kfile, ss []*stream) error {
	file := l.file
	w.walkFields(k, ss)
	if err := w.patchAll(l, k, ss); err != nil {
		return err
	}
	if k.unread.before {
		for _, s := range ss {
			s.unsure = true
		}
	}
	if err := w.renameAll(file, k, ss); err != nil {
		return err
	}
	if k.unread.middle {
		unsure(ss)
	}
	if err := w.replicas(file, k, ss); err != nil {
		return err
	}
	if err := w.retagAll(file, k, ss); err != nil {
		return err
	}
	if k.unread.after {
		unsure(ss)
	}
	return nil
}

// renameAll runs the namespace, namePrefix and nameSuffix of k, the file
// file's, over ss, a step for each object, and refuses the objects its
// namespace gives one id.
func (w *walk) renameAll(file string, k *kfile, ss []*stream) error {
	for _, s := range ss {
		if err := w.spend(file, 1+len(s.objs)); err != nil {
			return err
		}
		w.rename(k, s)
	}
	if k.namespace == nil {
		return nil
	}
	if err := collide(file, ss); err != nil {
		return err
	}
	return w.distinct(file, ss)
}

// retagAll runs the images entries of k, the file file's, over ss for a
// read of an image, a step for each entry over each object.
func (w *walk) retagAll(file string, k *kfile, ss []*stream) error {
	if w.x.spec.Read != readImages {
		return nil
	}
	if err := w.spend(file, len(ss)*len(k.images)); err != nil {
		return err
	}
	for _, s := range ss {
		for _, e := range k.images {
			s.retag(e)
		}
	}
	return nil
}

// collide refuses the objects of ss that the namespace of file has given
// one id, as kustomize's NamespaceTransformer refuses an ID conflict:
// objects of one origin that reached the build on routes that gave them
// other namespaces, each with the same names, now share theirs too. As
// join does, it passes over objects errata only takes a file to make, and
// makes the values of objects something errata does not read may rename
// not literal.
func collide(file string, ss []*stream) error {
	by := map[string][]*stream{}
	for _, s := range ss {
		if !s.guess {
			by[idKey(s)] = append(by[idKey(s)], s)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(by)) {
		g := by[key]
		if len(g) < 2 {
			continue
		}
		sure := slices.DeleteFunc(slices.Clone(g), func(s *stream) bool { return s.origin != "" && s.idUnsure })
		if len(sure) >= 2 {
			return fmt.Errorf("%w; here its namespace gives them one id, which kustomize's NamespaceTransformer refuses as an ID conflict", clash(file, sure[0], sure[1]))
		}
		unsure(g)
	}
	return nil
}

// rename runs k's namespace, namePrefix and nameSuffix over s. The
// namespace a file sets replaces any before it, so what errata does not
// read before it no longer bears on it. Prefixes stack, the outer one
// first.
func (w *walk) rename(k *kfile, s *stream) {
	if s.origin != "" || w.x.spec.Read == readConfigMap {
		s.rename(k)
	}
	s.renameObjects(k)
	switch w.x.spec.Read {
	case readNamespace:
		if k.namespace != nil {
			s.val, s.unsure = k.namespace, false
		}
	case readPrefix:
		if k.prefix != nil {
			s.val = joined(k.prefix, s.val, k.prefix.At)
		}
	}
}

// rename runs k's namespace, namePrefix and nameSuffix over the id of s.
// A generated ConfigMap keeps each name and namespace it had, since a
// later generator may match any of them, and one errata cannot tell the
// id of gives a value that is not literal.
func (s *stream) rename(k *kfile) {
	for i, f := range []*check.Value{k.namespace, k.prefix, k.suffix} {
		if f == nil {
			continue
		}
		s.idUnsure = s.idUnsure || f.NotLiteral
		if s.origin == "" {
			s.ids = append(s.ids, s.id)
			s.unsure = s.unsure || f.NotLiteral
		}
		switch i {
		case 0:
			s.id.namespace = effective(f.Text)
		case 1:
			s.id.name = f.Text + s.id.name
		default:
			s.id.name += f.Text
		}
	}
}

// joined is the text of a then b at at, literal when both are; b nil is a
// alone.
func joined(a, b *check.Value, at check.Location) *check.Value {
	if b == nil {
		return a
	}
	return &check.Value{Text: a.Text + b.Text, At: at, NotLiteral: a.NotLiteral || b.NotLiteral}
}

// imageTail is what kustomize's IsImageMatched allows after the name an
// images entry gives: a tag, then a digest, of any algorithm as v0.21.3
// allows; v0.21.1 allows only sha256 (tailMatches, otherDigest).
const imageTail = `(:[a-zA-Z0-9_.{}-]*)?(@[a-zA-Z0-9]+([.+_-][a-zA-Z0-9]+)*:[a-zA-Z0-9_.{}-]*)?$`

// retag runs the images entry e over s as kustomize's imageTagUpdater
// does: when e's name matches the image, a newName renames it, a newTag
// or a digest replaces both the tag and the digest, and a tagSuffix
// appends to the tag. A tag errata cannot name, the manifest's, stays
// unnamed with a suffix after it. A newName that kustomize's Split would
// part into a name and a tag, and a newTag with an @, which Split would
// part into a tag and a digest, make the value not literal.
func (s *stream) retag(e image) {
	match, sure := s.matches(e)
	if !sure {
		s.unsure = true
	}
	if !match {
		return
	}
	if e.newName != nil {
		s.image, s.val = e.newName.Text, e.newName
		s.unsure = s.unsure || e.newName.NotLiteral || !splitsAsName(e.newName.Text)
	}
	s.setTail(e)
}

// setTail runs the newTag, digest or tagSuffix of e, an entry that
// matches the image of s, over its tag and digest.
func (s *stream) setTail(e image) {
	switch {
	case e.newTag != nil:
		s.tag, s.digest, s.tail, s.suffix = e.newTag, e.digest, true, nil
		s.unsure = s.unsure || strings.Contains(e.newTag.Text, "@")
	case e.digest != nil:
		s.tag, s.digest, s.tail, s.suffix = nil, e.digest, true, nil
	case e.tagSuffix != nil:
		s.addSuffix(e.tagSuffix)
	}
}

// addSuffix appends suffix to the tag of s and drops its digest. With no
// tag a file set, the tag is the suffix when a file set the digest, and
// the manifest's tag, which errata cannot name, with the suffix after it
// otherwise.
func (s *stream) addSuffix(suffix *check.Value) {
	switch {
	case s.tag != nil:
		s.tag = joined(s.tag, suffix, suffix.At)
	case s.tail:
		s.tag = suffix
	case s.suffix != nil:
		s.suffix = joined(s.suffix, suffix, suffix.At)
	default:
		s.suffix = suffix
	}
	s.digest = nil
}

// matches reports whether e matches the image of s, and whether errata
// can tell. Once a file has set the tag or the digest, errata knows the
// whole reference kustomize matches e's pattern against, its name, tag
// and digest, and matches it so, sure when e's name and the tag and
// digest are literal: a tag or digest kustomize's pattern does not allow
// stops every later entry matching. Before that, it matches the name
// alone, since the manifest's tag may be any; a suffix appended to that
// tag with a byte no tag holds stops a later entry of a name errata can
// tell matching.
func (s *stream) matches(e image) (match, sure bool) {
	if s.tail {
		return s.tailMatches(e)
	}
	match, sure = imageMatch(e, s.image)
	switch {
	case s.suffix == nil:
		return match, sure
	case !literal(s.suffix):
		return match, false
	case sure && !tagText.MatchString(s.suffix.Text):
		return false, true
	}
	return match, sure
}

// tailMatches reports whether e matches the image of s, once a file has
// set its tag or digest, and whether errata can tell: e's name and the
// tag and digest are literal, and the supported versions agree. Only
// kustomize v5.8.3 (api v0.21.3) matches a digest that is not sha256, so
// a match by one leaves errata unsure.
func (s *stream) tailMatches(e image) (match, sure bool) {
	match = e.pattern != nil && e.pattern.MatchString(s.image+s.tailText())
	return match, e.nameKnown && literal(s.tag) && literal(s.digest) && (!match || s.digest == nil || strings.HasPrefix(s.digest.Text, "sha256:"))
}

// tailText is what follows the name of the image of s, once a file has set
// its tag or digest: a colon and the tag, then an at sign and the digest.
func (s *stream) tailText() string {
	var b strings.Builder
	if s.tag != nil {
		b.WriteString(":" + s.tag.Text)
	}
	if s.digest != nil {
		b.WriteString("@" + s.digest.Text)
	}
	return b.String()
}

// literal reports whether v is none or literal.
func literal(v *check.Value) bool { return v == nil || !v.NotLiteral }

// tagText is a tag of the bytes kustomize's IsImageMatched allows in one.
var tagText = regexp.MustCompile(`^[a-zA-Z0-9_.{}-]*$`)

// splitsAsName reports whether kustomize's image.Split takes all of name
// as the name: it holds no colon or at sign past its first slash, or
// anywhere when its first slash is its first byte or it has none.
func splitsAsName(name string) bool {
	if i := strings.Index(name, "/"); i > 0 {
		name = name[i:]
	}
	return !strings.ContainsAny(name, ":@")
}

// imageMatch reports whether kustomize's IsImageMatched matches an image
// of the name name, with any tag or digest after it, by the entry e, and
// whether errata can tell. A name with no regular expression syntax but
// dots, and no colon or at sign, matches as many bytes as it is long,
// each dot one byte: it can then match a tag only where the name is
// shorter than e's and e has a dot just past it, or longer with a colon
// or at sign just past e's length. Any other name errata cannot tell.
func imageMatch(e image, name string) (match, sure bool) {
	match = e.pattern != nil && e.pattern.MatchString(name)
	plain := strings.ReplaceAll(e.name, ".", "")
	if !e.nameKnown || regexp.QuoteMeta(plain) != plain || strings.ContainsAny(e.name, ":@") {
		return match, false
	}
	n := len(name)
	switch {
	case len(e.name) > n:
		return match, e.name[n] != '.'
	case len(e.name) < n:
		return match, !strings.ContainsAny(name[len(e.name):len(e.name)+1], ":@")
	}
	return match, true
}

// value is the value s ends with of the spec's field, nil for none a file
// gives it, not literal when something errata does not read may change it.
func (w *walk) value(s *stream) *check.Value {
	if s.ghost {
		return nil
	}
	v := s.val
	if w.x.spec.Read == readImages {
		switch w.x.spec.Field {
		case "newTag":
			v = s.tag
		case "digest":
			v = s.digest
		}
	}
	if v == nil {
		return nil
	}
	out := *v
	out.NotLiteral = out.NotLiteral || s.unsure
	return &out
}

// result is the values the objects end with, one for each text and
// place, not literal when any object it comes from is unsure, and none
// literal where marked says. In a repository where Flux substitutes, a
// value that holds a variable it replaces is not literal, whatever the
// object's substitute mark says, which errs toward not literal. None is refused: no file gives an object the
// field, or only a remote errata never fetches may.
func (w *walk) result(ss []*stream) ([]check.Value, error) {
	if w.holds(func(u unread) bool { return u.whole }) {
		unsure(ss)
	}
	out := slices.Clone(w.charts)
	if w.x.spec.Read != readCharts {
		out = w.values(ss)
	}
	marked := w.marked(ss)
	for i := range out {
		out[i].NotLiteral = out[i].NotLiteral || marked || w.substitutes && gitopsres.FluxVariable(out[i].Text)
	}
	if len(out) > 0 {
		return out, nil
	}
	if len(w.remote) > 0 {
		return nil, fmt.Errorf("%s: no kustomization file in the repository states %s for an object kustomize builds; the remote %s may, and errata never fetches it", w.x.File, w.x.spec.what(), strings.Join(w.remote, ", "))
	}
	return nil, fmt.Errorf("%s: no kustomization file states %s for an object kustomize builds", w.x.File, w.x.spec.what())
}

// marked reports whether no value of the read is literal. For a value
// the build writes into objects, that is where a file the read parsed may
// fail the build (unread.fails), where errata cannot tell whether an
// entry that must match an object does, whether a patch applies, or
// whether kustomize can walk an object's fields (loose), and where the build holds an object errata cannot identify
// (hidden). A chart's version is the file's own text, which no step of
// the build changes, so none of those marks it (the owner, 2026-12-01):
// only what reading the entry marks does, no repo, a range, a template.
func (w *walk) marked(ss []*stream) bool {
	return w.x.spec.Read != readCharts && (w.loose || w.hidden(ss) || w.holds(func(u unread) bool { return u.fails }))
}

// hidden reports whether the build of ss holds an object errata cannot
// identify, beside which a second object of its id may hide, which
// kustomize refuses and errata cannot see: the objects of a remote, a
// chart, a generator plugin or a manifest errata cannot read (opaque), and
// those a transformers plugin may add; and, where the build holds two
// objects or more, objects something errata does not read may have
// renamed (idUnsure). Objects a renaming step errata reads acts on keep
// ids errata knows, so they do not count.
func (w *walk) hidden(ss []*stream) bool {
	if w.holds(func(u unread) bool { return u.adds }) {
		return true
	}
	n, renamed := 0, false
	for _, s := range ss {
		if s.opaque {
			return true
		}
		n += len(s.objs)
		renamed = renamed || s.idUnsure && len(s.objs) > 0
	}
	return renamed && n > 1
}

// values are the values the objects of ss end with, one for each text
// and place, not literal when any object it comes from is unsure.
func (w *walk) values(ss []*stream) []check.Value {
	var out []check.Value
	at := map[string]int{}
	for _, s := range ss {
		v := w.value(s)
		if v == nil {
			continue
		}
		key := v.Text + "\x00" + v.At.String()
		if i, ok := at[key]; ok {
			out[i].NotLiteral = out[i].NotLiteral || v.NotLiteral
			continue
		}
		at[key] = len(out)
		out = append(out, *v)
	}
	return out
}

// holds reports whether a file the read parsed holds a step errata does
// not read that has marks, such as vars, configurations or crds, which may
// change any object of the build (unread.whole).
func (w *walk) holds(marks func(unread) bool) bool {
	for _, k := range w.parsed {
		if marks(k.unread) {
			return true
		}
	}
	return false
}

// what names what s reads, for a message.
func (s Spec) what() string {
	switch s.Read {
	case readImages:
		return fmt.Sprintf("the %s of the image %s", s.Field, core.Quote(s.Name))
	case readCharts:
		return "the version of the chart " + core.Quote(s.Name)
	case readConfigMap:
		return fmt.Sprintf("the key %s of the ConfigMap generator %s", core.Quote(s.Key), core.Quote(s.Name))
	}
	return s.Read
}
