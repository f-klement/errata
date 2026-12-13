package etc

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

func matching(file, key string, c map[string]string) Spec {
	return Spec{Where: where(file), Key: key, Match: c}
}

const sshdFile = `PasswordAuthentication no
Port 22
Port 2222
AcceptEnv LANG
Match User git,!root Address 10.0.0.0/8,198.51.100.*
  PasswordAuthentication yes
  AcceptEnv GIT_*
Match Group admin,ops LocalPort 2222
  PasswordAuthentication maybe
Match Host *.example.com RDomain blue LocalAddress 127.0.0.1
  PasswordAuthentication host
Match All
  AcceptEnv ALL
`

// With match:, sshd's values are those its Match blocks give the
// connection, first obtained, over those outside any block; a keyword of
// several values takes every one. Planted break: applied reading sshd in
// file order.
func TestSSHDMatch(t *testing.T) {
	files := map[string]string{"sshd_config": sshdFile}
	runReads(t, []readCase{
		{"no block matches", files, matching("sshd_config", "passwordauthentication", map[string]string{"user": "bob", "address": "1.2.3.4", "group": "staff", "localport": "22", "host": "a", "rdomain": "x", "localaddress": "::1"}),
			"sshd_config:1=no"},
		{"user and address", files, matching("sshd_config", "passwordauthentication", map[string]string{"user": "git", "address": "10.1.2.3"}),
			"sshd_config:6=yes [Match User git,!root Address 10.0.0.0/8,198.51.100.*]"},
		{"address by pattern", files, matching("sshd_config", "passwordauthentication", map[string]string{"user": "git", "address": "198.51.100.7"}),
			"sshd_config:6=yes [Match User git,!root Address 10.0.0.0/8,198.51.100.*]"},
		{"group and port", files, matching("sshd_config", "passwordauthentication", map[string]string{"user": "bob", "address": "1.2.3.4", "group": "staff,ops", "localport": "02222"}),
			"sshd_config:9=maybe [Match Group admin,ops LocalPort 2222]"},
		{"host in any case", files, matching("sshd_config", "passwordauthentication", map[string]string{"user": "bob", "address": "1.2.3.4", "group": "x", "localport": "1", "host": "WWW.Example.com", "rdomain": "blue", "localaddress": "127.0.0.1"}),
			"sshd_config:11=host [Match Host *.example.com RDomain blue LocalAddress 127.0.0.1]"},
		{"several values, Match over outside", files, matching("sshd_config", "acceptenv", map[string]string{"user": "git", "address": "10.0.0.1"}),
			"sshd_config:7=GIT_* [Match User git,!root Address 10.0.0.0/8,198.51.100.*] | sshd_config:13=ALL [Match All]"},
		{"several values outside any block", map[string]string{"sshd_config": sshdFile}, matching("sshd_config", "port", map[string]string{"user": "a"}),
			"sshd_config:2=22 | sshd_config:3=2222"},
	})
}

