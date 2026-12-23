package baremetal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The tool reads of #375 that need no root, each as a spec on admin@nas1,
// the program it runs, its arguments, the reply's path, the fixture its
// fake program writes and the reply the plugin makes of it.
var noRootCases = []struct {
	key, spec, program string
	args               []string
	reply, fixture     string
	want               string
}{
	{"ethtool", `{"host":"admin@nas1","ethtool":{"iface":"eth0","features":["large-receive-offload","tx-checksum-ipv4","generic-receive-offload"]}}`, "ethtool", []string{"-k", "eth0"}, "ethtool/eth0/features", "ethtool-k.txt",
		"large-receive-offload: off [fixed]\ntx-checksum-ipv4: off [fixed]\ngeneric-receive-offload: off\n"},
	{"systemd", `{"host":"admin@nas1","systemd":"manager"}`, "systemctl", []string{"show"}, "systemd/manager", "systemctl-show.txt", ""},
}

// ethtool -k and systemctl show need no root, so the script runs each as
// the ssh user, whoever it is, with its fixed arguments, and sudo never
// runs; the reply is what the program wrote, or for ethtool the lines of
// the features named, in the object's order, without the tab that
// indents a feature under its group. A host without the program makes the
// rule unknown. Planted breaks: the script's mode self dropped, so a user
// who is not root gets a gap; toolMode not choosing self; ethtoolReply
// keeping the tab; the features replied in another order than named.
func TestAToolThatNeedsNoRootRunsAsTheSshUser(t *testing.T) {
	for _, c := range noRootCases {
		want := c.want
		if want == "" {
			want = toolFixture(t, c.fixture)
		}
		for _, uid := range []string{"1000", "0"} {
			h := newToolHost(t, uid)
			sudo := h.tool(h.sys, "sudo", "", "", 0)
			tool := h.tool(h.sys, c.program, c.fixture, "", 0)
			r := readReply(t, c.spec, 1<<20)
			if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != c.reply || string(r.Files[0].Data) != want {
				t.Errorf("%s as uid %s: replied %+v, want %q", c.key, uid, r, want)
			}
			if got := logged(t, tool); !slices.Equal(got, c.args) {
				t.Errorf("%s as uid %s: %s ran with %q, want %q", c.key, uid, c.program, got, c.args)
			}
			if logged(t, sudo) != nil {
				t.Errorf("%s as uid %s: sudo ran", c.key, uid)
			}
		}
		newToolHost(t, "1000")
		r := readReply(t, c.spec, 1<<20)
		if want := "admin@nas1 has no " + c.program + ", in the system's directories or on the ssh user's PATH"; r.Error == nil || !strings.HasPrefix(*r.Error, want) {
			t.Errorf("%s on a host without %s: replied %+v, want an error naming %q", c.key, c.program, r, want)
		}
		f := fakeSSH(t, "exit 0")
		readReply(t, c.spec, 1<<20)
		args := f.args()
		if want := "sh -c '" + toolScript + "' sh 'self' '" + c.program + "' '" + strings.Join(c.args, "' '") + "'"; args[len(args)-1] != want {
			t.Errorf("%s sent\n%s\nwant\n%s", c.key, args[len(args)-1], want)
		}
	}
}

