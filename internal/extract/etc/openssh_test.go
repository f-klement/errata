package etc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// spelling is a line written first in a file, before " X 3": the block the
// value of X is under, "" for none, and the line X is at, which a lone CR
// in the spelling moves down.
type spelling struct {
	line  string
	block string
	at    int
}

// Each spelling was measured with OpenSSH_10.0p2 Debian-7+deb13u4 on a
// Debian 13 host, 2026-12-12, as the first line of an included file whose second
// is " MaxAuthTries 3" (sshd) or " ConnectionAttempts 3" (ssh), the main
// file setting 4 after the Include: sshd -T -C user=x,host=h,addr=1.2.3.4
// and ssh -G h print 4 where the line opens a block, which matches no
// connection, and 3 where it opens none. A line the tool refuses only for
// its keyword ("Bad configuration option") opens no block here either: the
// tool refuses the file, and errata reads it as an unknown keyword. The
// rows the #352 review measured are marked so.
var (
	sshdSpellings = []spelling{
		{"Match User nomatch", "Match User nomatch", 2},
		{`"Match" User nomatch`, "Match User nomatch", 2},
		{`Ma"tch" User nomatch`, "Match User nomatch", 2},
		{`""Match User nomatch`, "Match User nomatch", 2},
		{`"" Match User nomatch`, "Match User nomatch", 2},
		{`Match"" User nomatch`, "Match User nomatch", 2},
		{"Match\rUser nomatch", "Match User nomatch", 3},
		{"\rMatch User nomatch", "Match User nomatch", 3},
		{"Match=User nomatch", "Match User nomatch", 2},
		{"MATCH user nomatch", "Match user nomatch", 2},
		{"Match User nomatch\r", "Match User nomatch", 2},
		{"Match\tUser nomatch", "Match User nomatch", 2},
		{`"Match"User nomatch`, "Match User nomatch", 2},
		{`"Match""User" nomatch`, "Match User nomatch", 2},
		{"\"Match\"\tUser nomatch", "Match User nomatch", 2},
		{"=Match User nomatch", "Match User nomatch", 2},
		{" =Match User nomatch", "Match User nomatch", 2},
		{` ""Match User nomatch`, "Match User nomatch", 2}, // sshd takes the space off first; ssh does not
		{"\t\"\"Match User nomatch", "Match User nomatch", 2},
		{"\r\"\"Match User nomatch", "Match User nomatch", 3},
		{"Match = User nomatch", "Match User nomatch", 2},
		{"Match =User nomatch", "Match User nomatch", 2},
		{`Match User "nomatch"`, "Match User nomatch", 2},
		{"Match User 'nomatch'", "Match User nomatch", 2},
		{`Match "User" nomatch`, "Match User nomatch", 2},
		{"Match User=nomatch", "Match User=nomatch", 2},
		{"Match User nomatch\f", "Match User nomatch", 2},
		{"Match User nomatch # c", "Match User nomatch", 2},
		{`Match User "x y",nomatch`, `Match User "x y,nomatch"`, 2},
		{`Match User \"x`, `Match User "\"x"`, 2},
		{`Match User "a\"b",nomatch`, `Match User "a\"b,nomatch"`, 2},
		{`Match User a\\\\b`, `Match User "a\\\\b"`, 2},
		// Lines sshd passes over.
		{`"" "" Match User nomatch`, "", 2},
		{`""""Match User nomatch`, "", 2},
		{"Match\"\rUser nomatch", "", 3},
		{`"Match User nomatch`, "", 2},
		{"#Match User nomatch", "", 2},
		{`"#Match" User nomatch`, "", 2},
		{`""`, "", 2},
		{`"" ""`, "", 2},
		// Lines sshd refuses for their keyword.
		{"\fMatch User nomatch", "", 2},
		{"\vMatch User nomatch", "", 2},
		{"Match\fUser nomatch", "", 2},
		{`Match\ User nomatch`, "", 2},
		{`"Ma"tch User nomatch`, "", 2},
		{`Match"x" User nomatch`, "", 2},  // #352
		{`'Match' User nomatch`, "", 2},   // #352
		{"Match# User nomatch", "", 2},    // #352
		{`M"a"t"c"h User nomatch`, "", 2}, // #352
		{`Match" "User nomatch`, "", 2},   // #352
		{`Match"User" nomatch`, "", 2},    // #352
	}
	sshSpellings = []spelling{
		{"Host nomatch", "Host nomatch", 2},
		{`"Host" nomatch`, "Host nomatch", 2},
		{`"Host"nomatch`, "Host nomatch", 2},
		{`Ho"st" nomatch`, "Host nomatch", 2},
		{`""Host nomatch`, "Host nomatch", 2},
		{`"" Host nomatch`, "Host nomatch", 2},
		{"Host\rnomatch", "Host nomatch", 3},
		{"\rHost nomatch", "Host nomatch", 3},
		{"Host=nomatch", "Host nomatch", 2},
		{"HOST nomatch", "Host nomatch", 2},
		{"Host nomatch\r", "Host nomatch", 2},
		{" =Host nomatch", "Host nomatch", 2},
		{"=Host nomatch", "Host nomatch", 2},
		{"Host #x", "Host", 2},
		{`Host "x y"`, `Host "x y"`, 2},
		{`Host nomatch "#x"`, `Host nomatch "#x"`, 2},
		{"Host nomatch\f", "Host nomatch", 2},
		{`Match "host" nomatch`, "Match host nomatch", 2},
		{`Match host "x y",nomatch`, `Match host "x y,nomatch"`, 2},
		// Lines ssh passes over: it takes no white space off a line's start.
		{` ""Host nomatch`, "", 2},
		{"\t\"\"Host nomatch", "", 2},
		{"\r\"\"Host nomatch", "", 3},
		{`"" "" Host nomatch`, "", 2},
		{"Host\"\rnomatch", "", 3},
		{`"Host nomatch`, "", 2},
		{`"#Host" nomatch`, "", 2},
		{`""`, "", 2},
		// Lines ssh refuses for their keyword.
		{"\fHost nomatch", "", 2},
		{`Host\ nomatch`, "", 2},
	}
)

