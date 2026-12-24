package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "po", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules over a template and its German catalog: every
// message of the template has a translation in the catalog that is neither
// empty nor fuzzy, and the catalog's Language is de.
const config = `checks:
  - id: de-translates-the-template
    reason: a message without a translation shows in English to German users
    scope: repo
    extract:
      pot: {po: {file: locale/shop.pot}}
      de: {po: {file: locale/de/LC_MESSAGES/shop.po}}
    assert: >-
      pot.filter(t, t.msgid != '').all(t, de.exists(e, e.msgctxt == t.msgctxt && e.msgid == t.msgid
      && e.msgstr.all(s, s != '') && !('fuzzy' in e.flags)))
  - id: de-is-german
    reason: gettext picks the catalog's plural rule by its Language
    scope: repo
    extract:
      language: {po: {file: locale/de/LC_MESSAGES/shop.po, header: Language}}
    assert: language.all(l, l == 'de')
`

const pot = `msgid ""
msgstr ""
"Content-Type: text/plain; charset=CHARSET\n"

msgctxt "menu"
msgid "Open"
msgstr ""

msgid "One file"
msgid_plural "%d files"
msgstr[0] ""
msgstr[1] ""
`

const de = `msgid ""
msgstr ""
"Language: de\n"
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=2; plural=(n != 1);\n"

msgctxt "menu"
msgid "Open"
msgstr "Öffnen"

msgid "One file"
msgid_plural "%d files"
msgstr[0] "Eine Datei"
msgstr[1] "%d Dateien"
`

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rules follow the catalogs: they hold when every
// message is translated, and the translation rule fails when one is fuzzy.
// Planted break: record leaving out the flags of "#," lines, which held
// the rule.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"locale/shop.pot": pot, "locale/de/LC_MESSAGES/shop.po": de}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["locale/de/LC_MESSAGES/shop.po"] = strings.Replace(de, "msgctxt \"menu\"", "#, fuzzy\nmsgctxt \"menu\"", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE de-translates-the-template") || !strings.Contains(out, "1 erratum, 0 unknown") {
		t.Fatalf("exit %d, want 1 with de-translates-the-template failing:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line, and so does a binary MO file.
// Planted break: vouch passing the MO file's magic, which refused it only as
// bytes that are not UTF-8.
func TestAFileThatDoesNotReadMakesTheRuleUnknown(t *testing.T) {
	broken := strings.Replace(de, "msgstr \"Öffnen\"", "msgstr \"Öffnen", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"locale/shop.pot": pot, "locale/de/LC_MESSAGES/shop.po": broken}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "locale/de/LC_MESSAGES/shop.po:9: end-of-line within string") {
		t.Fatalf("exit %d, want 1 with the rule unknown at shop.po:9:\n%s", code, out)
	}
	text := strings.Replace(config, "LC_MESSAGES/shop.po, header", "LC_MESSAGES/shop.mo, header", 1)
	root := plug.Repo(t, map[string]string{"errata.yaml": text, "locale/shop.pot": pot, "locale/de/LC_MESSAGES/shop.po": de,
		"locale/de/LC_MESSAGES/shop.mo": "\xde\x12\x04\x95\x00\x00\x00\x00"})
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "locale/de/LC_MESSAGES/shop.mo: a binary MO catalog, which errata does not read") {
		t.Fatalf("exit %d, want 1 with the rule unknown naming the MO file:\n%s", code, out)
	}
}

// A path outside the repository is refused before the plugin is sent a
// byte: a file named with .. does not load. The refusal is the host's, the
// one every plugin's entry gets; this pins that a po entry gets it too.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	text := strings.Replace(config, "file: locale/shop.pot", "file: ../shop.pot", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "locale/de/LC_MESSAGES/shop.po": de}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
}
