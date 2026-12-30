package live

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// unsureJail is a fail2ban jail's document whose Journal matches the
// plugin could not split for sure, as errata-ext-baremetal writes it in
// protocol 7: the matches written whole and marked, beside counts it read.
const unsureJail = `{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"4","journal_matches":[["_SYSTEMD_UNIT=ssh.service + _COMM=sshd"]],"unknown":["journal_matches"]}}`

// jailReply is a host whose reply is unsureJail, marked at its Journal
// matches when marked is set, and with them left out, as protocol 4
// writes it, when it is not.
func jailReply(marked bool) host {
	f := provider.File{Path: "fail2ban/sshd.json", Data: []byte(unsureJail), Marks: []string{"/filter/journal_matches"}}
	if !marked {
		f = provider.File{Path: "fail2ban/sshd.json", Data: []byte(`{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"4","unknown":["journal_matches"]}}`)}
	}
	return host{files: []provider.File{f}}
}

// The objects of a jail and of a stat, as a config writes them.
const (
	jailObject = `{"host":"nas1","fail2ban":{"jail":"sshd"}}`
	statObject = `{"host":"nas1","stat":"/etc/x"}`
)

// jailRule is liveRule over the jail's object.
func jailRule(t *testing.T, h host, read, expr string, allowEmpty bool) check.Check {
	t.Helper()
	return liveRule(t, jailObject, h, read, expr, allowEmpty)
}

// liveRule is a rule whose one extractor m reads object through h with
// read and asserts expr, with allow_empty listing m when allowEmpty is
// set.
func liveRule(t *testing.T, object string, h host, read, expr string, allowEmpty bool) check.Check {
	t.Helper()
	s := Spec{Provider: "baremetal", Object: json.RawMessage(object), Read: readSpec(t, read)}
	x, err := Build(s, h)
	if err != nil {
		t.Fatal(err)
	}
	extractors := []check.NamedExtractor{{Name: "m", Extractor: x, Description: Describe(s)}}
	a, err := rule.Compile(expr, extractors)
	if err != nil {
		t.Fatal(err)
	}
	r := &check.Rule{Extractors: extractors, Assert: expr, Compiled: a}
	if allowEmpty {
		r.AllowEmpty = []string{"m"}
	}
	return check.Check{ID: "sshd-journal", Reason: "r", Scope: check.ScopeLive, Providers: []string{"baremetal"}, Kind: r}
}

// The every-term and negated forms a rule asks of a field a live reply
// marks are unknown, whether allow_empty lists the extractor or not: at
// a scalar the mark names, as stat's mode, value by value, and below the
// node it names, as each term of fail2ban's Journal matches, where every
// value of the file is not literal (reach). Left out, as a reply of protocol 4 writes it, the same field
// under allow_empty passes each form, as it did before marks (#376, verify
// pass 2 of #373). The message names the provider as the cause. Planted
// breaks: marked not called from readAll; atMarks reading a value past
// the mark as literal when the second read finds fewer values;
// NotLiteralWhy left empty.
func TestARuleOverAMarkedFieldIsUnknownInEveryForm(t *testing.T) {
	forms := map[string]string{
		"!exists": "!m.exists(x, x.contains('sshd'))",
		"all":     "m.all(x, !x.contains('sshd'))",
		"!in":     "!('sshd' in m)",
		"size":    "m.size() == 0",
	}
	for _, c := range []struct {
		object, read string
		marked, out  provider.File
	}{
		{jailObject, `{"json": {"path": "filter.journal_matches[*][*]"}}`, jailReply(true).files[0], jailReply(false).files[0]},
		{statObject, `{"json": {"path": "mode"}}`, bareStatFile(true), bareStatFile(false)},
		{statObject, `{"json": {"path": "user"}}`, bareStatFile(true), bareStatFile(false)},
	} {
		for name, expr := range forms {
			for _, allow := range []bool{true, false} {
				res := rule.Run(t.Context(), t.TempDir(), liveRule(t, c.object, host{files: []provider.File{c.marked}}, c.read, expr, allow))
				if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "baremetal could not read it for sure") {
					t.Errorf("%s over %s, allow_empty %v: %s, %s; want unknown naming the provider", name, c.read, allow, res.Verdict, res.Message)
				}
			}
			if res := rule.Run(t.Context(), t.TempDir(), liveRule(t, c.object, host{files: []provider.File{c.out}}, c.read, expr, true)); res.Verdict != check.VerdictTrue {
				t.Errorf("%s over %s left out under allow_empty: %s, %s; want true, as before marks", name, c.read, res.Verdict, res.Message)
			}
		}
	}
}

