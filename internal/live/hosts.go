package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/provider"
)

// Hosts is the hosts an entry of a provider other than kubernetes reads
// its object on, once each: List, written in the entry, or From, the name
// of another extractor of the rule whose values are the hosts. errata
// writes each host as the object's host key, so the object writes none.
type Hosts struct {
	List []string `json:"-"`
	From string   `json:"from,omitempty"`
}

// MaxHosts is the most hosts one entry reads on.
const MaxHosts = 64

// parallelReads is how many hosts an entry reads on at once, each read a
// request of its own under the provider's timeout.
const parallelReads = 8

// hostKey is the key of the object errata writes each host under.
const hostKey = "host"

// UnmarshalJSON reads hosts as the config writes it: a list of strings, or
// a mapping whose one key, from, names an extractor.
func (h *Hosts) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		list, err := hostList(data)
		*h = Hosts{List: list}
		return err
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil || m == nil {
		return errors.New("hosts is a list of hosts, such as [nas1, nas2], or {from: <extractor>}, an extractor of the rule whose values are the hosts")
	}
	for k := range m {
		if k != "from" {
			return fmt.Errorf("hosts.%s: hosts takes from alone, the extractor whose values are the hosts", k)
		}
	}
	var from string
	if json.Unmarshal(m["from"], &from) != nil || from == "" {
		return errors.New("hosts.from names no extractor; write the name of an extractor of the rule whose values are the hosts")
	}
	*h = Hosts{From: from}
	return nil
}

// hostList reads data, a JSON array, as a list of hosts, each a string.
func hostList(data []byte) ([]string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	list := make([]string, len(items))
	for i, item := range items {
		if json.Unmarshal(item, &list[i]) != nil {
			return nil, fmt.Errorf("hosts[%d] is %s, not a string; write it quoted", i, item)
		}
	}
	return list, nil
}

// MarshalJSON writes h as the config wrote it.
func (h Hosts) MarshalJSON() ([]byte, error) {
	if h.From != "" {
		return json.Marshal(map[string]string{"from": h.From})
	}
	return json.Marshal(h.List)
}

// checkHosts refuses s's hosts where the config alone shows them wrong:
// on kubernetes, a list of none, of more than MaxHosts or with a host
// twice, and an object that writes its own host.
func checkHosts(s Spec) error {
	h := s.Hosts
	switch {
	case h == nil:
		return nil
	case s.Provider == Kubernetes:
		return fmt.Errorf("%s: hosts reads a provider's own object on each host of a list; kubernetes reads one cluster, so leave out hosts", Key)
	case h.From == "" && len(h.List) == 0:
		return fmt.Errorf("%s: hosts lists no host, so the entry would read nothing and its rule hold on no host; list the hosts, or leave out hosts and write object's host", Key)
	case len(h.List) > MaxHosts:
		return fmt.Errorf("%s: hosts lists %d hosts, and an entry reads on at most %d", Key, len(h.List), MaxHosts)
	}
	for i, host := range h.List {
		if slices.Contains(h.List[:i], host) {
			return fmt.Errorf("%s: hosts lists %q twice", Key, host)
		}
	}
	if writesHost(s.Object) {
		return fmt.Errorf("%s: object writes host, and hosts names the hosts the entry reads on; errata writes each of them as object's host, so leave host out of object", Key)
	}
	return nil
}

// writesHost reports whether object, a provider's own mapping, writes the
// key errata writes each host under.
func writesHost(object json.RawMessage) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(object, &m) != nil {
		return false
	}
	_, ok := m[hostKey]
	return ok
}

// objectOn is object, a provider's own mapping with at least one key and
// no host, with host written as its first key.
func objectOn(object json.RawMessage, host string) json.RawMessage {
	rest := bytes.TrimSpace(object)[1:]
	q, _ := json.Marshal(host)
	out := make([]byte, 0, len(hostKey)+len(q)+len(rest)+5)
	out = append(out, `{"`+hostKey+`":`...)
	out = append(out, q...)
	out = append(out, ',')
	return append(out, rest...)
}

// OwnObjects are the objects the load asks s's provider about, for an
// entry OwnReader takes: its object, or with hosts listed, the object on
// each host. An entry whose hosts another extractor gives has none, since
// its hosts are known only when the rule runs, which asks then.
func OwnObjects(s Spec) []json.RawMessage {
	if _, ok := OwnReader(s); !ok {
		return nil
	}
	switch {
	case s.Hosts == nil:
		return []json.RawMessage{s.Object}
	case checkHosts(s) != nil || s.Hosts.From != "":
		return nil
	}
	out := make([]json.RawMessage, len(s.Hosts.List))
	for i, h := range s.Hosts.List {
		out[i] = objectOn(s.Object, h)
	}
	return out
}

// hostsOf is the hosts x reads on: its list, or the values of the
// extractor its hosts come from, each once, in the order found. An
// extractor that found none, or more than MaxHosts, or a value handed
// over whole, is refused: the rule would hold on no host, or on hosts
// errata did not read.
func (x *ownExtractor) hostsOf(values map[string][]check.Value) ([]string, error) {
	h := x.s.Hosts
	if h.From == "" {
		return h.List, nil
	}
	var out []string
	for _, v := range values[h.From] {
		if v.Data != nil {
			return nil, fmt.Errorf("%s: hosts: extractor %q hands its values over whole, and each host is a string; read the hosts as flat values", Key, h.From)
		}
		if !slices.Contains(out, v.Text) {
			out = append(out, v.Text)
		}
	}
	switch {
	case len(out) == 0:
		return nil, fmt.Errorf("%s: hosts: extractor %q found no host, so the entry read on none and its rule was not tested on any", Key, h.From)
	case len(out) > MaxHosts:
		return nil, fmt.Errorf("%s: hosts: extractor %q found %d hosts, and an entry reads on at most %d", Key, h.From, len(out), MaxHosts)
	}
	return out, nil
}