// An Address or LocalAddress entry without a / that sshd reads as an
// address is compared as one, in whatever spelling it is written, and the
// connection's address is unmapped where the entry is not. A pattern is
// matched against the address as sshd writes it, whatever spelling match:
// gives. Each row was measured with OpenSSH_10.0p2 Debian-7+deb13u4,
// sshd -T given that text (-C addr=2001:db8::1, fe80::1, fe80::1%lo,
// ::1.2.3.4 or 1.2.3.4, laddr likewise), but for the row 1.2.3.4 for
// ::ffff:1.2.3.4: sshd -T does not unmap the address -C gives, so that
// row is the answer a real connection gets, whose address sshd unmaps.
// Planted breaks: a bare entry matched as a pattern again, and a pattern
// matched against match:'s spelling.
func TestSSHDAddressSpellings(t *testing.T) {
	key := map[string]string{"Address": "address", "LocalAddress": "localaddress"}
	var cases []readCase
	for _, c := range []struct {
		crit, entry, addr string
		holds             bool
	}{
		{"Address", "2001:DB8::1", "2001:db8::1", true},
		{"Address", "2001:db8:0::1", "2001:db8::1", true},
		{"Address", "2001:0db8:0000:0000:0000:0000:0000:0001", "2001:db8::1", true},
		{"Address", "2001:db8::0.0.0.1", "2001:db8::1", true},
		{"Address", "FE80::1", "fe80::1", true},
		{"Address", "!2001:DB8::1,*", "2001:db8::1", false},
		{"Address", "!2001:DB8::1,*", "fe80::1", true},
		{"Address", "2001:db8::*", "2001:db8::1", true},
		{"Address", "::ffff:1.2.3.4", "1.2.3.4", false},
		{"Address", "1.2.3.4", "::ffff:1.2.3.4", true},
		{"Address", "2001:db8::*", "2001:DB8::1", true},
		{"Address", "!2001:db8::*,*", "2001:db8:0::1", false},
		{"Address", "FE80::?", "FE80::1", false},
		{"Address", "1.2.3.*", "::ffff:1.2.3.4", true},
		{"Address", "*:*", "::FFFF:1.2.3.4", false},
		{"Address", "*.2.3.4", "::102:304", true},
		{"Address", "*::1.2.3.4", "::0102:0304", true},
		{"Address", "fe80::*", "fe80::1%lo", true},
		{"LocalAddress", "2001:DB8::1", "2001:db8::1", true},
		{"LocalAddress", "2001:DB8::1", "1.2.3.4", false},
	} {
		file := "X 0\nMatch " + c.crit + " " + c.entry + "\n X 1\n"
		want := "sshd_config:1=0"
		if c.holds {
			want = "sshd_config:3=1 [Match " + c.crit + " " + c.entry + "]"
		}
		cases = append(cases, readCase{c.crit + " " + c.entry + " for " + c.addr, map[string]string{"sshd_config": file},
			matching("sshd_config", "x", map[string]string{key[c.crit]: c.addr}), want})
	}
	runReads(t, cases)
}

// sshdText writes an address as glibc's inet_ntop does, which these rows
// were measured with (Python's socket.inet_ntop on Debian 13), and a zone
// only where getnameinfo writes one of that form: a name on a link local
// address, an index on any other. Planted break: netip's String alone.
func TestSSHDText(t *testing.T) {
	for addr, want := range map[string]string{
		"::102:304":        "::1.2.3.4",
		"::1.0.0.0":        "::1.0.0.0",
		"::0.1.0.0":        "::0.1.0.0",
		"::1":              "::1",
		"::ff":             "::ff",
		"::":               "::",
		"::1:0:0":          "::1:0:0",
		"2001:DB8:0::1":    "2001:db8::1",
		"::ffff:0:1":       "::ffff:0.0.0.1",
		"1.2.3.4":          "1.2.3.4",
		"fe80::1%eth0":     "fe80::1%eth0",
		"ff02::1%eth0":     "ff02::1%eth0",
		"2001:db8::1%2":    "2001:db8::1%2",
		"::102:304%2":      "::1.2.3.4%2",
		"fe80::1%2":        "",
		"2001:db8::1%eth0": "",
	} {
		if got := sshdText(netip.MustParseAddr(addr)); got != want {
			t.Errorf("sshdText(%s) = %q; want %q", addr, got, want)
		}
	}
}

// A pattern met with a zone sshd may write otherwise makes the block
// unknown; an address or network entry does not need the text. Planted
// break: the text taken as match: spells it.
func TestSSHDAddressZoneUnknown(t *testing.T) {
	file := map[string]string{"sshd_config": "X 0\nMatch Address fe80::1,*2\n X 1\n"}
	_, err := extract(t, file, matching("sshd_config", "x", map[string]string{"address": "fe80::1%2"}))
	extracttest.WantError(t, err, `Match address "fe80::1,*2" holds a pattern, and sshd may write the zone of match: address otherwise`)
	got, err := extract(t, map[string]string{"sshd_config": "X 0\nMatch Address fe80::/10\n X 1\n"},
		matching("sshd_config", "x", map[string]string{"address": "fe80::1%2"}))
	if err != nil || got != "sshd_config:1=0" {
		t.Errorf("network entry: got %s, %v", got, err)
	}
}

