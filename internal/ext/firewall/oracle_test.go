package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleResult is one line of a results file run.py writes.
type oracleResult struct {
	Case    int     `json:"case"`
	Loaded  bool    `json:"loaded"`
	Listing *string `json:"listing"`
	Error   string  `json:"error"`
	Tested  *bool   `json:"tested"` // a restore case: whether iptables-restore --test passed it
}

// oracle reads a cases file and its results.
func oracle(t *testing.T, kind string) ([]string, []oracleResult) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "oracle", kind+"-cases.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cases := splitCases(string(data))
	raw, err := os.ReadFile(filepath.Join("testdata", "oracle", kind+"-results.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var results []oracleResult
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var r oracleResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		results = append(results, r)
	}
	if len(results) != len(cases) {
		t.Fatalf("%d cases, %d results: run testdata/oracle/run.py again", len(cases), len(results))
	}
	return cases, results
}

// readCase is errata's read of one case: its records or its error.
func readCase(kind, text string) ([]record, error) {
	switch kind {
	case "nft":
		return readNftables([]wire.File{{Path: "nftables.conf", Data: []byte(text)}}, "", 32<<20)
	case "tree":
		return readTreeMain(splitTree(text))
	}
	family := "ip"
	if strings.HasPrefix(text, "# ip6tables\n") {
		family = "ip6"
	}
	return readRestore(wire.File{Path: "rules", Data: []byte(text)}, family)
}

// readTreeMain is errata's read of a tree case's etc/nftables.conf, the
// file nft -f loads, as readNftables reads it: a file of the tree that no
// other includes is a main of its own to errata, which nft never loads.
func readTreeMain(files []wire.File) ([]record, error) {
	r := &nftRead{files: map[string][]byte{}, lexed: map[string][]tok{}, etc: "etc", budget: 32 << 20}
	for _, f := range files {
		if err := checkBytes(f); err != nil {
			return nil, err
		}
		r.files[f.Path] = f.Data
		r.paths = append(r.paths, f.Path)
	}
	if _, err := r.mains(); err != nil {
		return nil, err
	}
	return r.load("etc/nftables.conf")
}

// The oracle's verdict on a case, and errata's, agree in one of these
// ways, which TestTheReaderAgreesWithTheTools counts.
const (
	bothRead     = "both read it"
	bothRefuse   = "both refuse it"
	notLiteral   = "the tool refuses it, errata reads it as not literal"
	limitRefuses = "the tool loads it, a read limit of errata refuses it"
)

// readLimit reports whether err refuses a file for a limit of errata's
// read, readLimits, which a file the tool loads may pass: a lone CR in a
// restore file, which errata counts as a line end and iptables-restore
// does not.
func readLimit(err error) bool {
	var ref *keyedRefusal
	if !errors.As(err, &ref) {
		return false
	}
	_, ok := readLimits[ref.key]
	return ok
}

// TestTheReaderAgreesWithTheTools reads each oracle case and compares the
// read with what the tool made of it: a case the tool refuses errata must
// refuse, or read with every record not literal; a case the tool loads
// errata must read as the tool lists it, never refuse: what it does not
// model leaves the read not literal (settle). Where both read a case, each literal record must
// match the tool's listing, field by field and in order. A restore case's
// verdict must also be iptables-restore --test's, and its listing is read
// by saveRules, not errata's reader. A tree case is /etc/nftables.conf
// and the files it includes, loaded by nft over a bind mount of /etc.
// Planted break: prefixOf leaving a prefix's host bits set, which nft
// masks.
func TestTheReaderAgreesWithTheTools(t *testing.T) {
	for _, kind := range []string{"nft", "restore", "tree"} {
		cases, results := oracle(t, kind)
		counts := map[string]int{}
		compared := 0
		for i, text := range cases {
			got, err := readCase(kind, text)
			how, n := agreement(t, kind, i, text, got, err, results[i])
			counts[how]++
			compared += n
		}
		t.Logf("%s, %d cases: %v; %d records compared field by field", kind, len(cases), counts, compared)
		if counts[bothRead] == 0 || compared == 0 {
			t.Errorf("%s: no case both read; the comparison compared nothing", kind)
		}
	}
}

