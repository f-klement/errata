package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// selectorKeys are the keys of a kubernetes object, as k8s.Object writes
// them.
var selectorKeys = []string{"apiVersion", "kind", "namespace", "name"}

// selector reads raw, the object of a kubernetes entry, as the k8s.Object
// it selects. Each key must be one of selectorKeys, spelled as written
// there, and each value a string: the config holds the object as written,
// so encoding/json's case-blind match and its silent reading of a number
// as no string are refused here, as the config refuses them in any other
// key. A null value is the key left out, as encoding/json reads it into a
// string; an object left out selects nothing, which the k8s reader
// refuses for its kind.
func selector(raw json.RawMessage) (k8s.Object, error) {
	var sel k8s.Object
	if len(raw) == 0 {
		return sel, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return sel, fmt.Errorf("%s: object is a mapping of kind, apiVersion, namespace and name, as for k8s", Key)
	}
	fields := map[string]*string{"apiVersion": &sel.APIVersion, "kind": &sel.Kind, "namespace": &sel.Namespace, "name": &sel.Name}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		field, ok := fields[k]
		if !ok {
			return sel, unknownSelectorKey(k)
		}
		if json.Unmarshal(m[k], field) != nil {
			return sel, fmt.Errorf("%s: object.%s is %s, not a string; write it quoted", Key, k, m[k])
		}
	}
	return sel, nil
}

// unknownSelectorKey refuses k, a key of a kubernetes object that is none
// of selectorKeys: one in another case names the spelling, and any other
// says where a provider's own keys go.
func unknownSelectorKey(k string) error {
	for _, want := range selectorKeys {
		if strings.EqualFold(k, want) {
			return fmt.Errorf("%s: object: key %q must be spelled %q", Key, k, want)
		}
	}
	return fmt.Errorf("%s: object.%s: kubernetes selects objects by kind, apiVersion, namespace and name, as for k8s; a mapping of a provider's own keys, read with read, is the object of a provider other than kubernetes", Key, k)
}

// kubernetesKeys are the keys s sets that select in a kubernetes object,
// which an entry of another provider does not take.
func kubernetesKeys(s Spec) []string {
	var out []string
	for _, k := range []struct {
		name string
		set  bool
	}{{"container", s.Container != ""}, {"port", s.Port != ""}, {"volume", s.Volume != ""}, {"path", s.Path != ""}, {"as", s.As != ""}, {"fields", s.Fields != nil}, {"object_fields", s.ObjectFields != nil}, {"pinned", s.Pinned != nil}, {"orphans", s.Orphans != nil}} {
		if k.set {
			out = append(out, k.name)
		}
	}
	return out
}

// buildOwn is the extractor of s, an entry of a provider other than
// kubernetes, which reads through p: the provider reads what its own
// object names and replies with files, and read's reader reads each.
func buildOwn(s Spec, p provider.Provider) (check.Extractor, error) {
	form := fmt.Sprintf("for provider %s write object, a mapping of the provider's own keys that names what it reads, and read, the reader of the files it replies with, such as read: {ini: {key: options}}", s.Provider)
	switch keys := kubernetesKeys(s); {
	case len(keys) > 0:
		return nil, fmt.Errorf("%s: only a kubernetes object takes %s; %s", Key, strings.Join(keys, ", "), form)
	case !names(s.Object):
		return nil, fmt.Errorf("%s: object names nothing to read; %s", Key, form)
	case s.Read == nil:
		return nil, fmt.Errorf("%s: read names no reader; %s", Key, form)
	}
	if err := checkHosts(s); err != nil {
		return nil, err
	}
	r, err := newReplyReader(*s.Read)
	if err != nil {
		return nil, err
	}
	x := &ownExtractor{s: s, reader: r, provider: p}
	if err := x.checked(); err != nil {
		return nil, err
	}
	return x, nil
}

