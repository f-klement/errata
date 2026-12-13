package ini

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// anyEnd is a line end drawn from the three that end a line: a LF, a CRLF
// and a lone CR, for the dialects whose tool ends a line at each.
func anyEnd(t *rapid.T) func() string {
	return func() string { return rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(t, "end") }
}

// checkItems extracts every item's section, host and key from data and
// checks that each comes back with its value, in file order, at the line the
// renderer wrote it at, which lies inside the file and holds the key.
func checkItems(t *rapid.T, root, name string, data []byte, items []extracttest.Item, spec func(extracttest.Item) Spec) {
	if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	fileLines := strings.Split(string(core.LineFeeds(data)), "\n")
	want := map[string][]string{}
	for _, it := range items {
		id := it.Section + "\x00" + it.Host + "\x00" + it.Key
		want[id] = append(want[id], fmt.Sprintf("%s@%d", it.Value, it.Line))
	}
	for _, it := range items {
		got := extracttest.MustExtract(t, Build, spec(it), root)
		id := it.Section + "\x00" + it.Host + "\x00" + it.Key
		var texts []string
		for _, v := range got {
			extracttest.CheckLine(t, v, fileLines, data)
			if !strings.Contains(fileLines[v.At.Line-1], it.Key) {
				t.Fatalf("%q: line %d is %q, which does not hold the key\n%s", it.Key, v.At.Line, fileLines[v.At.Line-1], data)
			}
			texts = append(texts, fmt.Sprintf("%s@%d", v.Text, v.At.Line))
		}
		if strings.Join(texts, " ") != strings.Join(want[id], " ") {
			t.Fatalf("%+v: got %q, want %q\n%s", it, texts, want[id], data)
		}
	}
}

func TestPropertyPlainValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		items := extracttest.DrawItems(t, rapid.StringMatching(`[a-z][a-z:.-]{0,6}`), rapid.StringMatching(`[a-z][a-z_. -]{0,6}[a-z]`),
			rapid.StringMatching(`[a-z0-9]([a-z0-9.;#=:% -]{0,10}[a-z0-9])?`))
		w := extracttest.LineWriter{End: anyEnd(t)}
		for i := range items {
			if i == 0 || items[i].Section != items[i-1].Section {
				w.Add("[%s]", items[i].Section)
				if rapid.Bool().Draw(t, "comment") {
					w.Add("# k = x")
				}
			}
			items[i].Line = w.Add("%s%s%s", items[i].Key, rapid.SampledFrom([]string{" = ", "=", ": ", " :\t"}).Draw(t, "sep"), items[i].Value)
		}
		checkItems(t, root, "f.ini", []byte(w.Text.String()), items, func(it extracttest.Item) Spec { return ini("f.ini", it.Section, it.Key) })
	})
}

// PHP ends a line at a LF, a CRLF and a lone CR, and numbers lines as
// every dialect does. The planted break: the dialect's cursor counting a
// LF alone.
func TestPropertyPHPValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		// A key PHP reads as a boolean or null is refused, as PHP refuses
		// it (TestDialectsRefuseWhatTheirToolRefuses), so none is drawn.
		keys := rapid.StringMatching(`[a-z][a-z_]{0,6}`).Filter(func(k string) bool {
			return !slices.ContainsFunc(phpWords, func(w string) bool { return strings.EqualFold(w, k) })
		})
		items := extracttest.DrawItems(t, rapid.StringMatching(`[a-z]{1,4}`), keys, rapid.StringMatching(`x[a-z0-9]{0,6}`))
		w := extracttest.LineWriter{End: anyEnd(t)}
		for i := range items {
			if i == 0 || items[i].Section != items[i-1].Section {
				w.Add("[%s]", items[i].Section)
				if rapid.Bool().Draw(t, "comment") {
					w.Add("; k = x")
				}
			}
			items[i].Line = w.Add("%s = %s", items[i].Key, items[i].Value)
		}
		checkItems(t, root, "php.ini", []byte(w.Text.String()), items, func(it extracttest.Item) Spec { return ini("php.ini", it.Section, it.Key) })
	})
}

func TestPropertyGitValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		items := extracttest.DrawItems(t, rapid.StringMatching(`[a-z]{1,4}( [a-zA-Z "\\./]{0,6})?`), rapid.StringMatching(`[a-z][a-z0-9-]{0,6}`),
			rapid.StringMatching(`[a-z0-9 ;#"\\\t]{0,10}[a-z0-9]`))
		// git ends a line at a LF alone, a CR before it dropped; a lone CR is a
		// byte of the line to git, and ends one to errata's numbers.
		w := extracttest.LineWriter{End: func() string { return rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end") }}
		for i := range items {
			section, sub, hasSub := strings.Cut(items[i].Section, " ")
			if i == 0 || items[i].Section != items[i-1].Section {
				if hasSub {
					w.Add("[%s \"%s\"]", strings.ToUpper(section), strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(sub))
				} else {
					w.Add("[%s]", section)
				}
			}
			if rapid.Bool().Draw(t, "comment") {
				w.Add("# c\rx")
				w.Line++
			}
			value := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\t", `\t`).Replace(items[i].Value) + `"`
			items[i].Line = w.Add("\t%s = %s ; c", items[i].Key, value)
		}
		checkItems(t, root, ".gitconfig", []byte(w.Text.String()), items, func(it extracttest.Item) Spec {
			section, sub, hasSub := strings.Cut(it.Section, " ")
			if !hasSub {
				return gitSpec(".gitconfig", section, nil, strings.ToUpper(it.Key))
			}
			return gitSpec(".gitconfig", section, &sub, it.Key)
		})
	})
}

func TestPropertyAnsibleValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		groups := rapid.SampledFrom([]string{"web", "db", "web:vars", "db:vars"})
		items := extracttest.DrawItems(t, groups, rapid.StringMatching(`[a-z][a-z_]{0,6}`),
			// A value that starts with a letter is no Python literal, so a # in
			// it is text, as ansible reads it.
			rapid.StringMatching(`[a-z]([a-z0-9.#= -]{0,10}[a-z0-9])?`))
		w := extracttest.LineWriter{End: anyEnd(t)}
		for i := range items {
			if i == 0 || items[i].Section != items[i-1].Section {
				w.Add("[%s]", items[i].Section)
			}
			if strings.HasSuffix(items[i].Section, ":vars") {
				items[i].Line = w.Add("%s = %s", items[i].Key, items[i].Value)
				continue
			}
			items[i].Host = rapid.SampledFrom([]string{"h1", "h2.example.com"}).Draw(t, "host")
			items[i].Line = w.Add("%s other=1 %s=%q # c", items[i].Host, items[i].Key, items[i].Value)
		}
		checkItems(t, root, "hosts", []byte(w.Text.String()), items, func(it extracttest.Item) Spec {
			return Spec{File: "hosts", Section: it.Section, Host: it.Host, Key: it.Key}
		})
	})
}

// fail2ban reads jail.local over jail.conf, a section's own key over the
// one [DEFAULT] gives it, and returns the value at the line and the file
// that set it, for any line end. Each file writes a section once and a key
// once in it, as fail2ban requires, and the values hold no % and no ;
// after a blank. The planted break: jail.conf read after jail.local.
func TestPropertyFail2banValuesSitAtTheirLine(t *testing.T) {
	// git tracks both files, which each draw writes again.
	root := extracttest.Tracked(t, map[string]string{"jail.conf": "", "jail.local": ""})
	rapid.Check(t, func(t *rapid.T) {
		type set struct {
			value, file string
			line        int
		}
		held := map[string]set{} // by file, section and key
		sections := map[string]bool{}
		files := map[string][]byte{}
		for _, file := range []string{"jail.conf", "jail.local"} {
			w := extracttest.LineWriter{End: anyEnd(t)}
			for _, sec := range rapid.SliceOfDistinct(rapid.SampledFrom([]string{"DEFAULT", "sshd", "recidive"}), func(s string) string { return s }).Draw(t, "sections") {
				w.Add("[%s]", sec)
				sections[sec] = true
				for _, key := range rapid.SliceOfDistinct(rapid.SampledFrom([]string{"port", "ban_time", "log.path"}), func(s string) string { return s }).Draw(t, "keys") {
					value := rapid.StringMatching(`[a-z0-9]([a-z0-9.#=:/;-]{0,10}[a-z0-9])?`).Draw(t, "value")
					line := w.Add("%s%s%s", key, rapid.SampledFrom([]string{" = ", "=", ": ", " :\t"}).Draw(t, "sep"), value)
					held[file+"\x00"+sec+"\x00"+key] = set{value, file, line}
				}
			}
			files[file] = []byte(w.Text.String())
			if err := os.WriteFile(filepath.Join(root, file), files[file], 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want := func(sec, key string) (set, bool) {
			for _, from := range []string{sec, "DEFAULT"} {
				for _, file := range []string{"jail.local", "jail.conf"} {
					if s, ok := held[file+"\x00"+from+"\x00"+key]; ok {
						return s, true
					}
				}
			}
			return set{}, false
		}
		keys := map[string]bool{}
		for id := range held {
			keys[strings.Split(id, "\x00")[2]] = true
		}
		for key := range keys {
			parts := []string{"", "", key}
			for sec := range sections {
				s, ok := want(sec, parts[2])
				got := extracttest.MustExtract(t, Build, Spec{Where: core.Where{Files: []string{"jail.conf", "jail.local"}}, Section: sec, Key: parts[2]}, root)
				if !ok {
					if len(got) != 0 {
						t.Fatalf("%s %s: got %v, want none", sec, parts[2], got)
					}
					continue
				}
				if len(got) != 1 || got[0].Text != s.value || got[0].At.File != s.file || got[0].At.Line != s.line || got[0].NotLiteral {
					t.Fatalf("%s %s: got %+v, want %s at %s:%d\n%q\n%q", sec, parts[2], got, s.value, s.file, s.line, files["jail.conf"], files["jail.local"])
				}
				fileLines := strings.Split(string(core.LineFeeds(files[s.file])), "\n")
				extracttest.CheckLine(t, got[0], fileLines, files[s.file])
				if !strings.Contains(fileLines[s.line-1], parts[2]) {
					t.Fatalf("line %d of %s is %q, which does not hold the key", s.line, s.file, fileLines[s.line-1])
				}
			}
		}
	})
}