// A Match or Host line opens a block where OpenSSH reads it as one and
// nowhere else, whatever its quotes, escapes, = and CRs: a value under a
// spelling the tool reads as Match is conditional, never global. Planted
// breaks: the keyword cut at white space or = with its quotes kept, as
// before; a lone CR not white space in the keyword; sshd's leading white
// space kept; ssh's taken off.
func TestOpenSSHSpellings(t *testing.T) {
	for _, d := range []struct {
		file  string
		lines []spelling
	}{{"sshd_config", sshdSpellings}, {"ssh_config", sshSpellings}} {
		var cases []readCase
		for _, s := range d.lines {
			want := fmt.Sprintf("%s:%d=3", d.file, s.at)
			if s.block != "" {
				want += " [" + s.block + "]"
			}
			cases = append(cases, readCase{fmt.Sprintf("%s %q", d.file, s.line), map[string]string{d.file: s.line + "\n X 3\n"}, one(d.file, "x"), want})
		}
		runReads(t, cases)
	}
}

// A Match or Host line's words are the patterns OpenSSH matches, so a
// quoted word with a space is one pattern: Match User "x y",nomatch holds
// for no user x, Match User "x y",x holds for x, and Match host "h,x"
// holds for h (measured as above).
// Planted break: decider.block splitting at white space.
func TestOpenSSHBlockWords(t *testing.T) {
	runReads(t, []readCase{
		{"sshd quoted space", map[string]string{"sshd_config": "X 0\nMatch User \"x y\",nomatch\n X 1\n"}, matching("sshd_config", "x", map[string]string{"user": "x"}), "sshd_config:1=0"},
		{"ssh quoted space", map[string]string{"ssh_config": "Match host \"x y\",nomatch\n X 1\nHost *\n X 0\n"}, matching("ssh_config", "x", map[string]string{"host": "x"}), "ssh_config:4=0 [Host *]"},
		{"ssh Host quoted", map[string]string{"ssh_config": "Host \"x y\"\n X 1\nHost *\nX 0\n"}, matching("ssh_config", "x", map[string]string{"host": "x"}), "ssh_config:4=0 [Host *]"},
		{"sshd quoted space holds", map[string]string{"sshd_config": "X 0\nMatch User \"x y\",x\n X 1\n"}, matching("sshd_config", "x", map[string]string{"user": "x"}), `sshd_config:3=1 [Match User "x y,x"]`},
		{"ssh quoted space holds", map[string]string{"ssh_config": "Match host \"h x\",h\n X 1\n"}, matching("ssh_config", "x", map[string]string{"host": "h"}), `ssh_config:2=1 [Match host "h x,h"]`},
		{"ssh quoted list", map[string]string{"ssh_config": "Match host \"h,x\"\n X 1\n"}, matching("ssh_config", "x", map[string]string{"host": "h"}), "ssh_config:2=1 [Match host h,x]"},
		{"block: folds quotes", map[string]string{"sshd_config": "Match \"User\" 'git'\n X 1\n"}, Spec{Where: where("sshd_config"), Key: "x", Block: str(`match User "git"`)}, "sshd_config:2=1 [Match User git]"},
	})
}

