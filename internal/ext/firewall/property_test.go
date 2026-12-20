package firewall

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every rule record lies on the line its rule is written on, in the order
// the file writes them, whatever comments, ufw tuple comments and blank
// lines stand between: in an iptables-restore file, where a rule is one
// line, and in an nftables config, where a rule may follow a ; on the
// line of another, or run on over a line ended by \. Planted breaks: a
// restore rule's line one past its own; an nft rule's line one past it.
func TestPropertyEveryRuleLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		nft := rapid.Bool().Draw(t, "nft")
		var b strings.Builder
		var want []string
		n := 1
		line := func(s string) {
			b.WriteString(s + "\n")
			n++
		}
		if nft {
			line("table inet f {")
			line("\tchain i {")
		} else {
			line("*filter")
			line(":INPUT DROP [0:0]")
		}
		for i := range rapid.IntRange(0, 10).Draw(t, "items") {
			port := strconv.Itoa(1000 + i)
			switch rapid.IntRange(0, 4).Draw(t, "kind") {
			case 0:
				line(rapid.SampledFrom([]string{"", "# a comment", "### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in"}).Draw(t, "comment"))
			case 1:
				if nft {
					want = append(want, strconv.Itoa(n)+" "+port, strconv.Itoa(n)+" "+port+"0")
					line("\t\ttcp dport " + port + " accept; udp dport " + port + "0 drop")
					continue
				}
				fallthrough
			case 2:
				if nft {
					want = append(want, strconv.Itoa(n)+" "+port)
					line("\t\ttcp dport \\")
					line("\t\t" + port + " accept")
					continue
				}
				fallthrough
			default:
				want = append(want, strconv.Itoa(n)+" "+port)
				if nft {
					line("\t\ttcp dport " + port + rapid.SampledFrom([]string{" accept", " accept # why", " counter accept"}).Draw(t, "tail"))
				} else {
					line(rapid.SampledFrom([]string{"", "[0:0] "}).Draw(t, "counters") + "-A INPUT -p tcp --dport " + port + " -j ACCEPT")
				}
			}
		}
		spec := ipSpec
		if nft {
			line("\t}")
			line("}")
			spec = nftSpec
		} else {
			line("COMMIT")
		}
		reply := ext.Extract(t, spec, accepttest.File("f", b.String()))
		if reply.Error != nil {
			t.Fatalf("%s\n%s", *reply.Error, b.String())
		}
		var got []string
		for _, v := range reply.Values {
			if field(v, "kind") != kindRule {
				continue
			}
			for _, p := range v.Data.Map {
				if p.Key == "dport" || p.Key == "sport" {
					for _, port := range p.Value.List {
						got = append(got, strconv.Itoa(v.Line)+" "+*port.Scalar)
					}
				}
			}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom\n%s", got, want, b.String())
		}
	})
}