// checked asks x's provider, when it checks specs, what it said at load of
// x's object, or of it on each host its list names (checkedOn): a refusal
// is the entry's config error, and a failure to ask makes the entry, or
// that host's read, fail when it runs.
func (x *ownExtractor) checked() error {
	c, ok := x.provider.(provider.SpecChecker)
	switch {
	case !ok:
		return nil
	case x.s.Hosts != nil:
		return x.checkedOn(c)
	}
	refused, failed := c.Checked(x.s.Object, x.reader.kind)
	if refused != nil {
		return fmt.Errorf("%s: %w", Key, refused)
	}
	x.failed = failed
	return nil
}

// checkedOn asks c what it said at load of x's object on each host its
// list names: a host it refuses is the entry's config error, naming the
// host, and one errata could not ask about fails that host's read when
// the entry runs. Hosts another extractor gives are asked about then.
func (x *ownExtractor) checkedOn(c provider.SpecChecker) error {
	var errs []error
	for _, h := range x.s.Hosts.List {
		refused, failed := c.Checked(objectOn(x.s.Object, h), x.reader.kind)
		switch {
		case refused != nil:
			errs = append(errs, fmt.Errorf("%s: host %q: %w", Key, h, refused))
		case failed != nil:
			if x.failedOn == nil {
				x.failedOn = map[string]error{}
			}
			x.failedOn[h] = failed
		}
	}
	return errors.Join(errs...)
}

// OwnReader is the key of the reader s reads its provider's own object
// with, such as exists or ini, and whether s reads one: it names a
// provider other than kubernetes, an object with a key and one reader.
// config sends each such entry's object and reader to its provider at
// load (protocol 4's spec request), and Build then asks the provider what
// it said (provider.SpecChecker).
func OwnReader(s Spec) (string, bool) {
	if s.Provider == "" || s.Provider == Kubernetes || s.Read == nil || !names(s.Object) || len(kubernetesKeys(s)) > 0 {
		return "", false
	}
	r, err := newReplyReader(*s.Read)
	return r.kind, err == nil
}

// names reports whether raw is a mapping with a key: the provider's own
// object, which says what to read.
func names(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && len(m) > 0
}

// probe is the file a reply reader is built for at load, to refuse there
// what it would refuse for any file, in words about the reply. The
// reply's own paths come at read, where the reader is built again for
// each, so a reader that chooses by the file's name, as ini chooses its
// dialect, chooses by the reply's path.
const probe = "the reply's file"

// replyReader is the reader read names, as the config wrote it: its kind
// and its keys, which it builds again for each file of a reply, under the
// file's path.
type replyReader struct {
	kind string
	spec map[string]json.RawMessage
}

// placeKeys are the keys of a reader that say where it reads, which the
// reply decides: each file of it, under its path, within live's
// max_bytes.
var placeKeys = []string{"file", "files", "max_bytes"}

// newReplyReader is the reader of r, refused when it names its own file
// or bound, or reads anything but the one file it is handed.
func newReplyReader(r extract.Spec) (replyReader, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return replyReader{}, fmt.Errorf("%s: read: %w", Key, err)
	}
	var kinds map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &kinds); err != nil || len(kinds) != 1 {
		return replyReader{}, fmt.Errorf("%s: read sets exactly one reader, such as ini or text", Key)
	}
	var rr replyReader
	for kind, spec := range kinds {
		rr = replyReader{kind: kind, spec: spec}
	}
	if err := rr.placeless(); err != nil {
		return replyReader{}, err
	}
	if rr.exists() {
		return rr, nil
	}
	if _, err := rr.at(probe, core.DefaultMaxBytes); err != nil {
		return replyReader{}, err
	}
	return rr, nil
}

// placeless refuses rr when it sets one of placeKeys, which the reply
// decides.
func (rr replyReader) placeless() error {
	for _, k := range placeKeys {
		if v, ok := rr.spec[k]; ok && !unset(v) {
			return fmt.Errorf("%s: read.%s.%s: the reader reads each file of the reply, under the reply's path and within the entry's max_bytes; leave out %s", Key, rr.kind, k, k)
		}
	}
	return nil
}

// existsKind is the kind of extract.Spec that says whether a file is at
// a name (ADR 0006), filestat's exists.
const existsKind = "exists"