// agreement is how errata's read of case i and the tool's result agree,
// failing the test where they do not, and how many records it compared.
func agreement(t *testing.T, kind string, i int, text string, got []record, err error, res oracleResult) (string, int) {
	t.Helper()
	if res.Tested != nil && !*res.Tested && res.Loaded {
		t.Errorf("%s case %d: iptables-restore --test refuses it and the load passes: run.py again\n%s", kind, i, text)
	}
	switch {
	case err != nil && !res.Loaded:
		return bothRefuse, 0
	case err != nil && readLimit(err):
		return limitRefuses, 0
	case err != nil:
		t.Errorf("%s case %d: the tool loads it, errata refuses it: %v\n%s", kind, i, err, text)
		return "", 0
	case !res.Loaded:
		if slices.ContainsFunc(got, func(r record) bool { return !r.notLiteral }) {
			t.Errorf("%s case %d: the tool refuses it (%s), errata reads literal records\n%s", kind, i, res.Error, text)
		}
		return notLiteral, 0
	}
	want, werr := listed(kind, text, *res.Listing)
	if werr != nil {
		t.Fatalf("%s case %d: reading the tool's listing: %v", kind, i, werr)
	}
	return bothRead, compareRecords(t, fmt.Sprintf("%s case %d", kind, i), text, got, want)
}

// compareRecords compares errata's rule records with the tool's, chain by
// chain and in order, skipping a record errata marks not literal, and
// returns how many it compared.
func compareRecords(t *testing.T, name, text string, got []record, want map[string][]string) int {
	t.Helper()
	have := map[string][]string{}
	skip := map[string][]bool{}
	for _, r := range got {
		if key, text, ok := recordText(r); ok {
			have[key] = append(have[key], text)
			skip[key] = append(skip[key], r.notLiteral)
		}
	}
	n := 0
	for _, key := range sortedKeys(have, want) {
		h, w := have[key], want[key]
		if len(h) == 0 && strings.HasSuffix(key, " (chain)") {
			continue // a builtin chain the file never names, which errata leaves out
		}
		if len(h) != len(w) && !slices.Contains(skip[key], false) && len(h) > 0 {
			continue // every record not literal: the host decides them, a table flags owner for one
		}
		if len(h) != len(w) {
			t.Errorf("%s: %s has %d rules in errata's read and %d in the tool's\nerrata: %q\ntool:   %q\n%s", name, key, len(h), len(w), h, w, text)
			continue
		}
		for j := range h {
			if skip[key][j] {
				continue
			}
			n++
			if h[j] != w[j] && merged(h[j]) != merged(w[j]) {
				t.Errorf("%s: %s rule %d\nerrata: %s\ntool:   %s\n%s", name, key, j, h[j], w[j], text)
			}
		}
	}
	return n
}

// merged is a rule text with each list of addresses and of ports written
// as the spans it matches, those that overlap or touch joined: nft merges
// a set's elements so when it loads it, and lists { 10.0.0.0/8, 10.3.0.1 }
// as { 10.0.0.0/8 } and { 22, 23 } as { 22-23 }, which errata keeps as
// the file gives them. Both match the same packets.
func merged(text string) string {
	fields := strings.Fields(text)
	for i, f := range fields {
		name, list, _ := strings.Cut(f, "=")
		if list == "" || !slices.Contains([]string{"saddr", "daddr", "sport", "dport"}, name) {
			continue
		}
		var pos, neg []string
		for _, v := range strings.Split(list, ",") {
			if n, ok := strings.CutPrefix(v, "!"); ok {
				neg = append(neg, n)
			} else {
				pos = append(pos, v)
			}
		}
		fields[i] = name + "=" + mergeSpans(pos) + "!" + mergeSpans(neg)
	}
	return strings.Join(fields, " ")
}