// match_cfg_line ends a Match line's criteria at a word that starts with
// #, quoted or not, and refuses a criterion whose argument is missing,
// empty or starts with #. Measured as above, with sshd -T -C user=git and
// ssh -G h. Planted breaks: matchLine reading past the # word; matchRefusal
// taking an empty argument or one that starts with #.
func TestOpenSSHMatchComment(t *testing.T) {
	git := map[string]string{"user": "git"}
	runReads(t, []readCase{
		{"sshd quoted #", map[string]string{"sshd_config": "X 0\nMatch User git \"#x\" x User nomatch\n X 1\n"}, matching("sshd_config", "x", git), `sshd_config:3=1 [Match User git "#x" x User nomatch]`},
		{"sshd single quoted #", map[string]string{"sshd_config": "X 0\nMatch User git '#x' x\n X 1\n"}, matching("sshd_config", "x", git), `sshd_config:3=1 [Match User git "#x" x]`},
		{"sshd # last", map[string]string{"sshd_config": "X 0\nMatch User git \"#c\"\n X 1\n"}, matching("sshd_config", "x", git), `sshd_config:3=1 [Match User git "#c"]`},
		{"sshd all then #", map[string]string{"sshd_config": "X 0\nMatch all \"#x\" junk\n X 1\n"}, matching("sshd_config", "x", git), `sshd_config:3=1 [Match all "#x" junk]`},
		{"ssh quoted #", map[string]string{"ssh_config": "Match host h \"#x\" x host nomatch\n X 1\n"}, matching("ssh_config", "x", map[string]string{"host": "h"}), `ssh_config:2=1 [Match host h "#x" x host nomatch]`},
		// invalid-user takes no argument; a template line is not checked, as
		// its engine may write the missing word.
		{"sshd invalid-user", map[string]string{"sshd_config": "Match invalid-user\n X 1\n"}, one("sshd_config", "x"), `sshd_config:2=1 [Match invalid-user]`},
		{"sshd template", map[string]string{"sshd_config.j2": "Match User {{ u }} User\n X 1\n"}, one("sshd_config.j2", "x"), `sshd_config.j2:2=1 [Match User {{ u }} User]`},
		// ssh counts only the criteria before all, and refuses it after two.
		{"ssh all after one", map[string]string{"ssh_config": "Match host h all\n X 1\n"}, matching("ssh_config", "x", map[string]string{"host": "h"}), `ssh_config:2=1 [Match host h all]`},
	})
	for _, c := range []struct{ file, line string }{
		{"sshd_config", `Match User "#git"`},
		{"sshd_config", `Match User=""`},
		{"sshd_config", `Match User=#git`},
		{"ssh_config", `Match host "#h"`},
	} {
		// sshd takes a Match block's value over the X 0 outside any, and ssh
		// the first it reads, so either decides the block first.
		crit, text := map[string]string{"user": "git"}, "X 0\n"+c.line+"\n X 1\n"
		if c.file == "ssh_config" {
			crit, text = map[string]string{"host": "h"}, c.line+"\n X 1\nX 0\n"
		}
		_, err := extract(t, map[string]string{c.file: text}, matching(c.file, "x", crit))
		extracttest.WantError(t, err, `no argument but a comment or an empty word, which `)
	}
}