// A Match block errata cannot decide makes the read an error, naming the
// block and why, when it comes before the value OpenSSH would apply; one
// after that value does not. Planted break: an undecided block taken as
// not matching.
func TestSSHDMatchUndecided(t *testing.T) {
	files := map[string]string{"sshd_config": sshdFile}
	for _, c := range []struct {
		match map[string]string
		want  string
	}{
		{map[string]string{"user": "git"}, `sshd_config:6 sets passwordauthentication under "Match User git,!root Address 10.0.0.0/8,198.51.100.*", which errata cannot decide for the connection match: names (user git): Match address needs the connection's address, which match: does not give`},
		{map[string]string{"user": "bob", "address": "1.1.1.1"}, "Match group needs the connection's group"},
		{map[string]string{"user": "bob", "address": "1.1.1.1", "group": "admin"}, "Match localport needs"},
	} {
		_, err := extract(t, files, matching("sshd_config", "passwordauthentication", c.match))
		extracttest.WantError(t, err, c.want)
	}
	for file, want := range map[string]string{
		"Match LocalAddress 10.0.0.1/8\n X a\n":  `gives Match localaddress "10.0.0.1/8", which errata does not read as sshd reads an address list`,
		"Match LocalAddress 10.0.0.0/33\n X a\n": `gives Match localaddress "10.0.0.0/33", which errata does not read`,
		"Match LocalPort ssh\n X a\n":            `gives Match localport "ssh", which is no port number`,
		"Match User\n X a\n":                     `gives the Match criterion "user" no argument, which sshd refuses`,
		"Match Version 9\n X a\n":                `errata does not read the criterion "version"`,
		"Match Exec true\n X a\n":                `names a Match criterion sshd does not know, "exec", which sshd refuses`,
		"Match User a\nInclude b\n":              "", // nothing sets X
		"Match User a Address 1.1.1.1\n X a\n":   "Match address needs",
	} {
		_, err := extract(t, map[string]string{"sshd_config": file, "b": "Y 1\n"}, matching("sshd_config", "x", map[string]string{"user": "a", "localaddress": "1.1.1.1", "localport": "22"}))
		if want == "" {
			if err != nil {
				t.Errorf("%q: %v", file, err)
			}
			continue
		}
		extracttest.WantError(t, err, want)
	}
}

// ssh reads its file in order, a value outside any block applying always,
// and the first value obtained wins. A Host line holds when the host, in
// lower case, matches a pattern and no negated one; a ! negates a Match
// criterion. Planted break: the ! of a criterion ignored.
func TestSSHMatch(t *testing.T) {
	file := `Host *.internal !bastion.internal
  User ops
  IdentityFile ~/.ssh/internal
Match !host *.internal user deploy
  User deployer
Match originalhost gw localuser me tagged x
  User gw
Host *
  User nobody
  IdentityFile ~/.ssh/id
`
	files := map[string]string{"ssh_config": file}
	runReads(t, []readCase{
		{"host", files, matching("ssh_config", "user", map[string]string{"host": "DB.internal", "user": "x"}), "ssh_config:2=ops [Host *.internal !bastion.internal]"},
		{"negated host", files, matching("ssh_config", "user", map[string]string{"host": "bastion.internal", "user": "x", "originalhost": "a"}), "ssh_config:9=nobody [Host *]"},
		{"negated criterion", files, matching("ssh_config", "user", map[string]string{"host": "a.example", "user": "deploy"}), "ssh_config:5=deployer [Match !host *.internal user deploy]"},
		{"every criterion", files, matching("ssh_config", "user", map[string]string{"host": "a.example", "user": "x", "originalhost": "gw", "localuser": "me", "tagged": "x"}), "ssh_config:7=gw [Match originalhost gw localuser me tagged x]"},
		{"several values", files, matching("ssh_config", "identityfile", map[string]string{"host": "a.internal"}),
			"ssh_config:3=~/.ssh/internal [Host *.internal !bastion.internal] !lit | ssh_config:10=~/.ssh/id [Host *] !lit"},
	})
	_, err := extract(t, files, matching("ssh_config", "user", map[string]string{"user": "x"}))
	extracttest.WantError(t, err, "a Host line matches the host, which match: does not give")
	for line, want := range map[string]string{
		"Match canonical\n User a\n":             "Match canonical holds on a pass",
		"Match final all\n User a\n":             "Match final holds on a pass",
		"Match localnetwork 10.0.0.0/8\n User a": `errata does not read the criterion "localnetwork"`,
	} {
		_, err := extract(t, map[string]string{"ssh_config": line}, matching("ssh_config", "user", map[string]string{"host": "h"}))
		extracttest.WantError(t, err, want)
	}
}

