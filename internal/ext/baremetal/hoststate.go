package baremetal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The tool reads of #375 each run one fixed command as tool.go's do:
// ethtool, ethtool -k <iface>; journal, journalctl --list-boots -o json;
// needrestart, needrestart -b; systemd, systemctl show, the manager's own
// properties. journalctl and needrestart need root: as another user,
// journalctl lists the boots of the journal files that user may read,
// and needrestart -b scans that user's processes alone and writes its
// NEEDRESTART-VER line and nothing more, exit 0 (measured, needrestart 3.6
// and 3.11), which a rule would read as no service to restart. ethtool -k
// and systemctl show run as the ssh user, who needs no root for either,
// so they take no sudo. A unit with user: true is read by unit.go, from
// the ssh user's own manager.

// hostKey is a tool read of this file whose object is one fixed value:
// its key, the value, the field of Spec that holds it, its command, what
// reads the command's answer (check), the reply's path, whether the ssh
// user runs it as itself (noRoot), the reader a refusal of exists names,
// and what the value reads, for a refusal of another value.
type hostKey struct {
	key, value string
	field      func(Spec) string
	argv       []string
	check      func(r run, data []byte) ([]byte, error)
	path       string
	noRoot     bool
	reader     string
	what       string
}

// hostKeys are the keys of this file that take one fixed value, by key.
var hostKeys = []hostKey{
	{
		key: "journal", value: "boots", field: func(s Spec) string { return s.Journal },
		argv: []string{"journalctl", "--list-boots", "-o", "json"}, check: run.journalReply, path: "/journal/boots.json",
		reader: "json, such as json: {path: '[*].boot_id'}", what: "the boots the journal holds, as journalctl --list-boots lists them",
	},
	{
		key: "needrestart", value: "services", field: func(s Spec) string { return s.Needrestart },
		argv: []string{"needrestart", "-b"}, check: run.needrestartReply, path: "/needrestart/services",
		reader: "regex, such as regex: {pattern: '^NEEDRESTART-SVC: (.+)$'}", what: "the lines needrestart -b writes",
	},
	{
		key: "systemd", value: "manager", field: func(s Spec) string { return s.Systemd },
		argv: []string{"systemctl", "show"}, check: run.systemdReply, path: "/systemd/manager", noRoot: true,
		reader: "regex, such as regex: {pattern: '^RuntimeWatchdogUSec=(.+)$'}", what: "the manager's properties, as systemctl show writes them with no unit",
	},
}

// hostKey is the key of hostKeys that s sets, if any.
func (s Spec) hostKey() (hostKey, bool) {
	for _, k := range hostKeys {
		if k.field(s) != "" {
			return k, true
		}
	}
	return hostKey{}, false
}

// isHostTool reports whether s names a tool read of this file.
func (s Spec) isHostTool() bool {
	_, ok := s.hostKey()
	return ok || s.Ethtool != nil
}

// hostToolPath checks the value of s's key of this file and returns the
// path its reply goes under, with a / before it, as Spec's path keeps it.
// An interface's name is checked by parseEthtool and holds no /.
func hostToolPath(s Spec) (string, error) {
	k, ok := s.hostKey()
	switch {
	case !ok:
		return "/ethtool/" + s.eth.Iface + "/features", nil
	case k.field(s) != k.value:
		return "", fmt.Errorf("%s %q is not %s, the one value %s takes: %s", k.key, k.field(s), k.value, k.key, k.what)
	}
	return k.path, nil
}

// hostTool is the tool read of this file s names.
func (s Spec) hostTool() tool {
	if k, ok := s.hostKey(); ok {
		return tool{key: k.key, argv: k.argv, check: alone(k.check), noRoot: k.noRoot}
	}
	return tool{key: "ethtool", argv: []string{"ethtool", "-k", s.eth.Iface}, check: alone(run.ethtoolReply), noRoot: true}
}

// hostToolReader is the reader a refusal of exists over s names.
func hostToolReader(s Spec) string {
	if k, ok := s.hostKey(); ok {
		return k.reader
	}
	return `regex, such as regex: {pattern: '^large-receive-offload: (\S+)'}, and ask whether an interface is there with stat: /sys/class/net/<iface>, type: link`
}