// mergeSpans writes values, addresses, prefixes, ports or ranges of them,
// as the spans they cover, sorted and joined where they overlap or touch;
// a value it cannot read stays as written.
func mergeSpans(values []string) string {
	type span struct{ lo, hi *big.Int }
	var spans []span
	var other []string
	for _, v := range values {
		lo, hi, ok := spanBounds(v)
		if !ok {
			other = append(other, v)
			continue
		}
		spans = append(spans, span{lo, hi})
	}
	slices.SortFunc(spans, func(a, b span) int { return a.lo.Cmp(b.lo) })
	var out []string
	for i := 0; i < len(spans); {
		lo, hi := spans[i].lo, spans[i].hi
		j := i + 1
		for ; j < len(spans) && spans[j].lo.Cmp(new(big.Int).Add(hi, big.NewInt(1))) <= 0; j++ {
			if spans[j].hi.Cmp(hi) > 0 {
				hi = spans[j].hi
			}
		}
		out = append(out, lo.String()+"-"+hi.String())
		i = j
	}
	slices.Sort(other)
	return strings.Join(append(out, other...), ",")
}

// spanBounds are the lowest and highest value v matches, as numbers.
func spanBounds(v string) (*big.Int, *big.Int, bool) {
	num := func(s string) (*big.Int, int, bool) {
		if a, err := netip.ParseAddr(s); err == nil {
			return new(big.Int).SetBytes(a.AsSlice()), a.BitLen(), true
		}
		n, err := strconv.ParseUint(s, 10, 16)
		return new(big.Int).SetUint64(n), 0, err == nil
	}
	if p, err := netip.ParsePrefix(v); err == nil {
		lo, bits, _ := num(p.Masked().Addr().String())
		size := new(big.Int).Lsh(big.NewInt(1), uint(bits-p.Bits()))
		return lo, new(big.Int).Sub(new(big.Int).Add(lo, size), big.NewInt(1)), true
	}
	a, b, isRange := strings.Cut(v, "-")
	lo, _, ok := num(a)
	hi, okh := lo, ok
	if isRange {
		hi, _, okh = num(b)
	}
	return lo, hi, ok && okh
}

// sortedKeys are the keys of a and b, sorted.
func sortedKeys(a, b map[string][]string) []string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// complement writes ports excluding one range that reaches 0 or 65535 as
// the range left, as iptables-nft lists ! --dport :1024 as 1025:65535.
func complement(v []string) []string {
	if len(v) != 1 || !strings.HasPrefix(v[0], "!") {
		return v
	}
	lo, hi, ok := strings.Cut(v[0][1:], "-")
	l, _ := strconv.ParseUint(lo, 10, 64)
	h, _ := strconv.ParseUint(hi, 10, 64)
	switch {
	case !ok:
	case l == 0 && h < 65535:
		return []string{portRange(h+1, 65535)}
	case h == 65535 && l > 0:
		return []string{portRange(0, l-1)}
	}
	return v
}

// ruleText is the fields of a rule record that both sides read, each list
// sorted, a port excluded as complement writes it.
func ruleText(r record) string {
	f := func(name string, v []string) string {
		v = slices.Clone(v)
		slices.Sort(v)
		return name + "=" + strings.Join(v, ",")
	}
	return strings.Join([]string{f("proto", r.protocol), f("saddr", r.saddr), f("daddr", r.daddr), f("sport", complement(r.sport)), f("dport", complement(r.dport)), f("iif", r.iif), f("oif", r.oif), "verdict=" + r.verdict}, " ")
}

// listed is the tool's listing as rule texts by chain: iptables-save's
// output read by saveRules, a reader of its canonical form that shares
// nothing with errata's restore reader, and nft's JSON read by nftJSON.
func listed(kind, text, listing string) (map[string][]string, error) {
	out := map[string][]string{}
	if kind != "restore" {
		return out, nftJSON(listing, out)
	}
	family := map[bool]string{true: "ip6", false: "ip"}[strings.HasPrefix(text, "# ip6tables\n")]
	saveRules(family, listing, out)
	return out, nil
}