// asked refuses hosts, whose objects no load asked the provider about, by
// asking it now, before any read starts: a host the provider refuses
// makes the entry fail, naming each such host, and so does a request
// errata could not make. A provider that cannot be asked while a rule
// runs reads only objects the load asked about, and refuses the rest when
// it reads them.
func (x *ownExtractor) asked(ctx context.Context, hosts []string) error {
	a, ok := x.provider.(provider.SpecAsker)
	if !ok {
		return nil
	}
	objects := make([]json.RawMessage, len(hosts))
	for i, h := range hosts {
		objects[i] = objectOn(x.s.Object, h)
	}
	refused, failed := a.Ask(ctx, objects, x.reader.kind)
	if failed != nil {
		return fmt.Errorf("%s: %w", Key, failed)
	}
	var lines []string
	for i, err := range refused {
		if err != nil {
			lines = append(lines, fmt.Sprintf("host %q: %v", hosts[i], err))
		}
	}
	if len(lines) > 0 {
		return fmt.Errorf("%s: hosts from extractor %q: the provider refuses %s, so no host was read: %s", Key, x.s.Hosts.From, hostCount(len(lines)), strings.Join(lines, "; "))
	}
	return nil
}

// hostCount is n and "host", with an s for any n but one.
func hostCount(n int) string {
	if n == 1 {
		return "1 host"
	}
	return fmt.Sprintf("%d hosts", n)
}

// onHost is what the read on one host gave: its values, each with the
// host, or the gap or the error that stopped it.
type onHost struct {
	values []check.Value
	gap    string
	err    error
}

// readHosts reads x's object on each of hosts through r, parallelReads at
// a time, and returns the values of every host, in the order of hosts, or
// why it read none or not all. A host the load could not ask about, or
// whose read failed, gapped or replied nothing a reader other than exists
// can read, is never left out in silence: when every host gapped the
// entry is check.Unreached, which skips the rule as one host's gap does;
// otherwise a host missing makes it check.Incomplete, which shows the
// hosts read and makes the rule unknown, naming each host missing. So
// does a host whose reply the reader found no value in, unless
// allow_empty lists the entry, as it decides for an entry on one host. The
// values of all hosts are held to max_bytes together, as the rule holds
// any extractor's: once they pass it the reads still running stop, and
// the entry fails, so no more than parallelReads replies past it are held.
func (x *ownExtractor) readHosts(ctx context.Context, r provider.FilesReader, hosts []string) ([]check.Value, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	got := make([]onHost, len(hosts))
	sem := make(chan struct{}, parallelReads)
	var (
		wg    sync.WaitGroup
		spent atomic.Int64
	)
	limit := core.MaxBytes(x.s.MaxBytes)
	for i, h := range hosts {
		if err := x.failedOn[h]; err != nil {
			got[i] = onHost{err: err}
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			vs, gap, err := x.readOn(withHost(ctx, h), r, objectOn(x.s.Object, h))
			for j := range vs {
				vs[j].Host = h
				if _, b := vs[j].Size(); spent.Add(b) > limit {
					stop()
				}
			}
			got[i] = onHost{values: vs, gap: gap, err: err}
		})
	}
	wg.Wait()
	if spent.Load() > limit {
		return nil, fmt.Errorf("%s: the values read on the hosts hold more than max_bytes, %d, in all; raise max_bytes to read them", Key, limit)
	}
	return gathered(hosts, got)
}

// gathered is the values got holds for hosts, or the error readHosts
// describes.
func gathered(hosts []string, got []onHost) ([]check.Value, error) {
	values, missing, empty, gaps := split(hosts, got)
	switch {
	case len(missing) == 0 && len(empty) == 0:
		return values, nil
	case len(missing) == 0 && len(values) == 0:
		return nil, &check.NoValue{Reason: fmt.Sprintf("on %s of the list: %s", hostCount(len(hosts)), strings.Join(empty, "; "))}
	case gaps == len(hosts):
		return nil, &check.Unreached{Gap: "no host of the list could be read: " + strings.Join(missing, "; ")}
	}
	return values, incomplete(len(hosts), values, missing, empty)
}

// split is the values got holds for hosts, with missing, each host not
// read and why, empty, each host read that gave no value, and gaps, how
// many of the missing gapped.
func split(hosts []string, got []onHost) (values []check.Value, missing, empty []string, gaps int) {
	for i, g := range got {
		switch {
		case g.gap != "":
			gaps++
			missing = append(missing, fmt.Sprintf("host %q: %s", hosts[i], g.gap))
		case g.err != nil:
			missing = append(missing, fmt.Sprintf("host %q: %v", hosts[i], strings.TrimPrefix(g.err.Error(), Key+": ")))
		case len(g.values) == 0:
			empty = append(empty, fmt.Sprintf("host %q", hosts[i]))
		default:
			values = append(values, g.values...)
		}
	}
	return values, missing, empty, gaps
}

// incomplete is the check.Incomplete of a read on n hosts that gave
// values, with missing, why each host not read was not, and empty, each
// host read that gave no value.
func incomplete(n int, values []check.Value, missing, empty []string) *check.Incomplete {
	in := &check.Incomplete{Values: values}
	if len(missing) > 0 {
		in.Why = fmt.Sprintf("%s: %d of the %s were not read, so the rule was not tested there: %s", Key, len(missing), hostCount(n), strings.Join(missing, "; "))
	}
	if len(empty) > 0 {
		in.Empty = fmt.Sprintf("%d of the %s: %s", len(empty), hostCount(n), strings.Join(empty, "; "))
	}
	return in
}