// parseHostState reads s's ethtool strictly into s.eth, and refuses user
// without a unit or with a user name the plugin would not hand systemctl
// (checkUnitUser), and sudo beside a command that runs as the ssh user.
func (s *Spec) parseHostState() error {
	e, err := parseEthtool(s.Ethtool)
	if err != nil {
		return err
	}
	s.eth = e
	switch {
	case s.User && s.Unit == "":
		return errors.New("user reads a unit from the ssh user's own systemd, and the object names no unit")
	case s.User:
		return checkUnitUser(*s)
	case s.Sudo && s.isHostTool() && s.hostTool().noRoot:
		return fmt.Errorf("%s runs as the ssh user, who needs no root for it, so %s takes no sudo", s.hostTool().line(), s.hostTool().key)
	}
	return nil
}

// ethtoolSpec is what ethtool names: an interface and the features of it
// the reply holds.
type ethtoolSpec struct {
	Iface    string   `json:"iface"`
	Features []string `json:"features"`
}

// maxIface is the longest interface name the kernel takes, IFNAMSIZ less
// its NUL.
const maxIface = 15

// featureName is a feature as ethtool -k writes it: the kernel's names,
// such as rx-gro-hw and tx-udp_tnl-segmentation, and ethtool's own for a
// group, such as generic-receive-offload. maxFeature is the longest,
// ETH_GSTRING_LEN less its NUL, and maxFeatures the most one object names.
var featureName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

const (
	maxFeature  = 31
	maxFeatures = 64
)

// parseEthtool reads raw, the object's ethtool, strictly, as the object
// itself is read: an interface's name and the features to read, both
// required. No ethtool is no interface.
func parseEthtool(raw json.RawMessage) (ethtoolSpec, error) {
	if raw == nil {
		return ethtoolSpec{}, nil
	}
	var e ethtoolSpec
	if err := wire.DecodeSpec(raw, &e); err != nil {
		return ethtoolSpec{}, fmt.Errorf("ethtool names an interface and its features as {iface: enp1s0, features: [large-receive-offload]}: %w", err)
	}
	if err := checkIface(e.Iface); err != nil {
		return ethtoolSpec{}, err
	}
	return e, checkFeatures(e.Features)
}