// A read that selects no value, or fewer than the plugin may hold, from a
// marked file is unknown, naming the plugin, wherever its path reaches a
// mark, goes below one, or cannot be placed: a filter over the unsure
// matches, an index past the one term, an empty marked list, and a filter
// over stat's unread mode, each under allow_empty, which passed each of
// them before (review of #376, F1); and a path below a mark that reads a
// value beside it. A field apart from every mark that is not there still
// reads empty. Planted breaks: the error for an empty read dropped; every
// empty read of a marked file made unknown; under read as over.
func TestAnEmptyReadOfAMarkedFileIsUnknown(t *testing.T) {
	emptyList := provider.File{Path: "fail2ban/sshd.json", Data: []byte(`{"filter":{"journal_matches":[]}}`), Marks: []string{"/filter/journal_matches"}}
	short := provider.File{Path: "x.json", Data: []byte(`{"x":[["a"],["b","c"]]}`), Marks: []string{"/x/0"}}
	for _, c := range []struct {
		object, read, expr string
		file               provider.File
	}{
		{jailObject, `{"json": {"path": "filter.journal_matches[*][?@ == '_COMM=sshd']"}}`, "m.size() == 0", jailReply(true).files[0]},
		{jailObject, `{"json": {"path": "filter.journal_matches[*][1]"}}`, "!m.exists(x, x == '_COMM=sshd')", jailReply(true).files[0]},
		{jailObject, `{"json": {"path": "filter.journal_matches[1][*]"}}`, "!m.exists(x, x == '_COMM=sshd')", jailReply(true).files[0]},
		{jailObject, `{"json": {"path": "filter.journal_matches[*][*]"}}`, "!m.exists(x, x.contains('sshd'))", emptyList},
		{statObject, `{"json": {"path": "[?@.mode == '0600'].type"}}`, "m.size() == 0", bareStatFile(true)},
		{statObject, `{"json": {"path": "x[*][1]"}}`, "m.all(v, v == 'c')", short},
	} {
		res := rule.Run(t.Context(), t.TempDir(), liveRule(t, c.object, host{files: []provider.File{c.file}}, c.read, c.expr, true))
		if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "baremetal could not read it for sure") {
			t.Errorf("%s over %s: %s, %s; want unknown naming the provider", c.expr, c.read, res.Verdict, res.Message)
		}
	}
	if res := rule.Run(t.Context(), t.TempDir(), jailRule(t, jailReply(true), `{"json": {"path": "filter.file_list[*]"}}`, "m.size() == 0", true)); res.Verdict != check.VerdictTrue {
		t.Errorf("a field apart from the marks, not there: %s, %s; want true", res.Verdict, res.Message)
	}
}

// reach places a reader's path against the marks: apart where a step
// leaves each, over at or above one, and under below one or where it
// cannot place the reader, the farthest over every mark. Planted breaks:
// [*] taking no token; an index taking any token; the pointer's ~1 left
// escaped; $ left in the path; the last mark's reach taken, not the
// farthest; a key besides path and as left placed.
func TestAReaderPathReachesAMark(t *testing.T) {
	journal := []string{"/filter/journal_matches"}
	for _, c := range []struct {
		read  string
		marks []string
		want  provider.PathReach
	}{
		{`{"json": {"path": "filter.journal_matches[*][1]"}}`, journal, provider.Under},
		{`{"json": {"path": "filter[*][0]"}}`, journal, provider.Under},
		{`{"json": {"path": "filter.journal_matches"}}`, journal, provider.Over},
		{`{"json": {"path": "filter"}}`, journal, provider.Over},
		{`{"json": {"path": "$"}}`, journal, provider.Over},
		{`{"json": {"path": "$.filter.total_failed"}}`, journal, provider.Apart},
		{`{"json": {"path": "filter.file_list[*]"}}`, journal, provider.Apart},
		{`{"json": {"path": "x[0][1]"}}`, []string{"/x/0"}, provider.Under},
		{`{"json": {"path": "x[1][1]"}}`, []string{"/x/0"}, provider.Apart},
		{`{"json": {"path": "['a/b'].c"}}`, []string{"/a~1b"}, provider.Under},
		{`{"json": {"path": "mode"}}`, []string{"/mode", "/filter/journal_matches"}, provider.Over},
		{`{"json": {"path": "a.b"}}`, []string{""}, provider.Under},
		{`{"json": {"path": "x[-1]"}}`, []string{"/y"}, provider.Under},
		{`{"json": {"path": "[?@.mode == '0600'].type"}}`, []string{"/y"}, provider.Under},
		{`{"json": {"path": "filter", "as": "record", "fields": {"t": "total_failed"}}}`, []string{"/y"}, provider.Under},
		{`{"json": {"path": "filter", "as": "map"}}`, []string{"/y"}, provider.Apart},
	} {
		rr, err := newReplyReader(*readSpec(t, c.read))
		if err != nil {
			t.Fatal(err)
		}
		if got := rr.reach(c.marks); got != c.want {
			t.Errorf("%s against %q: %d, want %d", c.read, c.marks, got, c.want)
		}
	}
}