// saveRules reads iptables-save's output into rule texts by chain. The
// tool writes each rule in one form: -s, -d, -i, -o and -p first, each
// led by ! when inverted, an address with its mask in bits, then each
// match after its -m, then -j or -g. A port is n or lo:hi, and an
// address of every host's mask is written without it, as errata writes
// it.
func saveRules(family, listing string, out map[string][]string) {
	table := ""
	chains := map[string]bool{}
	var rules [][]string
	for _, line := range strings.Split(listing, "\n") {
		switch {
		case strings.HasPrefix(line, "*"):
			table = line[1:]
		case strings.HasPrefix(line, ":"):
			f := strings.Fields(line[1:])
			chains[table+" "+f[0]] = true
			key := family + " " + table + " " + f[0] + " (chain)"
			hook, policy := "", ""
			if f[1] != "-" {
				hook, policy = strings.ToLower(f[0]), strings.ToLower(f[1])
			}
			out[key] = append(out[key], "hook="+hook+" policy="+policy)
		case strings.HasPrefix(line, "-A "):
			rules = append(rules, append([]string{table}, saveWords(line)...))
		}
	}
	for _, words := range rules {
		key, text := saveRule(family, words, chains)
		out[key] = append(out[key], text)
	}
}

// saveWords splits a line of iptables-save's at blanks, a word in double
// quotes kept whole.
func saveWords(line string) []string {
	var out []string
	var b strings.Builder
	quoted, had := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && quoted && i+1 < len(line):
			i++
			b.WriteByte(line[i])
		case c == '"':
			quoted, had = !quoted, true
		case c == ' ' && !quoted:
			if b.Len() > 0 || had {
				out = append(out, b.String())
			}
			b.Reset()
			had = false
		default:
			b.WriteByte(c)
		}
	}
	if b.Len() > 0 || had {
		out = append(out, b.String())
	}
	return out
}

// saveRule reads one rule's words, its table first: the key of its chain
// and its text.
func saveRule(family string, words []string, chains map[string]bool) (string, string) {
	table, chain := words[0], words[2]
	r := record{verdict: "continue"}
	var ranges [][2]string
	match, invert := "", false
	not := func() string {
		if invert {
			return "!"
		}
		return ""
	}
	host := func(v string) string {
		return not() + strings.TrimSuffix(v, map[string]string{"ip": "/32", "ip6": "/128"}[family])
	}
	port := func(v string) []string {
		var out []string
		for _, p := range strings.Split(v, ",") {
			out = append(out, not()+strings.ReplaceAll(p, ":", "-"))
		}
		return out
	}
	for i := 3; i < len(words); i++ {
		w := words[i]
		next := func() string {
			i++
			return words[i]
		}
		switch {
		case w == "!":
			invert = true
			continue
		case w == "-s":
			r.saddr = []string{host(next())}
		case w == "-d":
			r.daddr = []string{host(next())}
		case w == "-i":
			r.iif = []string{not() + next()}
		case w == "-o":
			r.oif = []string{not() + next()}
		case w == "-p":
			r.protocol = []string{not() + next()}
		case w == "-m":
			match = next()
		case w == "-j" || w == "-g":
			target := next()
			switch {
			case w == "-g":
				r.verdict = "goto " + target
			case chains[table+" "+target]:
				r.verdict = "jump " + target
			default:
				r.verdict = strings.ToLower(target)
			}
			match = "target"
		case (w == "--sport" || w == "--sports") && match != "target":
			r.sport = port(next())
		case (w == "--dport" || w == "--dports") && match != "target":
			r.dport = port(next())
		case match == "iprange" && (w == "--src-range" || w == "--dst-range"):
			ranges = append(ranges, [2]string{w, not() + next()})
		}
		invert = false
	}
	for _, rg := range ranges {
		field := map[string]*[]string{"--src-range": &r.saddr, "--dst-range": &r.daddr}[rg[0]]
		if len(*field) == 0 {
			*field = []string{rg[1]}
		}
	}
	return family + " " + table + " " + chain, ruleText(r)
}