// wild is OpenSSH's match_pattern, and it charges the product of the
// lengths before it runs. Planted break: ? taken as a literal.
func TestWild(t *testing.T) {
	for _, c := range []struct {
		s, p string
		want bool
	}{
		{"", "", true}, {"", "*", true}, {"", "?", false}, {"a", "", false},
		{"abc", "a?c", true}, {"abc", "a*", true}, {"abc", "*c", true}, {"abc", "*b*", true},
		{"abcbd", "a*bd", true}, {"abcbe", "a*bd", false}, {"ab", "a**", true}, {"aXbXc", "a*b*c", true},
		{"abc", "abcd", false}, {"abc", "ab", false}, {"aaa", "a*a*a*a", false},
	} {
		got, err := wild(c.s, c.p, nil)
		if err != nil || got != c.want {
			t.Errorf("wild(%q, %q) = %t, %v; want %t", c.s, c.p, got, err, c.want)
		}
	}
	m := &core.Meter{Budget: 3 * 4}
	if _, err := wild("ab", "abc", m); err != nil {
		t.Errorf("a match of 12 units under a budget of 12: %v", err)
	}
	m = &core.Meter{Budget: 3*4 - 1}
	if _, err := wild("ab", "abc", m); !errors.Is(err, core.ErrWork) {
		t.Errorf("a match of 12 units under a budget of 11: %v", err)
	}
}

// The values outside any block of sshd are those no Match block reached:
// a Match line opens a block to the end of its file, and an included file's
// blocks end with it. Planted break: readOpenSSH's block kept across the
// files it reads.
func TestBlockEndsWithItsFile(t *testing.T) {
	runReads(t, []readCase{
		{"included Match", map[string]string{"sshd_config": "Include a.conf\nPort 1\n", "a.conf": "Match User x\nPort 2\n"},
			one("sshd_config", "port"), "a.conf:2=2 [Match User x] | sshd_config:2=1"},
	})
}

