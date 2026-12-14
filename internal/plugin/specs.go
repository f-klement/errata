package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// OwnRead is a live entry that reads its provider's own object: the
// provider it names, the reader that reads the reply, by its key, and the
// object as the config wrote it, which the read sends as its spec.
type OwnRead struct {
	Provider string
	Reader   string
	Object   json.RawMessage
}

// specKey is what a plugin's spec result is kept under: the reader and
// the object, as written.
type specKey struct {
	reader, object string
}

// specVerdict is what a spec request found of one entry: refused, the
// plugin's refusal, which is a config error; failed, why errata could not
// ask, which makes the entry unknown when it runs; or neither, and root,
// the paths the read reads as root. atRun marks a verdict of a request a
// rule sent while it ran (Ask), of an object no load asked about.
type specVerdict struct {
	refused, failed error
	root            []string
	atRun           bool
}

// A Provider says at load whether it reads an entry's own object
// (provider.SpecChecker), and while a rule runs of an object on a host
// another extractor gave (provider.SpecAsker).
var (
	_ provider.SpecChecker = (*Provider)(nil)
	_ provider.SpecAsker   = (*Provider)(nil)
)

// CheckSpecs sends each provider plugin of protocol 4 that provides read,
// among reads' providers, one spec request at load that carries each of
// its entries once, and keeps each result with its entry (Checked). A
// plugin that provides read in protocol 2 or 3 gets none, since those
// versions have no spec request, and its entries are refused (oldProtocol);
// a plugin errata cannot run gets none either, and its entries a run
// reports as before. Either one, like a plugin the lock does not pin, is
// recorded as a plugin that cannot declare its root paths (RootPaths). A
// request that fails, or a reply errata refuses, fails every entry it
// carried. A nil set holds no plugin, and records nothing.
func (s *Set) CheckSpecs(ctx context.Context, reads []OwnRead) {
	if s == nil {
		return
	}
	var order []string
	byName := map[string][]OwnRead{}
	for _, r := range reads {
		if _, ok := byName[r.Provider]; !ok {
			order = append(order, r.Provider)
		}
		byName[r.Provider] = append(byName[r.Provider], r)
	}
	for _, name := range order {
		s.checkPlugin(ctx, name, byName[name])
	}
}

// checkPlugin sends the plugin name its spec request for reads, or records
// why no request can ask it (unchecked).
func (s *Set) checkPlugin(ctx context.Context, name string, reads []OwnRead) {
	if !s.Has(name) {
		s.unchecked(name, errors.New(NotPinned(name)))
		return
	}
	p := s.plugin(ctx, name)
	switch {
	case p.unusable != nil:
		s.unchecked(name, p.unusable)
	case p.oldProtocol() != nil:
		s.unchecked(name, p.oldProtocol())
	case p.checks():
		p.checkSpecs(ctx, reads, false)
	}
}

// unchecked records that the plugin name has entries that read its own
// object, and no spec request could ask it of them, for err.
func (s *Set) unchecked(name string, err error) {
	if s.cannotDeclare == nil {
		s.cannotDeclare = map[string]error{}
	}
	s.cannotDeclare[name] = err
}

// checkSpecs sends reads, entries of p, in one spec request, each entry
// once, and keeps each result, marked atRun when a rule asks while it
// runs. It holds p's lock while it asks, since rules running at once may
// ask too (Ask).
func (p *Plugin) checkSpecs(ctx context.Context, reads []OwnRead, atRun bool) {
	p.specsMu.Lock()
	defer p.specsMu.Unlock()
	if p.specs == nil {
		p.specs = map[specKey]specVerdict{}
	}
	var keys []specKey
	req := wire.SpecRequest{Protocol: p.desc.Protocol, Op: wire.OpSpec}
	for _, r := range reads {
		k := specKey{r.Reader, string(r.Object)}
		if _, ok := p.specs[k]; ok || slices.Contains(keys, k) {
			continue
		}
		keys = append(keys, k)
		req.Entries = append(req.Entries, wire.SpecEntry{Reader: r.Reader, Object: r.Object})
	}
	if len(keys) == 0 {
		return
	}
	verdicts, err := p.askSpecs(ctx, req)
	for i, k := range keys {
		if err != nil {
			p.specs[k] = specVerdict{failed: err, atRun: atRun}
			continue
		}
		verdicts[i].atRun = atRun
		p.specs[k] = verdicts[i]
	}
}

