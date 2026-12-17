package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// errata plugin record writes the reply each live entry read into the
// witness's fixture, which unedited makes each rule true, so the witness
// holds and is an erratum; a break planted in the recorded replies then
// makes both witnesses hold. A record into a witness the rule does not
// list says to add it. A Secret is refused and nothing is written, and so
// is a rule one of whose entries found its system unreached, though the
// rule's provider is there; a program check, a
// repo rule, an unknown id and a bad witness name are refused. The
// planted breaks: record writing no file of an entry; the reply written
// below the fixture's root rather than its entry's directory; the
// Secret's refusal removed; the hint to list the witness never printed;
// Dispatch's skip recorded; a repo rule taken.
func TestPluginRecordWritesAFixtureTheRuleHoldsOn(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kubernetes")
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	root := liveRepo(t, map[string]string{
		"errata.yaml":                     liveConfig,
		"want.yaml":                       "replicas: 3\nhost: nas1\n",
		".errata/witness/drift/want.yaml": "replicas: 3\nhost: nas1\n",
	})
	for _, p := range []string{kube, metal} {
		if code, got := errataIn(t, root, "plugin", "install", "--file", p); code != ExitOK {
			t.Fatalf("install %s: exit %d: %s", p, code, got)
		}
	}
	for _, id := range []string{"replicas", "host"} {
		code, got := errataIn(t, root, "plugin", "record", id, "--witness", "drift")
		if code != ExitOK || !strings.Contains(got, id+" is true on the live system") {
			t.Fatalf("record %s: exit %d:\n%s", id, code, got)
		}
	}
	gitAdd(t, root, "add", "-A")
	code, got := errataIn(t, root, "check")
	for _, want := range []string{"replicas held on its witness drift", "host held on its witness drift", "0 witnesses held."} {
		if code != ExitErrata || !strings.Contains(got, want) {
			t.Fatalf("exit %d, want 1 and %q on the unedited fixture:\n%s", code, want, got)
		}
	}
	recorded := filepath.Join(root, ".errata/witness/drift/_live")
	for _, f := range []struct{ path, from, to string }{
		{"kubernetes/running/apps/v1/Deployment/prod/api.json", `"replicas": 3`, `"replicas": 2`},
		{"metal4/running/etc/x.conf", "host = nas1", "host = nas2"},
	} {
		p := filepath.Join(recorded, filepath.FromSlash(f.path))
		data, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(data), f.from) {
			t.Fatalf("recorded %s: %q, %v; want it to hold %q", f.path, data, err, f.from)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(data), f.from, f.to, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitAdd(t, root, "add", "-A")
	if code, got := errataIn(t, root, "check"); code != ExitOK || !strings.Contains(got, "2 witnesses held.") {
		t.Fatalf("exit %d, want 0 with both witnesses held on the planted break:\n%s", code, got)
	}

	code, got = errataIn(t, root, "plugin", "record", "replicas", "--witness", "other")
	if code != ExitOK || !strings.Contains(got, "replicas names no witness other yet: add it to the check's witness list.") {
		t.Fatalf("record into a witness the rule does not list: exit %d:\n%s", code, got)
	}

	writeAll(t, root, map[string]string{"errata.yaml": strings.Replace(liveConfig, "kind: Deployment", "kind: Secret", 1)})
	code, got = errataIn(t, root, "plugin", "record", "replicas", "--witness", "secret")
	if code != ExitUsage || !strings.Contains(got, "errata plugin record does not write the Secret prod/api into a fixture") {
		t.Fatalf("exit %d, want the Secret refused:\n%s", code, got)
	}
	if _, err := os.Stat(filepath.Join(root, ".errata/witness/secret")); !os.IsNotExist(err) {
		t.Fatalf("the refused record left the fixture secret: %v", err)
	}
	writeAll(t, root, map[string]string{"errata.yaml": `checks:
  - id: half
    reason: r
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
      unreached: {live: {provider: kubernetes, object: {kind: Gap, namespace: prod, name: api}, path: spec.replicas}}
    assert: size(running) >= 0 && size(unreached) >= 0
`})
	code, got = errataIn(t, root, "plugin", "record", "half", "--witness", "half")
	if code != ExitUsage || !strings.Contains(got, "half was skipped, so errata records nothing") {
		t.Fatalf("exit %d, want a rule a skip left part read refused:\n%s", code, got)
	}
	if _, err := os.Stat(filepath.Join(root, ".errata/witness/half")); !os.IsNotExist(err) {
		t.Fatalf("the refused record left the fixture half: %v", err)
	}
	writeAll(t, root, map[string]string{"errata.yaml": `checks:
  - {id: files, reason: r, scope: repo, run: ['true']}
  - {id: r, reason: r, scope: repo, extract: {a: {yaml: {file: want.yaml, path: host}}}, assert: 'size(a) >= 0'}
`})
	for args, want := range map[string]string{
		"files --witness drift":  "files is no rule of scope live",
		"r --witness drift":      "r is no rule of scope live",
		"absent --witness drift": `the config holds no check "absent"`,
		"files --witness a/b":    `--witness "a/b": name the witness`,
	} {
		if code, got := errataIn(t, root, append([]string{"plugin", "record"}, strings.Fields(args)...)...); code != ExitUsage || !strings.Contains(got, want) {
			t.Errorf("record %s: exit %d, want 2 and %q:\n%s", args, code, want, got)
		}
	}
}

// A reply's path is written below its entry's directory only when it is
// a clean relative path with slashes that stays there and holds no
// control character. The planted break: any path but the empty one
// taken.
func TestReplyPathFits(t *testing.T) {
	for p, want := range map[string]bool{
		"proc/cmdline":                   true,
		"apps/v1/Deployment/prod/a.json": true,
		"":                               false,
		"../x":                           false,
		"/etc/x":                         false,
		"a/./b":                          false,
		`a\b`:                            false,
		"C:x":                            false,
		"a\nb":                           false,
	} {
		if got := replyPathFits(p); got != want {
			t.Errorf("replyPathFits(%q) = %v, want %v", p, got, want)
		}
	}
}

// writeReplies takes the place of what the fixture recorded for each
// entry before, and leaves every other file of it: a stale reply of no
// file and stale files of an earlier recording are removed, and a reply of
// no file is the entry's empty .none beside its directory, which it
// replaces. The planted breaks: the .none written inside the entry's
// directory, where exists reads it as a file; a stale .none kept; an
// earlier recording's files kept.
func TestWriteRepliesTakesThePlaceOfAnEarlierRecording(t *testing.T) {
	const live = ".errata/witness/w/_live/"
	root := t.TempDir()
	writeAll(t, root, map[string]string{
		".errata/witness/w/want.yaml":                                "replicas: 3\n",
		live + "metal4/running.none":                                 "",
		live + "kubernetes/running/apps/v1/Deployment/prod/old.json": "{}",
		live + "metal4/gone/etc/x.conf":                              "host = nas1\n",
	})
	written, err := writeReplies(root, "w", []check.Recorded{
		{Provider: "metal4", Entry: "running", Files: []check.Reply{{Path: "etc/x.conf", Data: []byte("host = nas2\n")}}},
		{Provider: "kubernetes", Entry: "running", Files: []check.Reply{{Path: "apps/v1/Deployment/prod/api.json", Data: []byte("{}")}}},
		{Provider: "metal4", Entry: "gone"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{live + "metal4/running/etc/x.conf", live + "kubernetes/running/apps/v1/Deployment/prod/api.json", live + "metal4/gone.none"}
	if strings.Join(written, "\n") != strings.Join(want, "\n") {
		t.Errorf("wrote:\n%s\nwant:\n%s", strings.Join(written, "\n"), strings.Join(want, "\n"))
	}
	var held []string
	err = filepath.WalkDir(filepath.Join(root, ".errata"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			held = append(held, filepath.ToSlash(rel))
		}
		return err
	})
	slices.Sort(held)
	wantHeld := []string{".errata/witness/w/" + "want.yaml", live + "kubernetes/running/apps/v1/Deployment/prod/api.json", live + "metal4/gone.none", live + "metal4/running/etc/x.conf"}
	slices.Sort(wantHeld)
	if err != nil || strings.Join(held, "\n") != strings.Join(wantHeld, "\n") {
		t.Errorf("the fixture holds:\n%s\n%v\nwant:\n%s", strings.Join(held, "\n"), err, strings.Join(wantHeld, "\n"))
	}
	if data, err := os.ReadFile(filepath.Join(root, live+"metal4/gone.none")); err != nil || len(data) != 0 {
		t.Errorf("gone.none: %q, %v; want it empty", data, err)
	}
}

// writeReplies writes each host's reply of an entry with hosts below the
// host's own directory, a reply of no file as the host's .none beside it,
// and one host's reply never removes another's: the entry's directory is
// cleared once, of an earlier recording's hosts and of a reply recorded
// as an entry of one host, before any host is written. The planted
// breaks: the host left out of the directory, where the second host's
// reply took the first's place; the entry cleared before each host's
// write, which removed the hosts written before it.
func TestWriteRepliesWritesEachHostApart(t *testing.T) {
	const entry = ".errata/witness/w/_live/metal4/running/"
	root := t.TempDir()
	writeAll(t, root, map[string]string{
		".errata/witness/w/hosts.yaml": "nodes: [nas1]\n",
		entry + "old/etc/x.conf":       "host = old\n",
		entry + "etc/x.conf":           "host = flat\n",
		entry[:len(entry)-1] + ".none": "",
	})
	written, err := writeReplies(root, "w", []check.Recorded{
		{Provider: "metal4", Entry: "running", Host: "nas1", OnHost: true, Files: []check.Reply{{Path: "etc/x.conf", Data: []byte("host = nas1\n")}}},
		{Provider: "metal4", Entry: "running", Host: "nas2", OnHost: true, Files: []check.Reply{{Path: "etc/x.conf", Data: []byte("host = nas2\n")}}},
		{Provider: "metal4", Entry: "running", Host: "ssh://nas3:22", OnHost: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{entry + "nas1/etc/x.conf", entry + "nas2/etc/x.conf", entry + "ssh%3A%2F%2Fnas3%3A22.none"}
	if strings.Join(written, "\n") != strings.Join(want, "\n") {
		t.Errorf("wrote:\n%s\nwant:\n%s", strings.Join(written, "\n"), strings.Join(want, "\n"))
	}
	var held []string
	err = filepath.WalkDir(filepath.Join(root, ".errata"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			data, _ := os.ReadFile(p)
			held = append(held, filepath.ToSlash(rel)+"="+strings.TrimSpace(string(data)))
		}
		return err
	})
	slices.Sort(held)
	wantHeld := []string{".errata/witness/w/hosts.yaml=nodes: [nas1]", entry + "nas1/etc/x.conf=host = nas1", entry + "nas2/etc/x.conf=host = nas2", entry + "ssh%3A%2F%2Fnas3%3A22.none="}
	slices.Sort(wantHeld)
	if err != nil || strings.Join(held, "\n") != strings.Join(wantHeld, "\n") {
		t.Errorf("the fixture holds:\n%s\n%v\nwant:\n%s", strings.Join(held, "\n"), err, strings.Join(wantHeld, "\n"))
	}
}

// A host with no directory of its own, or two hosts of one entry whose
// directories differ in case alone, refuse the record before anything is
// removed or written. The planted breaks: the host's directory not
// checked first, which wrote nas1 before refusing; the case compare left
// out, which wrote NAS1's reply over nas1's on macOS and Windows.
func TestWriteRepliesRefusesAHostWithNoDirectoryOfItsOwn(t *testing.T) {
	for hosts, want := range map[[2]string]string{
		{"nas1", ".."}:      `the reply of entry "running" on host ".." has no directory of its own: the host ".." would name its entry's own directory`,
		{"nas1", "x.none"}:  `the host "x.none" ends with .none`,
		{"nas1", "NAS1"}:    `the hosts "nas1" and "NAS1" differ in case alone`,
		{"nas1", ""}:        "the host is empty",
		{"nas1", "../nas1"}: "",
	} {
		root := t.TempDir()
		writeAll(t, root, map[string]string{".errata/witness/w/_live/metal4/running/keep/x": "keep\n"})
		var replies []check.Recorded
		for _, h := range hosts {
			replies = append(replies, check.Recorded{Provider: "metal4", Entry: "running", Host: h, OnHost: true, Files: []check.Reply{{Path: "etc/x.conf", Data: []byte("host = " + h + "\n")}}})
		}
		written, err := writeReplies(root, "w", replies)
		if want == "" {
			if err != nil || len(written) != 2 || written[1] != ".errata/witness/w/_live/metal4/running/..%2Fnas1/etc/x.conf" {
				t.Errorf("%q: wrote %q, %v; want ../nas1 below its own directory", hosts, written, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", hosts, err, want)
		}
		if _, err := os.Stat(filepath.Join(root, ".errata/witness/w/_live/metal4/running/keep/x")); err != nil {
			t.Errorf("%q: the refused record removed the earlier recording: %v", hosts, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".errata/witness/w/_live/metal4/running/nas1")); !os.IsNotExist(err) {
			t.Errorf("%q: the refused record wrote nas1: %v", hosts, err)
		}
	}
}

// Every reply's path is checked before anything is written: a path that
// leaves its entry's directory, in the second entry, refuses the record
// before the first is written. The planted break: the paths not checked
// first, which wrote the first entry and the second's ../x beside it.
func TestWriteRepliesChecksEveryPathFirst(t *testing.T) {
	root := t.TempDir()
	_, err := writeReplies(root, "w", []check.Recorded{
		{Provider: "metal4", Entry: "a", Files: []check.Reply{{Path: "etc/x", Data: []byte("x")}}},
		{Provider: "metal4", Entry: "b", Files: []check.Reply{{Path: "../x", Data: []byte("x")}}},
	})
	if err == nil || !strings.Contains(err.Error(), `the reply of entry "b" names the file "../x", which is no path inside the fixture`) {
		t.Fatalf("error %v, want the path refused", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".errata")); !os.IsNotExist(err) {
		t.Fatalf("the refused record wrote: %v", err)
	}
}

// record writes through no symlink on the way to an entry's directory,
// wherever it sits: the witness's fixture, _live, the provider's or the
// entry's directory, or the entry's .none, though each leads inside the
// repository, where os.Root follows it. It refuses naming the link before
// it removes or writes anything. The planted break: noLinkOnTheWay not
// called, which removed victim/keep.txt and wrote the reply into victim.
func TestWriteRepliesWritesThroughNoSymlink(t *testing.T) {
	for link, target := range map[string]string{
		".errata":                                  "victim",
		".errata/witness":                          "../victim",
		".errata/witness/w":                        "../../victim",
		".errata/witness/w/_live":                  "../../../victim",
		".errata/witness/w/_live/metal4":           "../../../../victim",
		".errata/witness/w/_live/metal4/running":   "../../../../../victim",
		".errata/witness/w/_live/metal4/gone.none": "../../../../../victim/keep.txt",
	} {
		t.Run(link, func(t *testing.T) {
			root := t.TempDir()
			writeAll(t, root, map[string]string{"victim/keep.txt": "precious\n", "victim/running/keep.txt": "precious\n"})
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, link)), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
				t.Fatal(err)
			}
			_, err := writeReplies(root, "w", []check.Recorded{
				{Provider: "metal4", Entry: "running", Files: []check.Reply{{Path: "etc/x.conf", Data: []byte("x")}}},
				{Provider: "metal4", Entry: "gone"},
			})
			if err == nil || !strings.Contains(err.Error(), link+" is a symlink, and errata plugin record writes through none") {
				t.Fatalf("error %v, want the link %s refused", err, link)
			}
			var held []string
			_ = filepath.WalkDir(filepath.Join(root, "victim"), func(p string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					rel, _ := filepath.Rel(root, p)
					held = append(held, filepath.ToSlash(rel))
				}
				return err
			})
			if want := "victim/keep.txt victim/running/keep.txt"; strings.Join(held, " ") != want {
				t.Fatalf("victim holds %q, want %q", held, want)
			}
			if _, err := os.Lstat(filepath.Join(root, ".errata/witness/w/_live/metal4/running/etc/x.conf")); !os.IsNotExist(err) {
				t.Fatalf("record wrote the first entry before it refused the link: %v", err)
			}
			if data, _ := os.ReadFile(filepath.Join(root, "victim/keep.txt")); string(data) != "precious\n" {
				t.Fatalf("victim/keep.txt holds %q", data)
			}
		})
	}
}

// errata plugin record refuses a fixture whose _live is a symlink into
// the repository, and leaves what it leads to as it was. The planted
// break: noLinkOnTheWay not called, which removed
// victim/kubernetes/running/keep.txt and wrote the Deployment there.
func TestPluginRecordRefusesASymlinkInTheFixture(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kubernetes")
	root := liveRepo(t, map[string]string{
		"errata.yaml":                        liveConfig,
		"want.yaml":                          "replicas: 3\nhost: nas1\n",
		"victim/kubernetes/running/keep.txt": "precious\n",
		".errata/witness/drift/want.yaml":    "replicas: 3\nhost: nas1\n",
	})
	if err := os.Symlink("../../../victim", filepath.Join(root, ".errata/witness/drift/_live")); err != nil {
		t.Fatal(err)
	}
	if code, got := errataIn(t, root, "plugin", "install", "--file", kube); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, got)
	}
	code, got := errataIn(t, root, "plugin", "record", "replicas", "--witness", "drift")
	if code != ExitUsage || !strings.Contains(got, ".errata/witness/drift/_live is a symlink") {
		t.Fatalf("exit %d, want 2 and the link named:\n%s", code, got)
	}
	if _, err := os.Stat(filepath.Join(root, "victim/kubernetes/running/keep.txt")); err != nil {
		t.Errorf("record removed victim/kubernetes/running/keep.txt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "victim/kubernetes/running/apps")); !os.IsNotExist(err) {
		t.Errorf("record wrote into victim: %v", err)
	}
}