// recordText is the key and text a rule or chain record is compared
// under: a chain's hook and policy under its key and " (chain)".
func recordText(r record) (string, string, bool) {
	switch r.kind {
	case kindRule:
		return r.key(), ruleText(r), true
	case kindChain:
		return r.key() + " (chain)", "hook=" + r.hook + " policy=" + r.policy, true
	}
	return "", "", false
}

// nftJSON reads nft -j list ruleset into rule texts by chain.
func nftJSON(listing string, out map[string][]string) error {
	var doc struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	if err := json.Unmarshal([]byte(listing), &doc); err != nil {
		return err
	}
	sets := map[string][]json.RawMessage{}
	for _, o := range doc.Nftables {
		var set struct {
			Family, Table, Name string
			Elem                []json.RawMessage
		}
		for _, kind := range []string{"set", "map"} {
			if raw, ok := o[kind]; ok && json.Unmarshal(raw, &set) == nil {
				sets[set.Family+" "+set.Table+" @"+set.Name] = set.Elem
			}
		}
	}
	for _, o := range doc.Nftables {
		var ch struct {
			Family, Table, Name, Hook, Policy string
		}
		if raw, ok := o["chain"]; ok && json.Unmarshal(raw, &ch) == nil {
			key := ch.Family + " " + ch.Table + " " + ch.Name + " (chain)"
			out[key] = append(out[key], "hook="+ch.Hook+" policy="+ch.Policy)
		}
		raw, ok := o["rule"]
		if !ok {
			continue
		}
		var rule struct {
			Family, Table, Chain string
			Expr                 []map[string]json.RawMessage
		}
		if err := json.Unmarshal(raw, &rule); err != nil {
			return err
		}
		texts, err := jsonRule(rule.Expr, func(name string) []json.RawMessage { return sets[rule.Family+" "+rule.Table+" "+name] })
		if err != nil {
			return err
		}
		key := rule.Family + " " + rule.Table + " " + rule.Chain
		out[key] = append(out[key], texts...)
	}
	return nil
}

// jsonRule is one rule of nft's JSON as rule texts: one, or one for each
// element of its vmap.
func jsonRule(exprs []map[string]json.RawMessage, set func(string) []json.RawMessage) ([]string, error) {
	var r record
	r.verdict = "continue"
	var protos [][]string
	var notProtos []string
	var vmapField string
	var vmap [][2]string
	for _, e := range exprs {
		for k, v := range e {
			switch k {
			case "match":
				var m struct {
					Op          string
					Left, Right json.RawMessage
				}
				if err := json.Unmarshal(v, &m); err != nil {
					return nil, err
				}
				if rawPorts(m.Left, m.Right, m.Op, &r) {
					continue
				}
				field, proto := jsonField(m.Left)
				if proto != "" {
					protos = append(protos, []string{proto})
				}
				if field == "" {
					continue
				}
				vals := jsonValues(m.Right, field, m.Op, set)
				if field == "protocol" {
					pos := slices.DeleteFunc(slices.Clone(vals), func(s string) bool { return strings.HasPrefix(s, "!") })
					for _, s := range vals {
						if n, ok := strings.CutPrefix(s, "!"); ok {
							notProtos = append(notProtos, n)
						}
					}
					if len(pos) > 0 {
						protos = append(protos, pos)
					}
					continue
				}
				if fk := fieldKey(field); (fk == "saddr" || fk == "daddr") && slices.ContainsFunc(vals, everyAddress) {
					vals = nil // a prefix of length 0 reads as no address, as -s 0/0 does
				}
				r.setField(field, append(r.getField(fieldKey(field)), vals...))
			case "vmap":
				var vm struct {
					Key  json.RawMessage
					Data json.RawMessage
				}
				if err := json.Unmarshal(v, &vm); err != nil {
					return nil, err
				}
				field, proto := jsonField(vm.Key)
				if proto != "" {
					protos = append(protos, []string{proto})
				}
				vmapField = field
				elems, err := vmapElements(vm.Data, set)
				if err != nil {
					return nil, err
				}
				for _, el := range elems {
					vals := jsonValues(el[0], field, "==", set)
					var verdict map[string]json.RawMessage
					if err := json.Unmarshal(el[1], &verdict); err != nil {
						return nil, err
					}
					vmap = append(vmap, [2]string{vals[0], jsonVerdict(verdict)})
				}
			case "accept", "drop", "return", "continue", "jump", "goto", "reject", "queue", "masquerade", "snat", "dnat", "redirect":
				r.verdict = jsonVerdict(e)
			}
		}
	}
	r.protocol = jsonProtocol(protos, notProtos)
	if vmap == nil || vmapField == "" {
		// A vmap on a field errata keeps in other, such as ct state, is
		// one rule to errata, which reads it as not literal.
		return []string{ruleText(r)}, nil
	}
	var out []string
	for _, el := range vmap {
		rec := r
		if vmapField == "protocol" && len(protos) > 0 && !slices.Contains(r.protocol, el[0]) {
			continue
		}
		rec.verdict = el[1]
		rec.setField(vmapField, []string{el[0]})
		if everyAddress(el[0]) {
			rec.setField(vmapField, []string{})
		}
		out = append(out, ruleText(rec))
	}
	return out, nil
}