// askSpecs sends req and reads its reply, one verdict for each entry in
// order.
func (p *Plugin) askSpecs(ctx context.Context, req wire.SpecRequest) ([]specVerdict, error) {
	out, stderr, err := p.exe.run(ctx, req, limits{timeout: buildTimeout, stdout: buildStdout})
	if err != nil {
		return nil, err
	}
	verdicts, err := p.readSpecs(out, req.Entries)
	if err != nil {
		return nil, p.refuse(wire.OpSpec, err, stderr)
	}
	return verdicts, nil
}

// readSpecs reads a spec reply for entries: one result for each, in
// order, each the plugin's refusal or the paths its read reads as root,
// every one of them a path or a command errata could record
// (CheckRootRead).
func (p *Plugin) readSpecs(out []byte, entries []wire.SpecEntry) ([]specVerdict, error) {
	var reply wire.SpecReply
	if err := wire.Decode(out, &reply); err != nil {
		return nil, err
	}
	if len(reply.Specs) != len(entries) {
		return nil, fmt.Errorf("it holds %d results for %d entries", len(reply.Specs), len(entries))
	}
	verdicts := make([]specVerdict, len(entries))
	for i, r := range reply.Specs {
		if r.Error != nil {
			verdicts[i] = specVerdict{refused: fmt.Errorf("plugin %s refuses the object %s under read: %s: %s", p.exe.label, entries[i].Object, entries[i].Reader, strconv.Quote(*r.Error))}
			continue
		}
		for _, root := range r.Root {
			if err := CheckRootRead(root); err != nil {
				return nil, fmt.Errorf("result %d: root: %w", i, err)
			}
		}
		verdicts[i] = specVerdict{root: slices.Clone(r.Root)}
	}
	return verdicts, nil
}

// Checked is what the plugin's spec reply said of object under the reader
// reader (CheckSpecs): refused, its refusal, and failed, why errata could
// not ask. Both are nil for an object the plugin takes, and for a plugin
// errata cannot run, whose read says why when the entry runs. A plugin
// that provides read in protocol 2 or 3 refuses every object
// (oldProtocol). An entry of a plugin of protocol 4 that no spec request
// carried failed, so a read that was never checked does not run.
func (v *Provider) Checked(object json.RawMessage, reader string) (refused, failed error) {
	if err := v.p.oldProtocol(); err != nil {
		return err, nil
	}
	if !v.p.checks() {
		return nil, nil
	}
	v.p.specsMu.Lock()
	verdict, ok := v.p.specs[specKey{reader, string(object)}]
	v.p.specsMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("plugin %s was not asked at load whether it reads the object %s under read: %s", v.p.exe.label, object, reader)
	}
	return verdict.refused, verdict.failed
}

// Ask asks the plugin, while a rule runs, whether it reads each of
// objects under reader (provider.SpecAsker): one spec request carries
// those no request asked about before, and each result is kept, so a read
// of an object it took runs as one the load took (rootRecorded). A plugin
// that provides read in protocol 2 or 3 refuses every object, as Checked
// says; one errata cannot run refuses none, and its read says why.
func (v *Provider) Ask(ctx context.Context, objects []json.RawMessage, reader string) (refused []error, failed error) {
	refused = make([]error, len(objects))
	if err := v.p.oldProtocol(); err != nil {
		for i := range refused {
			refused[i] = err
		}
		return refused, nil
	}
	if !v.p.checks() {
		return refused, nil
	}
	reads := make([]OwnRead, len(objects))
	for i, o := range objects {
		reads[i] = OwnRead{Provider: v.p.pin.Name, Reader: reader, Object: o}
	}
	v.p.checkSpecs(ctx, reads, true)
	for i, o := range objects {
		r, f := v.Checked(o, reader)
		if f != nil {
			return nil, f
		}
		refused[i] = r
	}
	return refused, nil
}

// checks reports whether p gets spec requests: it runs, speaks protocol 4
// or later and provides read.
func (p *Plugin) checks() bool {
	return p.unusable == nil && p.desc.Protocol >= wire.Protocol4 && p.desc.Provides(wire.OpRead)
}