// A Match criterion errata cannot evaluate never lets a criterion that
// does not hold decide its block. A name the tool does not know is a
// refusal the tool always makes, so it refuses the file, every value
// unknown with match: or without. A value errata cannot read, which need
// not mean the tool refuses the file, makes only a value read under its
// block unknown: an address list errata does not read as addr_match_list
// does, a localnetwork list it does not read as addr_match_cidr_list does,
// and a LocalPort that is no port number. Each line was measured with
// OpenSSH_10.0p2 Debian-7+deb13u4 (sshd -T -C
// user=git,addr=1.2.3.4,lport=22 and ssh -G h): sshd and ssh refuse the
// unknown names (sshd has no exec, and reads "Match"=User as the criterion
// =User); sshd refuses 1.2.3.4/99, "1.2.3.4," and "!", and takes
// 10.0.0.*/8 as a pattern, LocalPort ssh as port 22 and LocalPort +22 as
// 22; ssh refuses each localnetwork row, fe80::1%lo for its %. sshd reads
// 010.0.0.1 as 8.0.0.1, 16909060 and 0x01020304 as 1.2.3.4 and 10.1 as
// 10.0.0.1, and fe80::1%lo by the host's interface lo; errata reads none
// of them, nor an entry with a colon netip refuses, which getaddrinfo may
// read. A criterion the tool knows and errata does not read (sessiontype,
// a localnetwork list errata reads) is no such criterion. Planted breaks:
// the unknown name refusal, and the address, bare address, localnetwork
// and port checks, each dropped; keep reading a value under such a block;
// all deciding such a block by its criteria.
func TestOpenSSHOpaqueCriteria(t *testing.T) {
	git := map[string]string{"user": "git", "address": "1.2.3.4", "localport": "22"}
	host := map[string]string{"host": "h"}
	specs := func(file, key string) []Spec {
		if file == "ssh_config" {
			return []Spec{one(file, key), matching(file, key, host)}
		}
		return []Spec{one(file, key), matching(file, key, git)}
	}
	for _, c := range []struct{ file, line, want string }{
		{"sshd_config", "Match Usr git User nomatch", `sshd_config: line 3 names a Match criterion sshd does not know, "usr", which sshd refuses`},
		{"sshd_config", "Match User nomatch Usr git", `line 3 names a Match criterion sshd does not know, "usr"`},
		{"sshd_config", "Match !User nomatch", `line 3 names a Match criterion sshd does not know, "!user"`},
		{"sshd_config", `"Match"=User nomatch`, `line 3 names a Match criterion sshd does not know, "=user"`},
		{"sshd_config", "Match==User nomatch", `line 3 names a Match criterion sshd does not know, "=user"`},
		{"sshd_config", "Match Exec true User nomatch", `line 3 names a Match criterion sshd does not know, "exec"`},
		{"ssh_config", "Match hots h host nomatch", `ssh_config: line 3 names a Match criterion ssh does not know, "hots", which ssh refuses`},
		{"ssh_config", "Match hots h all", `line 3 names a Match criterion ssh does not know, "hots"`},
		{"ssh_config", "Match host nomatch sessiontype=shell x", `line 3 names a Match criterion ssh does not know, "sessiontype=shell"`},
	} {
		// The key y is set outside the block, and still unknown.
		for _, key := range []string{"x", "y"} {
			for _, s := range specs(c.file, key) {
				_, err := extract(t, map[string]string{c.file: "Y 0\nX 0\n" + c.line + "\n X 1\n"}, s)
				extracttest.WantError(t, err, c.want)
			}
		}
	}
	for _, c := range []struct{ file, line, want string }{
		{"sshd_config", "Match Address 1.2.3.4/99 User nomatch", `sshd_config: line 4 sets x under "Match Address 1.2.3.4/99 User nomatch", and that Match line gives Match address "1.2.3.4/99", which errata does not read as sshd reads an address list, so errata cannot tell whether the block holds`},
		{"sshd_config", "Match Address 1.2.3.4, User nomatch", `gives Match address "1.2.3.4,", which errata does not read`},
		{"sshd_config", "Match Address ! User nomatch", `gives Match address "!", which errata does not read`},
		{"sshd_config", "Match User nomatch LocalAddress 10.0.0.*/8", `gives Match localaddress "10.0.0.*/8", which errata does not read`},
		{"sshd_config", "Match LocalPort ssh User nomatch", `gives Match localport "ssh", which is no port number, and sshd reads it as a service name of the host or refuses it`},
		{"sshd_config", "Match LocalPort +22 User nomatch", `gives Match localport "+22", which is no port number`},
		{"sshd_config", "Match LocalPort 65536 User nomatch", `gives Match localport "65536", which is no port number`},
		{"sshd_config", "Match Address 010.0.0.1 User nomatch", `gives Match address "010.0.0.1", which errata does not read as sshd reads an address list`},
		{"sshd_config", "Match Address !010.0.0.1,* User nomatch", `gives Match address "!010.0.0.1,*", which errata does not read`},
		{"sshd_config", "Match Address 16909060 User nomatch", `gives Match address "16909060", which errata does not read`},
		{"sshd_config", "Match Address 0x01020304 User nomatch", `gives Match address "0x01020304", which errata does not read`},
		{"sshd_config", "Match Address 10.1 User nomatch", `gives Match address "10.1", which errata does not read`},
		{"sshd_config", "Match Address 1:2:3:4:5:6:7:8:9 User nomatch", `gives Match address "1:2:3:4:5:6:7:8:9", which errata does not read`},
		{"sshd_config", "Match Address fe80::1::2 User nomatch", `gives Match address "fe80::1::2", which errata does not read`},
		{"sshd_config", "Match Address fe80::1%lo User nomatch", `gives Match address "fe80::1%lo", which errata does not read`},
		{"sshd_config", "Match User nomatch LocalAddress 01.2.3.4", `gives Match localaddress "01.2.3.4", which errata does not read`},
		{"ssh_config", "Match localnetwork 10/8 host nomatch", `ssh_config: line 4 sets x under "Match localnetwork 10/8 host nomatch", and that Match line gives Match localnetwork "10/8", which errata does not read as ssh reads a list of networks, so errata cannot tell whether the block holds`},
		{"ssh_config", "Match localnetwork 10.0.0.1/8 host nomatch", `gives Match localnetwork "10.0.0.1/8", which errata does not read`},
		{"ssh_config", "Match localnetwork 10.0.0.0/8, host nomatch", `gives Match localnetwork "10.0.0.0/8,", which errata does not read`},
		{"ssh_config", "Match localnetwork !10.0.0.0/8 host nomatch", `gives Match localnetwork "!10.0.0.0/8", which errata does not read`},
		{"ssh_config", "Match localnetwork 10/8 all", `gives Match localnetwork "10/8", which errata does not read`},
		{"ssh_config", "Match localnetwork fe80::1%lo host nomatch", `gives Match localnetwork "fe80::1%lo", which errata does not read`},
		{"ssh_config", "Match host nomatch localnetwork=10.0.0.*", `gives Match localnetwork "10.0.0.*", which errata does not read`},
	} {
		for _, s := range specs(c.file, "x") {
			_, err := extract(t, map[string]string{c.file: "Y 0\nX 0\n" + c.line + "\n X 1\n"}, s)
			extracttest.WantError(t, err, c.want)
		}
	}
	runReads(t, []readCase{
		{"outside the block", map[string]string{"sshd_config": "Y 0\nMatch Address 1.2.3.4/99\n X 1\n"}, matching("sshd_config", "y", git), "sshd_config:1=0"},
		{"outside the block, no match:", map[string]string{"sshd_config": "Y 0\nMatch LocalPort ssh\n X 1\n"}, one("sshd_config", "y"), "sshd_config:1=0"},
		{"outside the block, localnetwork", map[string]string{"ssh_config": "Y 0\nMatch localnetwork 10/8\n X 1\n"}, matching("ssh_config", "y", host), "ssh_config:1=0"},
		{"known criterion", map[string]string{"ssh_config": "Match host nomatch sessiontype shell\n X 1\nHost *\n X 0\n"}, matching("ssh_config", "x", host), "ssh_config:4=0 [Host *]"},
		{"networks errata reads", map[string]string{"ssh_config": "Match localnetwork 10.0.0.0/8,::1 host nomatch\n X 1\nHost *\n X 0\n"}, matching("ssh_config", "x", host), "ssh_config:4=0 [Host *]"},
		{"port number", map[string]string{"sshd_config": "X 0\nMatch LocalPort 022 User git\n X 1\nMatch LocalPort 0\n X 2\n"}, matching("sshd_config", "x", git), "sshd_config:3=1 [Match LocalPort 022 User git]"},
		{"network", map[string]string{"sshd_config": "X 0\nMatch Address !10.0.0.0/8,1.2.3.0/24\n X 1\n"}, matching("sshd_config", "x", git), "sshd_config:3=1 [Match Address !10.0.0.0/8,1.2.3.0/24]"},
		{"pattern", map[string]string{"sshd_config": "X 0\nMatch Address abc,1.2.3.* User git\n X 1\n"}, matching("sshd_config", "x", git), "sshd_config:3=1 [Match Address abc,1.2.3.* User git]"},
	})
	// A User line under such a block may apply, so ssh's Match user after
	// it is undecided rather than matched against the connection's user.
	_, err := extract(t, map[string]string{"ssh_config": "Match localnetwork 10/8 host nomatch\n User git\nMatch user git\n X 1\nX 0\n"}, matching("ssh_config", "x", map[string]string{"host": "h", "user": "git"}))
	extracttest.WantError(t, err, `ssh_config:2 sets user before the Match line, and ssh matches user against what it sets`)
}