// exists reports whether rr is exists, which reads no file's bytes: under
// read it says whether the provider found what its object names, true for
// each file of the reply and false for a reply of none (existence).
func (rr replyReader) exists() bool { return rr.kind == existsKind }

// unset reports whether v is a value a spec writes for a key left out.
func unset(v json.RawMessage) bool {
	switch string(v) {
	case `""`, "0", "null":
		return true
	}
	return false
}

// at is the reader built to read file, at most maxBytes of it, from the
// bytes it is handed.
func (rr replyReader) at(file string, maxBytes int64) (core.FileReader, error) {
	m := maps.Clone(rr.spec)
	var err error
	if m["file"], err = json.Marshal(file); err != nil {
		return nil, err
	}
	if m["max_bytes"], err = json.Marshal(maxBytes); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{rr.kind: m})
	if err != nil {
		return nil, err
	}
	var s extract.Spec
	if json.Unmarshal(raw, &s) != nil {
		return nil, rr.notOneFile()
	}
	x, err := extract.Build(s)
	if err != nil {
		return nil, fmt.Errorf("%s: read: %w", Key, err)
	}
	fr, ok := x.(core.FileReader)
	if !ok {
		return nil, rr.notOneFile()
	}
	return fr, nil
}

// notOneFile refuses rr's kind, which reads no file from the bytes it is
// handed: one that takes no file and bound, such as env, or that reads
// more than one file's bytes, such as exists or sudoers.
func (rr replyReader) notOneFile() error {
	return fmt.Errorf("%s: read: %s does not read one file from the bytes it is handed, so it cannot read a file of the reply; name a reader of one file, such as ini, text or yaml", Key, rr.kind)
}