// oldProtocol refuses p as the provider of a live entry that reads its
// own object when p runs and provides read in protocol 2 or 3. The own
// object form came with protocol 4, whose spec request asks the provider
// at load whether it reads the object and which paths the read reads as
// root, and no release offered it below 4: a plugin of an older protocol
// would read unasked, and no lock could record what it reads as root.
func (p *Plugin) oldProtocol() error {
	runs := p.unusable == nil
	if !runs || !p.desc.Provides(wire.OpRead) || p.desc.Protocol >= wire.Protocol4 {
		return nil
	}
	return fmt.Errorf("plugin %s speaks protocol %d, and a live entry reads a provider's own object only through protocol 4, whose spec request asks the provider whether it reads it; install a release that speaks 4", p.exe.label, p.desc.Protocol)
}

// declared is the paths p said, in its spec replies, that a read of
// object reads as root, under every reader that reads it, each once. It
// refuses an object no spec result took: one never asked after, or one
// whose request failed or which the plugin refused, so no read p was
// not asked about at load runs.
func (p *Plugin) declared(object json.RawMessage) ([]string, error) {
	var root []string
	took := false
	p.specsMu.Lock()
	defer p.specsMu.Unlock()
	for k, v := range p.specs {
		if k.object != string(object) || v.refused != nil || v.failed != nil {
			continue
		}
		took = true
		root = append(root, v.root...)
	}
	if !took {
		return nil, fmt.Errorf("plugin %s took no spec request for the object %s at load, so errata does not read it", p.exe.label, object)
	}
	return slices.Compact(slices.Sorted(slices.Values(root))), nil
}

// askedAtRun reports whether every spec result that took object came from
// a request a rule sent while it ran (Ask), so no load asked about it and
// errata plugin sudo, which records what the load asks, never records its
// root paths.
func (p *Plugin) askedAtRun(object json.RawMessage) bool {
	p.specsMu.Lock()
	defer p.specsMu.Unlock()
	for k, v := range p.specs {
		if k.object == string(object) && v.refused == nil && v.failed == nil && !v.atRun {
			return false
		}
	}
	return true
}

// RootPaths are the paths each provider plugin said, in its spec replies
// to CheckSpecs, that its reads read as root, by the plugin's name, sorted
// and each once; a plugin that declared none has no key. A plugin with an
// entry whose spec request failed, or that errata could not run or that
// the lock does not pin, is an error that names it, so a caller that
// records the paths or checks them against the lock never reads a plugin
// that said nothing as one that reads nothing as root. So is a plugin of
// protocol 2 or 3 with such an entry, since those versions have no spec
// request (oldProtocol). A nil set is an error too: it was never asked,
// and holds no answer.
func (s *Set) RootPaths() (map[string][]string, error) {
	if s == nil {
		return nil, errors.New("no plugin set was opened, so no plugin was asked which paths its reads read as root")
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(s.cannotDeclare)) {
		errs = append(errs, fmt.Errorf("plugin errata-ext-%s cannot say which paths its reads read as root: %w", name, s.cannotDeclare[name]))
	}
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(s.plugins)) {
		p := s.plugins[name]
		root, failed := p.rootDeclared()
		if failed != nil {
			errs = append(errs, fmt.Errorf("plugin %s cannot say which paths its reads read as root: %w", p.exe.label, failed))
		}
		if len(root) > 0 {
			out[name] = root
		}
	}
	return out, errors.Join(errs...)
}

// rootDeclared is the paths p's spec replies said its reads read as root,
// sorted and each once, and the first failure among its entries, in the
// order of compareKeys.
func (p *Plugin) rootDeclared() ([]string, error) {
	p.specsMu.Lock()
	defer p.specsMu.Unlock()
	var failed error
	for _, k := range slices.SortedFunc(maps.Keys(p.specs), compareKeys) {
		if v := p.specs[k]; v.failed != nil {
			failed = v.failed
			break
		}
	}
	// A refused or failed entry holds no root (readSpecs).
	var root []string
	for _, v := range p.specs {
		root = append(root, v.root...)
	}
	return slices.Compact(slices.Sorted(slices.Values(root))), failed
}

// compareKeys orders spec keys by reader, then object.
func compareKeys(a, b specKey) int {
	if c := strings.Compare(a.reader, b.reader); c != 0 {
		return c
	}
	return strings.Compare(a.object, b.object)
}