// A value is the arguments as sshd splits them, quotes and escapes taken
// off, joined by one space, as sshd -T writes it; an Include reads each
// word as one path. Measured with sshd -T and ssh -G, 10.0p2. Planted
// breaks: a value with its quotes kept; an Include's paths split at the
// spaces of the value.
func TestOpenSSHValues(t *testing.T) {
	runReads(t, []readCase{
		{"quoted", map[string]string{"sshd_config": "MaxAuthTries \"5\"\n"}, one("sshd_config", "maxauthtries"), "sshd_config:1=5"},
		{"quoted space", map[string]string{"sshd_config": "Banner \"/a b\"\n"}, one("sshd_config", "banner"), "sshd_config:1=/a b"},
		{"escaped space", map[string]string{"sshd_config": "Banner /a\\ b\n"}, one("sshd_config", "banner"), "sshd_config:1=/a b"},
		{"escaped quote", map[string]string{"sshd_config": "Banner \"a\\\"b\"\n"}, one("sshd_config", "banner"), "sshd_config:1=a\"b"},
		{"other quote", map[string]string{"sshd_config": "Banner 'a\"b'\n"}, one("sshd_config", "banner"), "sshd_config:1=a\"b"},
		{"kept \\", map[string]string{"sshd_config": "Banner a\\b\n"}, one("sshd_config", "banner"), "sshd_config:1=a\\b"},
		{"escaped \\", map[string]string{"sshd_config": "Banner a\\\\b\n"}, one("sshd_config", "banner"), "sshd_config:1=a\\b"},
		{"words", map[string]string{"sshd_config": "AuthorizedKeysFile  a\t  \"b c\"\n"}, one("sshd_config", "authorizedkeysfile"), "sshd_config:1=a b c"},
		{"quoted ~", map[string]string{"ssh_config": "IdentityFile \"~/a b\"\n"}, one("ssh_config", "identityfile"), "ssh_config:1=~/a b !lit"},
		{"escaped include", map[string]string{"ssh_config": "Include x\\ y.conf\n", "x y.conf": "User a\n"}, one("ssh_config", "user"), "x y.conf:1=a"},
		{"include with a quote", map[string]string{"sshd_config": "Include 'a\"b.conf'\n", "a\"b.conf": "Port 7\n"}, one("sshd_config", "port"), "a\"b.conf:1=7"},
		// A \ escapes a space only outside quotes, and a single quote anywhere.
		{"\\ space in quotes", map[string]string{"sshd_config": "Banner \"/a\\ b\"\n"}, one("sshd_config", "banner"), "sshd_config:1=/a\\ b"},
		{"escaped single quote", map[string]string{"sshd_config": "Banner /a\\'b\n"}, one("sshd_config", "banner"), "sshd_config:1=/a'b"},
	})
}