// checkIface refuses iface unless the kernel takes it as an interface's
// name (dev_valid_name): 1 to 15 bytes, not . or .., and no /, : or white
// space. The plugin refuses as well a control character, a byte past
// ASCII and a \, which the reply's path does not take (wire.CheckPath),
// and a leading -, so that no word it hands ethtool looks like an option.
func checkIface(iface string) error {
	switch {
	case iface == "" || len(iface) > maxIface || iface == "." || iface == "..":
		return fmt.Errorf("ethtool iface %q is no interface name the kernel takes: one that is not . or .. and holds 1 to %d bytes", iface, maxIface)
	case strings.ContainsFunc(iface, func(r rune) bool { return r <= ' ' || r > '~' || strings.ContainsRune(`/:\`, r) }):
		return fmt.Errorf("ethtool iface %q holds white space, /, : or a byte that is no printable ASCII, or \\: the kernel takes no white space, / or : in a name, and the plugin takes no \\ and no other byte", iface)
	case strings.HasPrefix(iface, "-"):
		return fmt.Errorf("ethtool iface %q starts with -, and the plugin hands ethtool no word that looks like an option", iface)
	}
	return nil
}

// checkFeatures refuses an object's features unless it names one to
// maxFeatures of them, each a featureName of at most maxFeature bytes,
// none twice.
func checkFeatures(features []string) error {
	if len(features) == 0 || len(features) > maxFeatures {
		return fmt.Errorf("ethtool features names from 1 to %d features of the interface to read, such as [large-receive-offload, rx-gro-hw]", maxFeatures)
	}
	seen := map[string]bool{}
	for _, f := range features {
		switch {
		case len(f) > maxFeature || !featureName.MatchString(f):
			return fmt.Errorf("ethtool feature %q is no feature name ethtool -k writes: lower case letters, digits, _ and -, at most %d bytes", f, maxFeature)
		case seen[f]:
			return fmt.Errorf("ethtool features names %s twice", f)
		}
		seen[f] = true
	}
	return nil
}

// unitUserName is a user name the plugin hands to --machine=<user>@: a
// letter or _, then letters, digits, ., _ and -, at most 31 bytes. It is
// systemd's strict rule for the names it creates (valid_user_group_name),
// with the . that systemctl takes besides (VALID_USER_RELAX), as in
// first.last; the word is quoted and follows --machine=, so no name it
// takes is an option or a uid.
var unitUserName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,30}$`)

// checkUnitUser refuses user: true unless host names the ssh user, and
// that user is a unitUserName. The read asks systemctl for that user's own
// manager by --machine=<user>@, so it reads no other user's units: as that
// user, systemctl connects to the user's own bus, and as any other it asks
// systemd-machined, which refuses it, or is not there (measured, systemd
// 257).
func checkUnitUser(s Spec) error {
	user := sshUser(s)
	switch {
	case user == "":
		return fmt.Errorf("user reads unit %s from the ssh user's own systemd, by systemctl --user --machine=<user>@, so host names that user, such as admin@%s", s.Unit, s.Host)
	case !unitUserName.MatchString(user):
		return fmt.Errorf("user reads unit %s from the systemd of %s, which is no user name the plugin takes: a letter or _, then letters, digits, ., _ and -, at most 31 bytes", s.Unit, user)
	}
	return nil
}

// unitScope are the words that ask systemctl for s's unit in the ssh
// user's own manager, with user: true, and none otherwise.
func unitScope(s Spec) []string {
	if !s.User {
		return nil
	}
	return []string{"--user", "--machine=" + sshUser(s) + "@"}
}

// showCommand is the systemctl command that shows s's unit, as messages
// name it.
func (s Spec) showCommand() string {
	return strings.Join(append([]string{"systemctl", "show"}, unitScope(s)...), " ")
}

// needrestartLine is a line needrestart -b writes: NEEDRESTART-, a word in
// capitals, a colon and a space, and a value, which may be empty, as
// NEEDRESTART-UCCUR's is where it finds no microcode (needrestart 3.6).
var needrestartLine = regexp.MustCompile(`^NEEDRESTART-[A-Z]+: .*$`)

// needrestartVer opens what needrestart -b writes, and needrestartPID
// opens a line it writes in user mode alone, for an outdated process of
// the user who runs it (needrestart 3.6 to 3.11).
const (
	needrestartVer = "NEEDRESTART-VER: "
	needrestartPID = "NEEDRESTART-PID: "
)

// needrestartReply is the reply of needrestart -b: what it wrote, once its
// first line is NEEDRESTART-VER and every line is a NEEDRESTART- line,
// ending in a line break. A NEEDRESTART-PID line is refused: needrestart
// writes one only in user mode, which lists no service. A run as root in
// a container writes NEEDRESTART-VER alone where nothing needs a restart,
// since needrestart skips its kernel and microcode checks there, so that
// answer is taken. Anything else is an error, an empty answer above all.
func (r run) needrestartReply(data []byte) ([]byte, error) {
	switch {
	case !bytes.HasPrefix(data, []byte(needrestartVer)):
		return nil, fmt.Errorf("no first line %s<version>, which needrestart -b writes first", needrestartVer)
	case bytes.Contains(data, []byte("\n"+needrestartPID)):
		return nil, fmt.Errorf("a line %s, which needrestart writes only in user mode, where it lists no service", strings.TrimSpace(needrestartPID))
	}
	return data, everyLine(data, needrestartLine.MatchString, "a NEEDRESTART- line")
}

// managerLine is a line of systemctl show: a property and =.
var managerLine = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)=`)

// systemdReply is the reply of systemctl show with no unit: what it wrote,
// once every line is a property, = and its value, ending in a line break,
// no property is written twice, and Version, which the manager always
// has, is among them. An empty answer is an error, never no properties.
func (r run) systemdReply(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing, where it writes every property of the manager")
	}
	seen := map[string]bool{}
	err := everyLine(data, func(line string) bool {
		m := managerLine.FindStringSubmatch(line)
		ok := m != nil && !seen[m[1]]
		if ok {
			seen[m[1]] = true
		}
		return ok
	}, "a property and its value, each property once")
	switch {
	case err != nil:
		return nil, err
	case !seen["Version"]:
		return nil, errors.New("no Version, which systemctl show writes for the manager")
	}
	return data, nil
}

// boot is one boot as journalctl --list-boots -o json writes it (systemd
// 252 to 257). Each member is required; a pointer tells one left out, or
// null, from 0.
type boot struct {
	Index      *int64  `json:"index"`
	BootID     string  `json:"boot_id"`
	FirstEntry *uint64 `json:"first_entry"`
	LastEntry  *uint64 `json:"last_entry"`
}

// bootID is a boot ID as journalctl writes it, 128 bits in lower case hex.
var bootID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// journalReply is the reply of journalctl --list-boots -o json: what it
// wrote, once it is one JSON array of boots, each with its index, boot ID
// and first and last entry, numbered as journalctl numbers them, the last
// 0 and each one more than the one before, and no boot ID twice. A journal
// holds at least the boot it was written in, so no boot is an error: so is
// nothing at all, which journalctl 252 writes, with status 0, where it
// finds no journal file (measured, 252.39). journalctl before 251 writes
// its table for -o json, which is no JSON and an error too.
func (r run) journalReply(data []byte) ([]byte, error) {
	var boots []boot
	d := json.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(&boots); err != nil {
		return nil, fmt.Errorf("no JSON list of boots: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	if len(boots) == 0 {
		return nil, errors.New("no boot, where the journal holds at least the one it was written in")
	}
	seen := map[string]bool{}
	for i, b := range boots {
		if err := checkBoot(b, int64(i-len(boots)+1), seen); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// checkBoot refuses b, the boot journalctl numbers index, unless it has
// every member, its index is index, and its boot ID is one seen holds
// not.
func checkBoot(b boot, index int64, seen map[string]bool) error {
	switch {
	case b.Index == nil || b.FirstEntry == nil || b.LastEntry == nil || !bootID.MatchString(b.BootID):
		return fmt.Errorf("a boot without its index, its boot ID of 32 hex digits, its first entry or its last: %+v", b)
	case *b.Index != index:
		return fmt.Errorf("the boot %s at index %d, where journalctl numbers it %d", b.BootID, *b.Index, index)
	case seen[b.BootID]:
		return fmt.Errorf("the boot %s twice", b.BootID)
	}
	seen[b.BootID] = true
	return nil
}

// ethtoolLine is a line of ethtool -k after its first: a feature, indented
// by a tab under the group it belongs to, a colon, its state, on or off,
// and after it [fixed] where the driver does not let it change, or
// [requested on] or [requested off] where the state asked for is not the
// state it has (ethtool 6.1 to 6.14). The state is what the interface
// does now.
var ethtoolLine = regexp.MustCompile(`^\t?([a-z0-9][a-z0-9_-]*): (?:on|off)(?: \[fixed\]| \[requested (?:on|off)\])?$`)

// ethtoolReply is the reply of ethtool -k: the line of each feature the
// object names, in the object's order, without the tab before it, once
// the first line is Features for <iface>: and every other line is a
// feature and its state, none twice, ending in a line break. A feature
// ethtool does not list is an error, since a reader would find no value
// for it, which allow_empty could pass.
func (r run) ethtoolReply(data []byte) ([]byte, error) {
	head := "Features for " + r.spec.eth.Iface + ":\n"
	body, ok := bytes.CutPrefix(data, []byte(head))
	if !ok {
		return nil, fmt.Errorf("no first line %q", strings.TrimSuffix(head, "\n"))
	}
	lines, err := featureLines(body)
	if err != nil {
		return nil, err
	}
	var reply []byte
	for _, f := range r.spec.eth.Features {
		if lines[f] == "" {
			return nil, fmt.Errorf("no feature %s, which the interface's driver does not have under that name", f)
		}
		reply = append(reply, lines[f]...)
	}
	return reply, nil
}

// featureLines reads the lines of ethtool -k after its first into the
// line of each feature, without its tab.
func featureLines(body []byte) (map[string]string, error) {
	lines := map[string]string{}
	for line := range strings.Lines(string(body)) {
		m := ethtoolLine.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		switch {
		case !strings.HasSuffix(line, "\n"):
			return nil, errors.New("a last line with no line break")
		case m == nil:
			return nil, fmt.Errorf("%q, which is not a feature and its state", strings.TrimSuffix(line, "\n"))
		case lines[m[1]] != "":
			return nil, fmt.Errorf("the feature %s twice", m[1])
		}
		lines[m[1]] = strings.TrimPrefix(line, "\t")
	}
	return lines, nil
}
