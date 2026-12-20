package firewall

import (
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzExtract sends files under spec and returns the reply, failing the
// test when errata refuses it.
func fuzzExtract(t *testing.T, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return ext.Within(1<<20).Extract(t, spec, files...)
}

// onItsLine fails the test unless v lies on a line of its file and not at
// line 0, whose text, as the file wrote it, ok accepts for the record v
// is; and unless v names its key. That the file is one of files and has
// the line, errata's acceptance holds (ext).
func onItsLine(t *testing.T, v wire.Value, files []wire.File, ok func(kind, line string, v wire.Value) bool) {
	t.Helper()
	if v.Line < 1 || v.Key == nil {
		t.Fatalf("the value %s lies at line 0, or lacks its key", accepttest.JSON(v))
	}
	data := accepttest.Data(files, v)
	kind := *v.Data.Map[0].Value.Scalar
	if line := extracttest.RawLine(data, v.Line); !ok(kind, line, v) {
		t.Fatalf("the %s record %s is on the line %q\n%q", kind, accepttest.JSON(v), line, data)
	}
}

// field is the scalar field key of a record value.
func field(v wire.Value, key string) string {
	for _, p := range v.Data.Map {
		if p.Key == key && p.Value.Scalar != nil {
			return *p.Value.Scalar
		}
	}
	return ""
}

// Whatever a file holds, the plugin replies with a reply errata reads, and
// every record lies on its line: a rule on the line of its -A or -I, its
// counters before it or not, a chain on its declaration or, for a builtin
// chain the file never declares, its table's line.
func FuzzRestore(f *testing.F) {
	f.Add([]byte("*filter\n:INPUT DROP [0:0]\n-A INPUT -s 10.1,10.2 -p tcp --dport 22 -j ACCEPT\nCOMMIT\n"), false)
	f.Add([]byte("*nat\n[1:2] -A POSTROUTING -o eth0 -j MASQUERADE\nCOMMIT\n*filter\n-I INPUT 1 -m multiport -p udp --dports 53,67:68 -j ACCEPT\nCOMMIT\n"), false)
	f.Add([]byte("*filter\n:ufw6-user-input - [0:0]\n### tuple ### allow any 22 ::/0 any ::/0 in\n-A ufw6-user-input -p tcp --dport 22 -j ACCEPT\n-A ufw6-user-input -p udp --dport 22 -j ACCEPT\nCOMMIT\n"), true)
	f.Fuzz(func(t *testing.T, data []byte, v6 bool) {
		spec := ipSpec
		if v6 {
			spec = ip6Spec
		}
		files := []wire.File{{Path: "rules", Data: data}}
		for _, v := range fuzzExtract(t, spec, files...).Values {
			onItsLine(t, v, files, func(kind, line string, v wire.Value) bool {
				if kind == kindRule {
					// getopt permutes, so -A or -I may follow other options
					// (measured: iptables-nft-restore 1.8.11 loads
					// -d 10.0.0.1 -A POSTROUTING -o eth0).
					cmd := strings.TrimLeft(line, " \t")
					if strings.HasPrefix(cmd, "[") {
						_, cmd, _ = strings.Cut(cmd, "]")
					}
					return slices.ContainsFunc(strings.Fields(cmd), func(w string) bool {
						return strings.HasPrefix(w, "-A") || strings.HasPrefix(w, "-I") || strings.HasPrefix(w, "--append") || strings.HasPrefix(w, "--insert")
					})
				}
				// iptables-restore skips blanks after the : and the *, as errata
				// does (measured: ": r - [0:0]" declares r).
				return declares(line, ":", field(v, "chain")) || declares(line, "*", field(v, "table"))
			})
		}
	})
}

// Whatever a config and a file it may include hold, the plugin replies
// with a reply errata reads, and every record lies on its line: a chain on
// a line that names it, an include on a line that holds include, and a
// rule on a line that holds something other than a comment and the }
// and ; that close what came before it.
func FuzzNftables(f *testing.F) {
	f.Add([]byte("flush ruleset\ndefine a = { 10.0.0.0/8 }\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0; policy drop;\n\t\tip saddr $a tcp dport { 22, 443 } accept\n\t}\n}\ninclude \"nftables.d/*.nft\"\n"), []byte("add rule inet f i iifname lo accept\n"))
	f.Add([]byte("table ip t {\n\tset s { type ipv4_addr; elements = { 10.0.0.1 } }\n\tchain c {\n\t\tip daddr @s udp dport vmap { 53 : accept, 67 : jump d }\n\t}\n\tchain d { \\\n drop; }\n}\n"), []byte("table ip t {\n\tchain c {\n\t\ttcp sport >= 1024 counter log prefix \"x\" return comment \"y\"\n\t}\n}\n"))
	f.Add([]byte("include \"/etc/nftables.d/a.nft\"\ninclude \"missing.nft\"\nredefine x = 1\nundefine x\n"), []byte("define x = \"multi\nline\"\n"))
	// Planted break: a rule's line one past its own, which the } after it
	// gave.
	f.Fuzz(func(t *testing.T, main, part []byte) {
		files := []wire.File{{Path: "etc/nftables.conf", Data: main}, {Path: "etc/nftables.d/a.nft", Data: part}}
		for _, v := range fuzzExtract(t, nftSpec, files...).Values {
			onItsLine(t, v, files, func(kind, line string, v wire.Value) bool {
				switch kind {
				case kindChain:
					return strings.Contains(line, field(v, "chain"))
				case kindInclude:
					return strings.Contains(line, "include")
				}
				// A block may close before the rule on its line, as in
				// "};chain d{p".
				text := strings.TrimLeft(line, " \t};")
				return text != "" && !strings.HasPrefix(text, "#")
			})
		}
	})
}

// declares reports whether line is mark, blanks, then name: a chain's or a
// table's line of a restore file.
func declares(line, mark, name string) bool {
	rest, ok := strings.CutPrefix(line, mark)
	return ok && strings.HasPrefix(strings.TrimLeft(rest, " \t"), name)
}