// The keywords OpenSSH reads the rest of the line for (wholeLines) keep it
// as sshd -T and ssh -G print it, quotes and comment included; sshd's
// Subsystem has its command written back as argv_assemble writes it; ssh's
// ProxyJump runs to its first # or white space, as parse_jump reads it.
// Each row measured with sshd -T and ssh -G, 10.0p2, 2026-12-12 (ssh -G
// writes an ssh:// URI back as user@host:port, which errata keeps as
// written). Planted breaks: such a keyword read as its words; the = kept
// before an ssh command; ProxyJump not cut at white space; Subsystem's
// command written without argv_assemble.
func TestOpenSSHWholeLines(t *testing.T) {
	var cases []readCase
	for _, c := range []struct{ file, line, want string }{
		{"sshd_config", `ForceCommand echo "a  b" # c`, `echo "a  b" # c`},
		{"sshd_config", "ForceCommand #x", "#x"},
		{"sshd_config", `ForceCommand ""`, `""`},
		{"sshd_config", "ForceCommand a'b'c", "a'b'c"},
		{"sshd_config", "ForceCommand   x\ty  ", "x\ty"},
		{"sshd_config", "ForceCommand==x", "=x"},
		{"sshd_config", "ForceCommand = = x", "= x"},
		{"sshd_config", `"ForceCommand"x # c`, "x # c"},
		{"sshd_config", "VersionAddendum foo # c", "foo # c"},
		{"sshd_config", "VersionAddendum #x", "#x"},
		{"sshd_config", `AuthorizedKeysCommand /bin/x "a b" # c`, `/bin/x "a b" # c`},
		{"sshd_config", "AuthorizedPrincipalsCommand /bin/x 'a' # c", "/bin/x 'a' # c"},
		{"sshd_config", "AuthorizedKeysCommand NONE", "NONE"},
		{"sshd_config", "AuthorizedKeysCommand = /usr/bin/x", "/usr/bin/x"},
		{"sshd_config", `Subsystem sftp "/usr/lib/sftp server" -l INFO`, `sftp "/usr/lib/sftp server" -l INFO`},
		{"sshd_config", `Subsystem sftp /x "a b" 'c"d' e\f # c`, `sftp /x "a b" c\"d e\\f`},
		{"sshd_config", `Subsystem sftp /x "" y`, "sftp /x  y"},
		{"sshd_config", `Subsystem sftp /x ""`, "sftp /x"},
		{"sshd_config", `Subsystem "s f" /x`, "s f /x"},
		{"sshd_config", `Subsystem sftp "a\ b"`, `sftp "a\\ b"`},
		{"ssh_config", "ProxyCommand ssh -W h bastion # c", "ssh -W h bastion # c"},
		{"ssh_config", "ProxyCommand #x", "#x"},
		{"ssh_config", `ProxyCommand ""`, `""`},
		{"ssh_config", "ProxyCommand==x", "x"},
		{"ssh_config", "ProxyCommand = = x", "x"},
		{"ssh_config", `LocalCommand echo "a  b" # c`, `echo "a  b" # c`},
		{"ssh_config", `RemoteCommand echo "a  b" # c`, `echo "a  b" # c`},
		{"ssh_config", "RemoteCommand #x", "#x"},
		{"ssh_config", `KnownHostsCommand /bin/x "a b" # c`, `/bin/x "a b" # c`},
		{"ssh_config", "VersionAddendum foo # c", "foo # c"},
		{"ssh_config", "ProxyJump bastion # c", "bastion"},
		{"ssh_config", "ProxyJump a b", "a"},
		{"ssh_config", "ProxyJump a\tb,c", "a"},
		{"ssh_config", "ProxyJump u@a:22 # c", "u@a:22"},
		{"ssh_config", "ProxyJump a,b # c", "a,b"},
		{"ssh_config", "ProxyJump = = b", "b"},
		{"ssh_config", `ProxyJump "a b"`, `"a`},
		{"ssh_config", "ProxyJump a#b", "a"},
	} {
		key, _, _ := strings.Cut(strings.Trim(c.line, `"`), " ")
		key, _, _ = strings.Cut(key, "=")
		key, _, _ = strings.Cut(key, `"`)
		cases = append(cases, readCase{fmt.Sprintf("%s %q", c.file, c.line), map[string]string{c.file: c.line + "\n"}, one(c.file, key), c.file + ":1=" + c.want})
	}
	runReads(t, cases)
}