// ownExtractor runs one entry of a provider other than kubernetes.
type ownExtractor struct {
	s        Spec
	reader   replyReader
	provider provider.Provider
	// failed is why errata could not ask the provider at load whether it
	// reads the object, which makes the entry unknown; failedOn is that
	// for each host of a list errata could not ask about, which makes the
	// host's read fail.
	failed   error
	failedOn map[string]error
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *ownExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith sends the provider the entry's object and reads each file of
// its reply with the entry's reader, which spends one budget across them
// as a file set's readers do. Each value is at the reply's path of its
// file, at the line the reader gives, marked as no file of the
// repository. A gap is check.Unreached, which skips the rule. A reply of
// no file says nothing is at what the object names: exists reads it as
// false (ADR 0006), and any other reader fails, whatever allow_empty says,
// since it was asked for a value in a file that is not there. On a witness
// the reply is the fixture's recorded one (onWitness) and the provider is
// not asked; on a record the recorder of ctx gets the reply.
//
// An entry with hosts reads its object on each host (readHosts), after
// asking the provider about hosts another extractor gave (asked), and
// each value carries the host it was read on. On a witness each host's
// reply is the one the fixture records below the host's directory
// (withHost), and no provider is asked about the hosts either; on a record
// each host's reply goes there.
func (x *ownExtractor) ExtractWith(ctx context.Context, root string, values map[string][]check.Value) ([]check.Value, error) {
	if x.failed != nil {
		return nil, fmt.Errorf("%s: %w", Key, x.failed)
	}
	if x.s.Hosts != nil {
		return x.extractHosts(ctx, root, values)
	}
	r, err := x.filesReader(ctx, root)
	if err != nil {
		return nil, err
	}
	vs, gap, err := x.readOn(ctx, r, x.s.Object)
	if gap != "" {
		return nil, &check.Unreached{Gap: gap}
	}
	return vs, err
}

// extractHosts is ExtractWith for an entry with hosts. A witness or a
// record refuses hosts whose directories in a fixture would not each be
// the host's own (check.HostDirs) before any read, and a witness asks the
// provider nothing, so hosts from another extractor are not asked about
// there.
func (x *ownExtractor) extractHosts(ctx context.Context, root string, values map[string][]check.Value) ([]check.Value, error) {
	r, err := x.filesReader(ctx, root)
	if err != nil {
		return nil, err
	}
	hosts, err := x.hostsOf(values)
	if err != nil {
		return nil, err
	}
	_, witness := check.RealRoot(ctx)
	if witness || check.RecorderOf(ctx) != nil {
		if _, err := check.HostDirs(hosts); err != nil {
			return nil, fmt.Errorf("%s: a fixture records each host's reply in a directory of its own, and %w", Key, err)
		}
	}
	if x.s.Hosts.From != "" && !witness {
		if err := x.asked(ctx, hosts); err != nil {
			return nil, err
		}
	}
	return x.readHosts(ctx, r, hosts)
}

// readOn sends the provider object and reads each file of its reply, or
// returns its gap.
func (x *ownExtractor) readOn(ctx context.Context, r provider.FilesReader, object json.RawMessage) ([]check.Value, string, error) {
	maxBytes := core.MaxBytes(x.s.MaxBytes)
	files, gap, err := r.ReadFiles(ctx, object, maxBytes)
	switch {
	case gap != "":
		return nil, gap, nil
	case err != nil:
		return nil, "", fmt.Errorf("%s: %s could not read %s: %w", Key, x.provider.Name(), object, err)
	}
	if err := record(ctx, x.provider.Name(), files); err != nil {
		return nil, "", err
	}
	switch {
	case x.reader.exists():
		return x.existence(files, object), "", nil
	case len(files) == 0:
		return nil, "", x.noFile(ctx, object)
	}
	vs, err := x.readAll(files, maxBytes)
	return vs, "", err
}

// noFile is the error of a reply of no file to object for a reader
// other than exists. On a witness the reply is the fixture's
// check.NoFile, which the message names, since no provider was asked.
func (x *ownExtractor) noFile(ctx context.Context, object json.RawMessage) error {
	if _, ok := check.RealRoot(ctx); ok {
		dir, _, err := replyAt(ctx, x.provider.Name())
		if err != nil {
			return err
		}
		return fmt.Errorf("%s: the witness records %s%s, a reply of no file, and only exists under read takes one; commit the file the rule reads below %s/ instead", Key, dir, check.NoFile, dir)
	}
	return fmt.Errorf("%s: %s replied with no file for %s, so nothing is there; a live check names what the system should hold, so allow_empty does not apply, and exists under read makes no file false", Key, x.provider.Name(), object)
}

// filesReader is what the entry reads its reply through: on a witness the
// reply the fixture at root records, and otherwise the provider, or why it
// cannot read.
func (x *ownExtractor) filesReader(ctx context.Context, root string) (provider.FilesReader, error) {
	if recorded, ok := onWitness(ctx, root, x.provider.Name()); ok {
		return recorded, nil
	}
	r, why := readsAs[provider.FilesReader](x.provider)
	if why != "" {
		return nil, fmt.Errorf("%s: %s", Key, why)
	}
	return r, nil
}

// existence is exists' values over files, the reply to object: true at
// each file's path, or false for a reply of none, at the provider's name
// and the object, which name what is not there, since no reply path does.
// Each is marked as no file of the repository.
func (x *ownExtractor) existence(files []provider.File, object json.RawMessage) []check.Value {
	if len(files) == 0 {
		return []check.Value{{Text: "false", At: check.Location{File: x.provider.Name() + " " + string(object), Missing: true}}}
	}
	out := make([]check.Value, len(files))
	for i, f := range files {
		out[i] = check.Value{Text: "true", At: check.Location{File: f.Path, Missing: true}}
	}
	return out
}

// readAll reads each of files, the reply, with the entry's reader, which
// spends one budget across them, each within maxBytes. A value at a path
// the provider marks is not literal, and a read of no value where a mark
// may hide one fails (marked).
func (x *ownExtractor) readAll(files []provider.File, maxBytes int64) ([]check.Value, error) {
	spent := &core.Spent{}
	out := []check.Value{}
	for _, f := range files {
		rd, err := x.reader.at(f.Path, maxBytes)
		if err != nil {
			return nil, err
		}
		vs, err := rd.FromShared(f.Data, spent)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", Key, err)
		}
		for i := range vs {
			vs[i].At.Missing = true
		}
		vs, err = x.marked(f, vs, maxBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}