// vmapElements are the key and verdict of each element of a vmap's data:
// an anonymous map, {"set": [[key, verdict], ...]}, or a named one's name,
// whose elements the listing gives as [key, verdict] too.
func vmapElements(data json.RawMessage, set func(string) []json.RawMessage) ([][2]json.RawMessage, error) {
	var anon struct{ Set [][2]json.RawMessage }
	var name string
	if json.Unmarshal(data, &name) != nil {
		err := json.Unmarshal(data, &anon)
		return anon.Set, err
	}
	var out [][2]json.RawMessage
	for _, e := range set(name) {
		var pair [2]json.RawMessage
		if err := json.Unmarshal(e, &pair); err != nil {
			return nil, err
		}
		out = append(out, pair)
	}
	return out, nil
}

// rawPorts reads a match nft made of two adjacent th port matches, or
// wrote as a raw payload: th at offset 0 or 16, 16 or 32 bits long.
func rawPorts(left, right json.RawMessage, op string, r *record) bool {
	var l struct {
		Payload *struct {
			Base        string
			Offset, Len int
		}
	}
	var v uint64
	if json.Unmarshal(left, &l) != nil || l.Payload == nil || l.Payload.Base != "th" || json.Unmarshal(right, &v) != nil || op != "==" {
		return false
	}
	switch {
	case l.Payload.Offset == 0 && l.Payload.Len == 32:
		r.sport, r.dport = []string{portRange(v>>16, v>>16)}, []string{portRange(v&0xffff, v&0xffff)}
	case l.Payload.Offset == 0 && l.Payload.Len == 16:
		r.sport = []string{portRange(v, v)}
	case l.Payload.Offset == 16 && l.Payload.Len == 16:
		r.dport = []string{portRange(v, v)}
	default:
		return false
	}
	return true
}

// jsonProtocol is the protocols every positive set allows, less the
// excluded ones; or the excluded ones led by ! when no set names any.
func jsonProtocol(sets [][]string, not []string) []string {
	if len(sets) == 0 {
		var out []string
		for _, n := range not {
			if !slices.Contains(out, "!"+n) {
				out = append(out, "!"+n)
			}
		}
		return out
	}
	out := slices.Clone(sets[0])
	for _, s := range sets[1:] {
		out = slices.DeleteFunc(out, func(p string) bool { return !slices.Contains(s, p) })
	}
	return slices.DeleteFunc(slices.Compact(out), func(p string) bool { return slices.Contains(not, p) })
}