// A line the tool refuses, or reads where errata cannot follow it, makes
// the rule unknown, never a value read from it: errata reads no value from
// a file the tool would not run with. The tool's refusal of each was
// measured as above, but a CR inside a word, which the tool reads as a
// byte of the word (Match User x<CR>y opens a block for the pattern), and a
// NUL byte. sshd keeps a line to its first NUL and joins the next line to
// it: #c<NUL>junk<LF>Match User nomatch opens no block, and
// Ma<NUL><LF>tch User nomatch opens one. ssh cuts the line at the NUL and
// joins nothing: Host nomatch<NUL>junk opens a block, and Ho<NUL><LF>st
// nomatch is two bad options. A template's marks keep a line the engine may finish. Planted
// breaks: each refusal dropped.
func TestOpenSSHRefusals(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{"sshd_config", "Match User \"nomatch\n X 3\n", `sshd_config: line 1 opens a quote it does not close, which sshd refuses`},
		{"ssh_config", "Host \"nomatch\n X 3\n", `ssh_config: line 1 opens a quote it does not close, which ssh refuses`},
		{"sshd_config", "Match\n X 3\n", `sshd_config: line 1 gives "Match" no argument, which sshd refuses`},
		{"sshd_config", "\"Match\"   \n X 3\n", `line 1 gives "Match" no argument`},
		{"sshd_config", "Match\\\n X 3\n", `line 1 gives "Match\\" no argument`},
		{"ssh_config", "Host\n X 3\n", `line 1 gives "Host" no argument, which ssh refuses`},
		{"ssh_config", "Host\fnomatch\n X 3\n", `line 1 gives "Host\fnomatch" no argument`},
		{"sshd_config", "PasswordAuthentication\n", `line 1 gives "PasswordAuthentication" no argument`},
		{"sshd_config", "Match #x\n X 3\n", `line 1 gives Match no criterion, which sshd refuses`},
		{"ssh_config", "Match #x\n X 3\n", `line 1 gives Match no criterion, which ssh refuses`},
		{"sshd_config", "Match \"\"\n X 3\n", `line 1 gives Match an empty word, which sshd refuses`},
		{"sshd_config", "Match User \"\"\n X 3\n", `line 1 gives Match an empty word`},
		{"ssh_config", "Host \"\"\n X 3\n", `line 1 gives Host an empty word, which ssh refuses`},
		{"ssh_config", "Match host \"\"\n X 3\n", `line 1 gives Match an empty word`},
		{"sshd_config", "Match User x\ry\n X 3\n", `line 1 holds a CR inside a word, which sshd reads as a byte of the word, where errata ends a line`},
		{"ssh_config", "Host x\ry\n X 3\n", `line 1 holds a CR inside a word, which ssh reads`},
		{"sshd_config", "\"Ma\rtch\" User nomatch\n X 3\n", `line 1 holds a CR inside a word`},
		{"sshd_config", "#c\x00junk\nMatch User nomatch\n X 3\n", `sshd_config: line 1 holds a NUL byte, where sshd stops reading the line`},
		{"sshd_config", "Ma\x00\ntch User nomatch\n X 3\n", `sshd_config: line 1 holds a NUL byte, where sshd stops reading the line`},
		{"ssh_config", "Host nomatch\x00junk\n X 3\n", `ssh_config: line 1 holds a NUL byte, where ssh stops reading the line`},
		{"sshd_config.j2", "Port 22\nBanner \"x\n", `sshd_config.j2: line 2 opens a quote`},
		// A word that starts with #, quoted or not, ends a Match line's
		// criteria, so none comes before it here.
		{"sshd_config", "Match \"#x\"\n X 3\n", `line 1 gives Match no criterion, which sshd refuses`},
		{"ssh_config", "Match '#x' host h\n X 3\n", `line 1 gives Match no criterion, which ssh refuses`},
		// The tools read every criterion of a Match line as they load the
		// file, so one they refuse refuses it, whatever the others say and
		// whatever block a value is in.
		{"sshd_config", "Match User nomatch User\n X 3\n", `sshd_config: line 1 gives the Match criterion "user" no argument, which sshd refuses`},
		{"sshd_config", "Match User \"#git\" User nomatch\n X 3\n", `line 1 gives the Match criterion "user" no argument but a comment or an empty word, which sshd refuses`},
		{"sshd_config", "Match User nomatch User=\n X 3\n", `line 1 gives the Match criterion "user" no argument but a comment or an empty word`},
		{"sshd_config", "Match User nomatch Address\n X 3\n", `line 1 gives the Match criterion "address" no argument`},
		{"sshd_config", "Match User nomatch all\n X 3\n", `line 1 puts Match all beside another criterion, which sshd refuses`},
		{"sshd_config", "Match User git all\n X 3\n", `line 1 puts Match all beside another criterion`},
		{"sshd_config", "Match all User nomatch\n X 3\n", `line 1 puts Match all beside another criterion`},
		{"ssh_config", "Match user \"#x\" host nomatch\n X 3\n", `ssh_config: line 1 gives the Match criterion "user" no argument but a comment or an empty word, which ssh refuses`},
		{"ssh_config", "Match host nomatch user\n X 3\n", `line 1 gives the Match criterion "user" no argument, which ssh refuses`},
		{"ssh_config", "Match host nomatch !user\n X 3\n", `line 1 gives the Match criterion "user" no argument`},
		{"ssh_config", "Match host nomatch user=\n X 3\n", `line 1 gives the Match criterion "user" no argument but a comment`},
		{"ssh_config", "Match host h host h all\n X 3\n", `line 1 puts Match all beside another criterion, which ssh refuses`},
		{"ssh_config", "Match all host nomatch\n X 3\n", `line 1 puts Match all beside another criterion`},
		// sshd's AuthorizedKeysCommand and AuthorizedPrincipalsCommand take
		// an absolute path or none, and nothing else after the keyword.
		{"sshd_config", "AuthorizedKeysCommand #x\n", `sshd_config: line 1 gives AuthorizedKeysCommand no absolute path, which sshd refuses`},
		{"sshd_config", "AuthorizedKeysCommand \"\"\n", `line 1 gives AuthorizedKeysCommand no absolute path`},
		{"sshd_config", "AuthorizedKeysCommand \"/usr/bin/x\"\n", `line 1 gives AuthorizedKeysCommand no absolute path`},
		{"sshd_config", "AuthorizedKeysCommand none # c\n", `line 1 gives AuthorizedKeysCommand no absolute path`},
		{"sshd_config", "AuthorizedPrincipalsCommand x\n", `line 1 gives AuthorizedPrincipalsCommand no absolute path, which sshd refuses`},
		{"sshd_config", "AuthorizedPrincipalsCommand #x\n", `line 1 gives AuthorizedPrincipalsCommand no absolute path`},
		// A keyword read as words with a comment alone or an empty word.
		{"sshd_config", "PasswordAuthentication #x\n", `sshd_config: line 1 gives "PasswordAuthentication" no argument but a comment or an empty word, which sshd refuses`},
		{"sshd_config", "PasswordAuthentication \"\"\n", `line 1 gives "PasswordAuthentication" no argument but a comment or an empty word`},
		{"sshd_config", "PasswordAuthentication \"\" yes\n", `line 1 gives "PasswordAuthentication" no argument but a comment or an empty word`},
		{"sshd_config", "PasswordAuthentication yes ''\n", `line 1 gives "PasswordAuthentication" no argument but a comment or an empty word`},
		{"sshd_config", "Include #x\nPort 2\n", `line 1 gives "Include" no argument but a comment or an empty word`},
		{"sshd_config", "AcceptEnv #x\n", `line 1 gives "AcceptEnv" no argument but a comment or an empty word`},
		{"sshd_config", "AllowUsers #x\n", `line 1 gives "AllowUsers" no argument but a comment or an empty word`},
		{"ssh_config", "User #x\n", `ssh_config: line 1 gives "User" no argument but a comment or an empty word, which ssh refuses`},
		{"ssh_config", "User \"\" x\n", `line 1 gives "User" no argument but a comment or an empty word`},
		{"ssh_config", "SendEnv #x\n", `line 1 gives "SendEnv" no argument but a comment or an empty word`},
		{"ssh_config", "Include \"\" x\nUser a\n", `line 1 gives "Include" no argument but a comment or an empty word`},
		// The tools take these, and read no value: sshd's PubkeyAuthOptions
		// is none, ssh's GlobalKnownHostsFile its default, and ssh's Include
		// reads no file. errata refuses them all the same, as it does not
		// keep a table of the keywords a tool reads so.
		{"sshd_config", "PubkeyAuthOptions #x\n", `line 1 gives "PubkeyAuthOptions" no argument but a comment or an empty word`},
		{"ssh_config", "GlobalKnownHostsFile #x\n", `line 1 gives "GlobalKnownHostsFile" no argument but a comment or an empty word`},
		{"ssh_config", "Include #x\nUser a\n", `line 1 gives "Include" no argument but a comment or an empty word`},
		// The whole-line keywords (TestOpenSSHWholeLines).
		{"sshd_config", "Subsystem sftp\n", `sshd_config: line 1 gives Subsystem no name or no command, which sshd refuses`},
		{"sshd_config", "Subsystem sftp #x\n", `line 1 gives Subsystem no name or no command`},
		{"sshd_config", "Subsystem \"\" /x\n", `line 1 gives Subsystem no name or no command`},
		{"sshd_config", "Subsystem sftp ''\n", `line 1 gives Subsystem no name or no command`},
		{"ssh_config", "ProxyJump #x\n", `ssh_config: line 1 gives ProxyJump no host before a comment, which ssh refuses`},
		{"ssh_config", "ProxyJump =\t#x\n", `line 1 gives ProxyJump no host before a comment`},
		// sshd keeps the CR in the value; errata, which ends a line there,
		// refuses it as it does a CR in a word.
		{"sshd_config", "ForceCommand x # a\rb\n", `sshd_config: line 1 holds a CR, which sshd reads as a byte of the value, where errata ends a line`},
		{"ssh_config", "ProxyCommand x # a\rb\n", `ssh_config: line 1 holds a CR, which ssh reads as a byte of the value`},
	} {
		_, err := extract(t, map[string]string{c.file: c.text}, one(c.file, "x"))
		extracttest.WantError(t, err, c.want)
	}
	runReads(t, []readCase{
		{"template quote", map[string]string{"sshd_config.j2": "{# don't #}\nBanner {{ x }}\n"}, one("sshd_config.j2", "banner"), "sshd_config.j2:2={{ x }} !lit"},
		{"template no argument", map[string]string{"sshd_config.j2": "{{extra}}\nPort 2\n"}, one("sshd_config.j2", "port"), "sshd_config.j2:2=2"},
		{"template empty word", map[string]string{"sshd_config.j2": "Banner \"\" {{ x }}\n"}, one("sshd_config.j2", "banner"), "sshd_config.j2:1= {{ x }} !lit"},
		{"template subsystem", map[string]string{"sshd_config.j2": "Subsystem {{ s }}\n"}, one("sshd_config.j2", "subsystem"), "sshd_config.j2:1={{ s }} !lit"},
	})
}