// bareStatFile is the reply of a stat on a host whose stat takes no -c,
// as errata-ext-baremetal writes it in protocol 7, its unread fields
// empty and marked, when marked is set, and in protocol 4 otherwise.
func bareStatFile(marked bool) provider.File {
	if !marked {
		return provider.File{Path: "etc/x", Data: []byte(`{"type":"file","target":"","unknown":["mode","uid","user","gid","group"]}`)}
	}
	return provider.File{Path: "etc/x", Data: []byte(`{"type":"file","mode":"","uid":"","user":"","gid":"","group":"","target":"","unknown":["mode","uid","user","gid","group"]}`), Marks: []string{"/mode", "/uid", "/user", "/gid", "/group"}}
}

// A value of a marked file that holds no marked path reads as literal: the
// counts beside the Journal matches, and stat's type beside its unread
// fields, still decide a rule. Planted break:
// every value of a file with marks read as not literal.
func TestAFieldBesideAMarkReadsAsLiteral(t *testing.T) {
	for read, expr := range map[string]string{
		`{"json": {"path": "filter.total_failed"}}`: "m == ['4']",
		`{"json": {"path": "running"}}`:             "m == ['true']",
		`{"json": {"path": "filter.unknown[*]"}}`:   "m == ['journal_matches']",
	} {
		if res := rule.Run(t.Context(), t.TempDir(), jailRule(t, jailReply(true), read, expr, false)); res.Verdict != check.VerdictTrue {
			t.Errorf("%s: %s, %s; want true", read, res.Verdict, res.Message)
		}
	}
	stat := host{files: []provider.File{bareStatFile(true)}}
	if res := rule.Run(t.Context(), t.TempDir(), liveRule(t, statObject, stat, `{"json": {"path": "type"}}`, "m == ['file']", false)); res.Verdict != check.VerdictTrue {
		t.Errorf("stat's type beside its marks: %s, %s; want true", res.Verdict, res.Message)
	}
}

// Where errata cannot tell value by value, every value of the marked file
// is not literal: a reader that selects by a value with a filter, a file
// that holds the sentinel already; and a mark of no node is never written.
// Planted breaks: the filter check dropped; the sentinel check dropped.
func TestAMarkErrataCannotPlaceMarksTheWholeFile(t *testing.T) {
	filtered := `{"json": {"path": "[?@.total_failed == '4'].currently_failed"}}`
	if res := rule.Run(t.Context(), t.TempDir(), jailRule(t, jailReply(true), filtered, "m == ['0']", false)); res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "could not read it for sure") {
		t.Errorf("a filter: %s, %s; want unknown", res.Verdict, res.Message)
	}
	h := jailReply(true)
	h.files[0].Data = []byte(strings.Replace(unsureJail, `"jail":"sshd"`, `"jail":"`+sentinel+`"`, 1))
	if res := rule.Run(t.Context(), t.TempDir(), jailRule(t, h, `{"json": {"path": "filter.total_failed"}}`, "m == ['4']", false)); res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "could not read it for sure") {
		t.Errorf("a file holding the sentinel: %s, %s; want unknown", res.Verdict, res.Message)
	}
	bad := provider.File{Path: "x.json", Data: []byte(`{"a":"1"}`), Marks: []string{"/b"}}
	if _, ok := sentinelled(bad); ok {
		t.Error("a mark of no node was written")
	}
}

// Two marks, one inside the other's node, and marks out of the file's
// order, write the sentinel once at the outer node, the rest of the file
// as it was; a mark of the whole document writes it in place of all of it.
// Planted breaks: the spans not sorted; a span that starts where the last
// ended skipped (the mutation run's survivor).
func TestSentinelledWritesEachOuterMarkOnce(t *testing.T) {
	f := provider.File{Data: []byte(`{"z":[1, 2], "a": {"b": 3}}`), Marks: []string{"/a/b", "/z/1", "/a"}}
	got, ok := sentinelled(f)
	if want := `{"z":[1, "` + sentinel + `"], "a": "` + sentinel + `"}`; !ok || string(got) != want {
		t.Errorf("sentinelled = %s, %v; want %s", got, ok, want)
	}
	whole := provider.File{Data: []byte(`{"a":1}`), Marks: []string{""}}
	if got, ok := sentinelled(whole); !ok || string(got) != strconv.Quote(sentinel) {
		t.Errorf("sentinelled of the whole document = %s, %v", got, ok)
	}
}

// A record refuses a reply with marks, since the fixture keeps files
// alone and its witness would read the marked values as literal. Planted
// break: the marks check in record dropped.
func TestARecordRefusesAReplyWithMarks(t *testing.T) {
	ctx := check.WithEntry(check.WithRecorder(t.Context(), &check.Recorder{}), "m")
	err := record(ctx, "baremetal", jailReply(true).files)
	if err == nil || !strings.Contains(err.Error(), "baremetal marks values of fail2ban/sshd.json that it could not read for sure") {
		t.Errorf("record: %v", err)
	}
}