// An object of a tool read of #375 the plugin would not hand to ssh is
// refused with its reason, before ssh starts: a value other than the one
// each key takes; an interface's name the kernel does not take (empty,
// past 15 bytes, . or .., white space, /, :), or one the plugin refuses
// besides (a \, a control character, a byte past ASCII, a leading -); a
// feature that is no feature name, past 31 bytes, or named twice; no
// features, or more than 64; an ethtool object not exactly iface and
// features; sudo beside a command that needs no root; and two keys. user
// beside no unit, beside a host that names no user, or one that is no
// unitUserName, is refused too. Planted breaks: the value
// check of oneValue dropped; checkIface taking /; the leading -
// check dropped; the duplicate feature check dropped; ParseSpec's refusal
// of sudo for sudoNoRoot dropped; checkUnitUser not called.
func TestAHostToolObjectThePluginWouldNotSendIsRefused(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	eth := func(iface string, features ...string) string {
		name, err := json.Marshal(iface)
		if err != nil {
			t.Fatal(err)
		}
		return `{"host":"nas1","ethtool":{"iface":` + string(name) + `,"features":["` + strings.Join(features, `","`) + `"]}}`
	}
	for spec, want := range map[string]string{
		`{"host":"nas1","journal":"list"}`:                                  `journal "list" is not boots, the one value journal takes`,
		`{"host":"nas1","needrestart":"-r a"}`:                              `needrestart "-r a" is not services, the one value needrestart takes`,
		`{"host":"nas1","systemd":"ssh.service"}`:                           `systemd "ssh.service" is not manager, the one value systemd takes`,
		eth("", "rx-gro-hw"):                                                `ethtool iface "" is no interface name the kernel takes`,
		eth("enp1s0abcdefghij", "rx-gro-hw"):                                "1 to 15 bytes",
		eth(".", "rx-gro-hw"):                                               "one that is not . or .. and holds",
		eth("..", "rx-gro-hw"):                                              "one that is not . or .. and holds",
		eth("a b", "rx-gro-hw"):                                             "holds white space, /, :",
		eth("a/b", "rx-gro-hw"):                                             "holds white space, /, :",
		eth("a:1", "rx-gro-hw"):                                             "holds white space, /, :",
		eth(`a\b`, "rx-gro-hw"):                                             "holds white space, /, :",
		eth("a\tb", "rx-gro-hw"):                                            "holds white space, /, :",
		eth("a\nb", "rx-gro-hw"):                                            "holds white space, /, :",
		eth("a\x01b", "rx-gro-hw"):                                          "holds white space, /, :",
		eth("aé", "rx-gro-hw"):                                              "holds white space, /, :",
		eth("-x", "rx-gro-hw"):                                              "starts with -",
		eth("eth0", "RX-GRO"):                                               `ethtool feature "RX-GRO" is no feature name`,
		eth("eth0", "-x"):                                                   "is no feature name",
		eth("eth0", "a b"):                                                  "is no feature name",
		eth("eth0", strings.Repeat("a", 32)):                                "at most 31 bytes",
		eth("eth0", "rx-gro-hw", "rx-gro-hw"):                               "names rx-gro-hw twice",
		`{"host":"nas1","ethtool":{"iface":"eth0"}}`:                        "ethtool features names from 1 to 64 features",
		`{"host":"nas1","ethtool":{"iface":"eth0","features":[]}}`:          "from 1 to 64",
		eth("eth0", strings.Split(strings.Repeat("a,", 65), ",")[:65]...):   "from 1 to 64",
		`{"host":"nas1","ethtool":{"iface":"eth0","features":["a"],"x":1}}`: `unknown field "x"`,
		`{"host":"nas1","ethtool":"eth0"}`:                                  "ethtool names an interface and its features as {iface: enp1s0",
		`{"host":"nas1","ethtool":{"iface":"eth0","features":["a"]},"sudo":true}`:                                     "ethtool -k eth0 runs as the ssh user, who needs no root for it, so ethtool takes no sudo",
		`{"host":"admin@nas1","systemd":"manager","sudo":true}`:                                                       "systemctl show runs as the ssh user, who needs no root for it, so systemd takes no sudo",
		`{"host":"nas1","journal":"boots","needrestart":"services"}`:                                                  "exactly one of file",
		`{"host":"nas1","systemd":"manager","ethtool":{"iface":"a","features":["b"]}}`:                                "exactly one of file",
		`{"host":"admin@nas1","journal":"boots","user":true}`:                                                         "user reads a unit from the ssh user's own systemd, and the object names no unit",
		`{"host":"nas1","unit":"a.service","properties":["ActiveState"],"user":true}`:                                 "user reads unit a.service from the ssh user's own systemd, by systemctl --user --machine=<user>@, so host names that user, such as admin@nas1",
		`{"host":"a%b@nas1","unit":"a.service","properties":["ActiveState"],"user":true}`:                             "from the systemd of a%b, which is no user name the plugin takes",
		`{"host":"1a@nas1","unit":"a.service","properties":["ActiveState"],"user":true}`:                              "which is no user name",
		`{"host":"` + strings.Repeat("a", 32) + `@nas1","unit":"a.service","properties":["ActiveState"],"user":true}`: "which is no user name",
		`{"host":"admin@nas1","unit":"a.service","properties":["ActiveState"],"user":true,"sudo":true}`:               "sudo reads a file as root",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	for _, iface := range []string{"enp1s0", "a", "eth0.100", "br-1f2e3d4c5b6a", "wg_0@x", "abcdefghijklmno", "a'b"} {
		if _, err := ParseSpec([]byte(eth(iface, "rx-gro-hw", "tx-udp_tnl-segmentation"))); err != nil {
			t.Errorf("ethtool iface %q: %v, want it taken", iface, err)
		}
	}
	if _, err := ParseSpec([]byte(`{"host":"nas1","ethtool":null}`)); err == nil || !strings.Contains(err.Error(), "null") {
		t.Errorf("ethtool of null: %v, want it refused", err)
	}
}

// What a tool's command of #375 writes is replied only once it is what the
// tool writes, and an empty answer is an error in each, never a file a
// rule allowing an empty value would pass on: needrestart -b's lines
// opening on NEEDRESTART-VER, with no NEEDRESTART-PID line, which it
// writes in user mode alone; journalctl's JSON list of at least one boot,
// numbered as journalctl numbers them, and not its table, which
// journalctl before 251 writes for -o json; systemctl show's properties,
// each once, Version among them; ethtool -k's features under the
// interface asked, each named one among them. Planted breaks:
// needrestartReply taking a PID line; journalReply taking an empty list;
// checkBoot not comparing the index; checkBoot taking a boot ID twice;
// systemdReply taking a property twice; systemdReply not asking for
// Version; ethtoolReply not checking the interface; ethtoolLine taking any
// state; featureLines taking a feature twice; ethtoolReply taking a
// feature it did not find.
func TestAHostToolAnswerOutOfShapeIsAnError(t *testing.T) {
	needrestart := `{"host":"root@nas1","needrestart":"services"}`
	journal := `{"host":"root@nas1","journal":"boots"}`
	systemd := `{"host":"nas1","systemd":"manager"}`
	ethtool := `{"host":"nas1","ethtool":{"iface":"eth0","features":["rx-gro-hw","tx-checksum-ipv4"]}}`
	run := mark + "run /usr/sbin/x\n"
	b := func(index int, id string) string {
		return `{"index":` + strconv.Itoa(index) + `,"boot_id":"` + id + `","first_entry":1,"last_entry":2}`
	}
	id1, id2 := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for _, c := range []struct{ spec, out, want, reply string }{
		{needrestart, run + toolFixture(t, "needrestart-b.txt"), "", toolFixture(t, "needrestart-b.txt")},
		{needrestart, run + toolFixture(t, "needrestart-b-container.txt"), "", toolFixture(t, "needrestart-b-container.txt")},
		{needrestart, run + "NEEDRESTART-VER: 3.11\n", "", "NEEDRESTART-VER: 3.11\n"},
		{needrestart, run + "NEEDRESTART-VER: 3.6\nNEEDRESTART-UCCUR: \nNEEDRESTART-SVC: ssh.service\n", "", "NEEDRESTART-VER: 3.6\nNEEDRESTART-UCCUR: \nNEEDRESTART-SVC: ssh.service\n"},
		{needrestart, run, "wrote no first line NEEDRESTART-VER: <version>", ""},
		{needrestart, run + "NEEDRESTART-KSTA: 1\n", "no first line NEEDRESTART-VER", ""},
		{needrestart, run + "NEEDRESTART-VER: 3.11\nNEEDRESTART-PID: sleep=1234\n", "a line NEEDRESTART-PID:, which needrestart writes only in user mode", ""},
		{needrestart, run + "NEEDRESTART-VER: 3.11\nScanning processes...\n", `"Scanning processes...", which is not a NEEDRESTART- line`, ""},
		{needrestart, run + "NEEDRESTART-VER: 3.11", "a last line with no line break", ""},
		{journal, run + toolFixture(t, "journalctl-list-boots.json"), "", toolFixture(t, "journalctl-list-boots.json")},
		{journal, run + "[" + b(0, id1) + "]", "", "[" + b(0, id1) + "]"},
		{journal, run, "wrote no JSON list of boots", ""},
		{journal, run + "[]\n", "no boot, where the journal holds at least the one it was written in", ""},
		{journal, run + "null\n", "no boot", ""},
		{journal, run + "IDX BOOT ID FIRST ENTRY LAST ENTRY\n  0 " + id1 + " Tue\n", "no JSON list of boots", ""},
		{journal, run + "[" + b(0, id1) + "] []", "more than one JSON document", ""},
		{journal, run + "[" + b(-1, id1) + "," + b(-1, id2) + "]", "the boot " + id2 + " at index -1, where journalctl numbers it 0", ""},
		{journal, run + "[" + b(1, id1) + "]", "at index 1, where journalctl numbers it 0", ""},
		{journal, run + "[" + b(-1, id1) + "," + b(0, id1) + "]", "the boot " + id1 + " twice", ""},
		{journal, run + `[{"index":0,"boot_id":"` + id1 + `","first_entry":1}]`, "a boot without its index, its boot ID of 32 hex digits, its first entry or its last", ""},
		{journal, run + `[{"index":null,"boot_id":"` + id1 + `","first_entry":1,"last_entry":2}]`, "a boot without its index", ""},
		{journal, run + "[" + b(0, strings.ToUpper(id1)) + "]", "a boot without its index, its boot ID", ""},
		{journal, run + `[{"index":0,"boot_id":"` + id1 + `","first_entry":"1","last_entry":2}]`, "no JSON list of boots", ""},
		{systemd, run + toolFixture(t, "systemctl-show.txt"), "", toolFixture(t, "systemctl-show.txt")},
		{systemd, run, "wrote nothing, where it writes every property of the manager", ""},
		{systemd, run + "RuntimeWatchdogUSec=0\n", "no Version, which systemctl show writes for the manager", ""},
		{systemd, run + "Version=257\nRuntimeWatchdogUSec=0\nRuntimeWatchdogUSec=1min\n", `"RuntimeWatchdogUSec=1min", which is not a property and its value, each property once`, ""},
		{systemd, run + "Version=257\nEnvironment=A=b\nc\n", `"c", which is not a property and its value`, ""},
		{systemd, run + "Version=257", "a last line with no line break", ""},
		{ethtool, run + toolFixture(t, "ethtool-k.txt"), "", "rx-gro-hw: off [fixed]\ntx-checksum-ipv4: off [fixed]\n"},
		{ethtool, run + "Features for eth0:\n\ttx-checksum-ipv4: on [requested off]\nrx-gro-hw: off [requested on]\n", "", "rx-gro-hw: off [requested on]\ntx-checksum-ipv4: on [requested off]\n"},
		{ethtool, run, `wrote no first line "Features for eth0:"`, ""},
		{ethtool, run + "Features for eth1:\nrx-gro-hw: off\ntx-checksum-ipv4: off\n", `no first line "Features for eth0:"`, ""},
		{ethtool, run + "Features for eth0:\n", "no feature rx-gro-hw, which the interface's driver does not have under that name", ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: off\n", "no feature tx-checksum-ipv4", ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: maybe\ntx-checksum-ipv4: off\n", `"rx-gro-hw: maybe", which is not a feature and its state`, ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: off [not requested]\ntx-checksum-ipv4: off\n", "which is not a feature and its state", ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: off\n\nrx-gro-hw: on\ntx-checksum-ipv4: off\n", `"", which is not a feature and its state`, ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: off\nrx-gro-hw: on\ntx-checksum-ipv4: off\n", "the feature rx-gro-hw twice", ""},
		{ethtool, run + "Features for eth0:\nrx-gro-hw: off\ntx-checksum-ipv4: off", "a last line with no line break", ""},
	} {
		fakeSSH(t, "printf %s "+quote(c.out))
		r := readReply(t, c.spec, 1<<20)
		switch {
		case c.want == "" && (r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != c.reply):
			t.Errorf("%s answered %q: replied %+v, want %q", c.spec, c.out, r, c.reply)
		case c.want != "" && (r.Error == nil || !strings.Contains(*r.Error, c.want)):
			t.Errorf("%s answered %q: replied %+v, want an error naming %q", c.spec, c.out, r, c.want)
		}
	}
}

// A command of #375 that fails is unknown with its message, never a gap or
// no file: ethtool -k on an interface the host does not have (measured,
// ethtool 6.1 and 6.14), journalctl with no journal file (measured, 257),
// and systemctl show on a host that does not run systemd (measured, 257).
// Planted break: toolFailed reading any failure as no file.
func TestAHostToolThatFailsIsUnknownWithItsMessage(t *testing.T) {
	for _, c := range []struct{ spec, program, stderr, want string }{
		{`{"host":"nas1","ethtool":{"iface":"nope0","features":["rx-gro-hw"]}}`, "ethtool", "netlink error: no device matches name (offset 24)\nnetlink error: No such device\n", "ethtool -k nope0 on nas1 failed with status 1: netlink error: no device matches name (offset 24) netlink error: No such device"},
		{`{"host":"root@nas1","journal":"boots"}`, "journalctl", "No journal files were found.\nNo boot found.\n", "journalctl --list-boots -o json on root@nas1 failed with status 1: No journal files were found. No boot found."},
		{`{"host":"nas1","systemd":"manager"}`, "systemctl", "System has not been booted with systemd as init system (PID 1). Can't operate.\nFailed to connect to system scope bus via local transport: Host is down\n", "systemctl show on nas1 failed with status 1: System has not been booted"},
	} {
		h := newToolHost(t, "0")
		h.tool(h.sys, c.program, "", c.stderr, 1)
		r := readReply(t, c.spec, 1<<20)
		if r.Error == nil || r.Gap != nil || r.Files != nil || !strings.HasPrefix(*r.Error, c.want) {
			t.Errorf("%s writing %q: replied %+v, want the error %q", c.program, c.stderr, r, c.want)
		}
	}
}

// A spec request takes journal and needrestart with sudo and declares
// each command as the root read errata.lock records, and none without
// sudo; ethtool and systemd declare none. journal replies JSON, so it goes
// with json alone; exists is refused over each key of #375, since each
// always replies, naming the reader to use, and for ethtool the stat that
// asks whether an interface is there. Planted breaks: journal left out of
// document; the exists refusal dropped for the keys of #375; root naming
// nothing for a command through sudo.
func TestASpecRequestDeclaresTheHostToolsRootReads(t *testing.T) {
	var reply wire.SpecReply
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"json","object":{"host":"admin@nas1","journal":"boots","sudo":true}},` +
		`{"reader":"regex","object":{"host":"admin@nas1","needrestart":"services","sudo":true}},` +
		`{"reader":"regex","object":{"host":"root@nas1","needrestart":"services"}},` +
		`{"reader":"regex","object":{"host":"admin@nas1","systemd":"manager"}},` +
		`{"reader":"regex","object":{"host":"admin@nas1","ethtool":{"iface":"eth0","features":["rx-gro-hw"]}}},` +
		`{"reader":"ini","object":{"host":"admin@nas1","unit":"a.service","properties":["UnitFileState"],"user":true}},` +
		`{"reader":"regex","object":{"host":"nas1","journal":"boots"}},` +
		`{"reader":"exists","object":{"host":"nas1","journal":"boots"}},` +
		`{"reader":"exists","object":{"host":"nas1","needrestart":"services"}},` +
		`{"reader":"exists","object":{"host":"nas1","systemd":"manager"}},` +
		`{"reader":"exists","object":{"host":"nas1","ethtool":{"iface":"eth0","features":["rx-gro-hw"]}}}]}`
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"=journalctl --list-boots -o json",
		"=needrestart -b",
		"=",
		"=",
		"=",
		"=",
		"journal boots replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: '[*].boot_id'}",
		"journal always replies what journalctl --list-boots -o json writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: '[*].boot_id'}",
		"needrestart always replies what needrestart -b writes while it runs, which exists would read as true whatever it holds; read it with regex, such as regex: {pattern: '^NEEDRESTART-SVC: (.+)$'}",
		"systemd always replies what systemctl show writes while it runs, which exists would read as true whatever it holds; read it with regex, such as regex: {pattern: '^RuntimeWatchdogUSec=(.+)$'}",
		"ethtool always replies what ethtool -k eth0 writes while it runs, which exists would read as true whatever it holds; read it with regex, such as regex: {pattern: '^large-receive-offload: (\\S+)'}, and ask whether an interface is there with stat: /sys/class/net/<iface>, type: link",
	}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		root, isRoot := strings.CutPrefix(w, "=")
		switch {
		case isRoot && root == "" && (r.Error != nil || r.Root == nil || len(r.Root) != 0):
			t.Errorf("entry %d: %+v, want root []", i, r)
		case isRoot && root != "" && (r.Error != nil || !slices.Equal(r.Root, []string{root})):
			t.Errorf("entry %d: %+v, want root [%s]", i, r, root)
		case !isRoot && (r.Error == nil || *r.Error != w):
			t.Errorf("entry %d: %+v, want the error %q", i, r, w)
		}
	}
}

// A unit with user: true is shown from the ssh user's own manager:
// systemctl show --user --machine=<the ssh user>@, then the options and
// the unit as for a unit of the system, so the read asks no other user's
// manager; without user, systemctl runs as before. A user name with a .,
// which systemctl takes, and one of 31 bytes, the longest, are asked as
// any other. The reply is the properties' lines under the unit's show
// path, and an answer out of shape names the command. Planted breaks:
// unitScope ignoring user; the machine naming no user; "$@" left out of
// unitScript; showCommand naming the system's command for a user unit;
// unitUserName without .; unitUserName one byte shorter.
func TestAUserUnitIsShownFromTheSshUsersOwnManager(t *testing.T) {
	fakeSSH(t, thisHost)
	show, err := filepath.Abs("testdata/show/257-sshd.txt")
	if err != nil {
		t.Fatal(err)
	}
	props := `"properties":["UnitFileState","ExecStart","Environment"]`
	asked := "--property=LoadState,ActiveState,UnitFileState,ExecStart,Environment"
	long := strings.Repeat("a", 31)
	reply := "ExecStart={ path=/usr/sbin/sshd ; argv[]=/usr/sbin/sshd -D $SSHD_OPTS ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=\nUnitFileState=enabled\n"
	for spec, want := range map[string][]string{
		`{"host":"admin@nas1","unit":"ssh.service",` + props + `,"user":true}`:           {"show", "--user", "--machine=admin@", "--no-pager", asked, "--", "ssh.service"},
		`{"host":"ssh://_svc-1@nas1:22","unit":"ssh.service",` + props + `,"user":true}`: {"show", "--user", "--machine=_svc-1@", "--no-pager", asked, "--", "ssh.service"},
		`{"host":"admin@nas1","unit":"ssh.service",` + props + `}`:                       {"show", "--no-pager", asked, "--", "ssh.service"},
		`{"host":"first.last@nas1","unit":"ssh.service",` + props + `,"user":true}`:      {"show", "--user", "--machine=first.last@", "--no-pager", asked, "--", "ssh.service"},
		`{"host":"` + long + `@nas1","unit":"ssh.service",` + props + `,"user":true}`:    {"show", "--user", "--machine=" + long + "@", "--no-pager", asked, "--", "ssh.service"},
	} {
		log := fakeSystemctl(t, show)
		r := readReply(t, spec, 1<<20)
		if len(r.Files) != 1 || r.Files[0].Path != "systemctl/ssh.service/show" || string(r.Files[0].Data) != reply {
			t.Errorf("%s: replied %+v %s", spec, r, said(r))
		}
		got, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if args := strings.Fields(string(got)); !slices.Equal(args, want) {
			t.Errorf("%s: systemctl ran with %q, want %q", spec, args, want)
		}
	}
	fakeSSH(t, "printf %s "+quote(mark+"unit\nLoadState=loaded\n"))
	r := readReply(t, `{"host":"admin@nas1","unit":"ssh.service","properties":["UnitFileState"],"user":true}`, 1<<20)
	if want := "systemctl show --user --machine=admin@ ssh.service on admin@nas1 wrote "; r.Error == nil || !strings.HasPrefix(*r.Error, want) {
		t.Errorf("a short answer: replied %+v, want an error naming %q", r, want)
	}
}

// said is r's error or gap, for a message, or "" when it has neither.
func said(r wire.ProviderReply) string {
	switch {
	case r.Error != nil:
		return *r.Error
	case r.Gap != nil:
		return *r.Gap
	}
	return ""
}