// jsonField is the record field a match's left side reads, "" for none,
// and the protocol its header names.
func jsonField(left json.RawMessage) (string, string) {
	var l struct {
		Payload *struct{ Protocol, Field string }
		Meta    *struct{ Key string }
	}
	if json.Unmarshal(left, &l) != nil {
		return "", ""
	}
	switch {
	case l.Payload != nil && (l.Payload.Protocol == "ip" || l.Payload.Protocol == "ip6") && (l.Payload.Field == "saddr" || l.Payload.Field == "daddr"):
		return l.Payload.Protocol + " " + l.Payload.Field, ""
	case l.Payload != nil && (l.Payload.Field == "protocol" || l.Payload.Field == "nexthdr"):
		return "protocol", ""
	case l.Payload != nil && (l.Payload.Field == "sport" || l.Payload.Field == "dport"):
		return l.Payload.Field, impliedHeaders[l.Payload.Protocol]
	case l.Payload != nil:
		return "", impliedHeaders[l.Payload.Protocol]
	case l.Meta != nil && l.Meta.Key == "l4proto":
		return "protocol", ""
	case l.Meta != nil && strings.HasPrefix(l.Meta.Key, "iif"):
		return "iif", ""
	case l.Meta != nil && strings.HasPrefix(l.Meta.Key, "oif"):
		return "oif", ""
	}
	return "", ""
}

// jsonValues writes a match's right side as errata writes field's values,
// a named set's elements standing for its name.
func jsonValues(right json.RawMessage, field, op string, named func(string) []json.RawMessage) []string {
	var set struct{ Set []json.RawMessage }
	var name string
	var elems []json.RawMessage
	switch {
	case json.Unmarshal(right, &set) == nil && set.Set != nil:
		elems = set.Set
	case json.Unmarshal(right, &name) == nil && strings.HasPrefix(name, "@"):
		elems = named(name)
	default:
		elems = []json.RawMessage{right}
	}
	var out []string
	for _, e := range elems {
		out = append(out, jsonValue(e, field, op))
	}
	return negate(out, op == "!=")
}

// jsonValue writes one element: an address, prefix or range, a port, a
// range or a comparison's range, a protocol, an interface or a set name.
// A protocol nft lists by the name /etc/protocols gives it.
func jsonValue(e json.RawMessage, field, op string) string {
	var v struct {
		Prefix *struct {
			Addr string
			Len  int
		}
		Range []json.RawMessage
		Elem  *struct{ Val json.RawMessage } // an element with options, such as a comment
	}
	var s string
	var n uint64
	switch {
	case json.Unmarshal(e, &s) == nil:
		if p, ok := protocolName(s, printedProtocols); ok && field == "protocol" {
			return p
		}
		return s
	case json.Unmarshal(e, &n) == nil:
		if field == "protocol" {
			p, _ := protocolName(strconv.FormatUint(n, 10), nil)
			return p
		}
		return jsonCompare(n, op)
	case json.Unmarshal(e, &v) == nil && v.Elem != nil:
		return jsonValue(v.Elem.Val, field, op)
	case v.Prefix != nil:
		return v.Prefix.Addr + "/" + strconv.Itoa(v.Prefix.Len)
	case v.Range != nil:
		return strings.Trim(string(v.Range[0]), `"`) + "-" + strings.Trim(string(v.Range[1]), `"`)
	}
	return string(e)
}

// jsonCompare writes a port compared with op as the range it matches.
func jsonCompare(n uint64, op string) string {
	switch op {
	case "<":
		return portRange(0, n-1)
	case "<=":
		return portRange(0, n)
	case ">":
		return portRange(n+1, 65535)
	case ">=":
		return portRange(n, 65535)
	}
	return portRange(n, n)
}

// jsonVerdict writes a verdict statement as errata writes a verdict.
func jsonVerdict(e map[string]json.RawMessage) string {
	for k, v := range e {
		if k == "jump" || k == "goto" {
			var j struct{ Target string }
			_ = json.Unmarshal(v, &j)
			return k + " " + j.Target
		}
		return k
	}
	return ""
}

// printedProtocols are the names nft lists protocols by, from the host's
// /etc/protocols, as errata prints them.
var printedProtocols = func() map[string]string {
	out := map[string]string{}
	for _, name := range protocolNames {
		out[name] = name
	}
	return out
}()
