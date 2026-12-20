package baremetal

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// unitModule is unit: a systemd unit whose properties systemctl show
// writes, from the system's manager, or with user from the ssh user's own
// (checkUnitUser).
var unitModule = module{
	key: "unit", takes: "a systemd unit with its properties",
	set: func(s Spec) bool { return s.Unit != "" },
	modifiers: []modifier{
		{"properties", func(s Spec) bool { return s.Properties != nil }, "names what to read of a unit"},
		{"user", func(s Spec) bool { return s.User }, "reads a unit from the ssh user's own systemd"},
	},
	parse: func(s *Spec) error {
		if s.User {
			return checkUnitUser(*s)
		}
		return nil
	},
	path:     func(s Spec) (string, error) { return unitPath(s.Unit, s.Properties) },
	kind:     always(kindUnit),
	tool:     noTool,
	sudo:     sudoNever,
	document: noDocument,
	exists:   thereAlways,
}

// unitName is a unit name systemd accepts (unit_name_is_valid, systemd
// 252 to 257): a prefix of letters, digits and :_.@-, not starting with
// @, then a . and one of the unit types. systemd takes a \ anywhere in the
// prefix; the plugin takes one only in systemd-escape's \xHH, since fish
// reads \\ inside single quotes as one \, and a \ before the closing quote
// as an escaped quote, so any other \ would reach systemctl as another
// name. A name systemd would not accept, systemctl does not refuse: it
// mangles it into another, such as nas1 into nas1.service, so the plugin
// refuses it rather than read a unit the object did not name.
var unitName = regexp.MustCompile(`^(?:[A-Za-z0-9:_.-]|\\x[0-9A-Fa-f]{2})(?:[A-Za-z0-9:_.@-]|\\x[0-9A-Fa-f]{2})*\.(?:service|socket|target|device|mount|automount|swap|timer|path|slice|scope)$`)

// maxUnit is the longest unit name systemd accepts, UNIT_NAME_MAX less its
// NUL.
const maxUnit = 255

// propertyName is a property as systemctl show writes it, a D-Bus member
// name such as ActiveState. A , would split the list systemctl reads.
var propertyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// maxProperties is the most properties one object names, and maxProperty
// the longest name, D-Bus's bound on a member name.
const (
	maxProperties = 64
	maxProperty   = 255
)

// The properties every unit read asks for besides the object's, to tell a
// unit that is not there: systemctl reports one as not-found and inactive,
// and a unit whose file is gone while it runs as not-found and active. For
// a slice, FragmentPath too (gone). The reply holds them only when the
// object names them.
const (
	loadState    = "LoadState"
	activeState  = "ActiveState"
	fragmentPath = "FragmentPath"
)

// A device and a slice are the types systemd loads for any name, with or
// without a unit file: it reports dev-nonexist.device and nope-x.slice
// loaded and inactive (systemd 252 and 257), where a mount, a service or
// any other type is not-found. A drop-in does not tell either from such a
// name, since systemd applies one to names with nothing behind them: a
// prefix drop-in (Debian's user-.slice.d/10-defaults.conf for every
// user-<uid>.slice), a type drop-in (slice.d/, device.d/), and the fstab
// generator's <device>.device.d/50-device-timeout.conf for a disk that is
// not plugged in.
const (
	deviceType = ".device"
	sliceType  = ".slice"
)

// execCommands are the properties systemctl show writes a line for each
// command of, as { path=... ; argv[]=... ; ... }: the lists of commands of
// a service, a socket, a mount and a swap (systemd 252 to 257). The other
// properties named Exec, such as ExecMainPID, hold one plain value.
var execCommands = []string{
	"ExecCondition", "ExecStartPre", "ExecStart", "ExecStartPost", "ExecReload",
	"ExecStopPre", "ExecStop", "ExecStopPost",
	"ExecConditionEx", "ExecStartPreEx", "ExecStartEx", "ExecStartPostEx", "ExecReloadEx",
	"ExecStopEx", "ExecStopPostEx",
	"ExecMount", "ExecUnmount", "ExecRemount", "ExecActivate", "ExecDeactivate",
}

// unitPath checks unit and properties and returns the path a unit's reply
// goes under, systemctl/<unit>/show. A reply's path holds no \ (wire.CheckPath),
// so a \ of the unit is written %5C, which no unit name holds. The name
// show, rather than the unit's, keeps ini from choosing its systemd
// dialect, which reads a unit file and not systemctl's lines.
func unitPath(unit string, properties []string) (string, error) {
	switch {
	case len(unit) > maxUnit:
		return "", fmt.Errorf("unit %q is longer than the %d bytes systemd takes", unit, maxUnit)
	case !unitName.MatchString(unit):
		return "", fmt.Errorf("unit %q is no unit name systemd takes: letters, digits and :_.@-, with \\ only as \\xHH, not starting with @, then a type such as .service, .mount or .timer", unit)
	case unit[strings.LastIndexByte(unit, '.')-1] == '@':
		return "", fmt.Errorf("unit %q is a template, which systemd does not load: name an instance of it, such as getty@tty1.service", unit)
	}
	if err := checkProperties(properties); err != nil {
		return "", err
	}
	return "systemctl/" + strings.ReplaceAll(unit, `\`, "%5C") + "/show", nil
}

// checkProperties refuses an object's properties unless it names one to
// maxProperties of them, each a propertyName.
func checkProperties(properties []string) error {
	if len(properties) == 0 || len(properties) > maxProperties {
		return fmt.Errorf("properties names from 1 to %d properties of the unit to read, such as [ActiveState, ExecStart]", maxProperties)
	}
	for _, p := range properties {
		if len(p) > maxProperty || !propertyName.MatchString(p) {
			return fmt.Errorf("property %q is no property name: a letter, then letters, digits and _", p)
		}
	}
	return nil
}

// unitScript is the program the plugin runs on a host for a unit, by sh,
// with the unit as $1, the properties, joined by commas, as $2, and after
// them the words that ask for the ssh user's own manager (unitScope). It
// writes a mark first, as script does: unit before systemctl's lines, or
// nosystemctl when the host has none. -- ends systemctl's options, since
// a unit such as -.mount starts with -. It holds no single quote and no
// backslash, for script's reason.
const unitScript = `u=$1; p=$2; shift 2; command -v systemctl >/dev/null 2>&1 || { echo errata-baremetal:nosystemctl; exit 0; }; ` +
	`echo errata-baremetal:unit; exec systemctl show "$@" --no-pager --property="$p" -- "$u"`

// unitCommand is the command ssh sends the host to show unit's properties,
// with those asked besides (asked), in the manager scope names, every word
// quoted.
func unitCommand(unit string, properties, scope []string) string {
	words := []string{"sh", "-c", quote(unitScript), "sh", quote(unit), quote(strings.Join(asked(unit, properties), ","))}
	for _, w := range scope {
		words = append(words, quote(w))
	}
	return strings.Join(words, " ")
}

// asked is what a read of unit asks systemctl for: LoadState and
// ActiveState, for a slice FragmentPath, then the object's properties,
// none twice.
func asked(unit string, properties []string) []string {
	a := []string{loadState, activeState}
	if strings.HasSuffix(unit, sliceType) {
		a = append(a, fragmentPath)
	}
	for _, p := range properties {
		if !slices.Contains(a, p) {
			a = append(a, p)
		}
	}
	return a
}

// unitAnswer is the reply of a unit read that exited 0: no file for a unit
// that is not there (gone), else the lines of the properties the object
// names, as systemctl wrote them, as one file under name, once each is
// among them. systemctl writes nothing for a property the unit does not
// have, such as a misspelled one or ExecStart of a mount, and a reader
// would then find no value, which allow_empty could pass: so a property
// left out is an error. The properties asked besides are read here and
// left out of the reply.
func (r run) unitAnswer(name string) ([]wire.File, string, error) {
	data, ok := bytes.CutPrefix(r.out, []byte(mark+"unit\n"))
	switch {
	case string(r.out) == mark+"nosystemctl\n":
		return nil, "", fmt.Errorf("%s has no systemctl, so no unit %s to read", r.spec.Host, r.spec.Unit)
	case !ok:
		return nil, "", r.unmarked()
	}
	props, named, err := showLines(data, r.spec.Unit, r.spec.Properties)
	if err != nil {
		return nil, "", fmt.Errorf("%s %s on %s wrote %w", r.spec.showCommand(), r.spec.Unit, r.spec.Host, err)
	}
	if gone(r.spec.Unit, props) {
		return []wire.File{}, "", nil
	}
	for _, p := range r.spec.Properties {
		if props[p] == nil {
			return nil, "", fmt.Errorf("%s %s on %s wrote no %s: the unit has no such property, or it is an Exec list with no command, which systemctl leaves out", r.spec.showCommand(), r.spec.Unit, r.spec.Host, p)
		}
	}
	return []wire.File{{Path: name, Data: named}}, "", nil
}

// gone reports whether props, systemctl's answer for unit, say nothing is
// there. A unit that is not inactive is there. Else a device is not, since
// systemd reports one active, or activating, only while udev or the mount
// or swap table shows it, and a device unit file or drop-in configures the
// unit but plugs in no device; a slice is not without a unit file, since an
// existing slice with none, such as -.slice or system.slice, is active; and
// any other unit is not when not-found, systemctl's own test.
func gone(unit string, props map[string][]string) bool {
	switch {
	case props[activeState][0] != "inactive":
		return false
	case strings.HasSuffix(unit, deviceType):
		return true
	case strings.HasSuffix(unit, sliceType):
		return props[fragmentPath][0] == ""
	}
	return props[loadState][0] == "not-found"
}

// showLines reads systemctl show's lines of one unit, each a property
// asked for unit and named, = and its value, ending in a line break, into
// the values of each property, and returns as well the lines of the
// properties in named, in systemctl's order. Anything else is refused: a
// blank line, as before a second unit; a property not asked, which
// systemctl with --property does not write; an Exec command that is not
// one { ... } line, as when a command's argument holds a line break, which
// systemctl writes raw and which would else start a line of its own; a
// property other than an Exec list written twice; a property asked besides
// the object's not written.
func showLines(data []byte, unit string, named []string) (map[string][]string, []byte, error) {
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return nil, nil, errors.New("a last line with no line break")
	}
	all := asked(unit, named)
	props := map[string][]string{}
	var kept []byte
	for line := range strings.Lines(string(data)) {
		key, value, err := showLine(line, all)
		switch {
		case err != nil:
			return nil, nil, err
		case props[key] != nil && !slices.Contains(execCommands, key):
			return nil, nil, fmt.Errorf("%s twice, where only an Exec list has a line for each command", key)
		}
		props[key] = append(props[key], value)
		if slices.Contains(named, key) {
			kept = append(kept, line...)
		}
	}
	if err := besides(props, unit); err != nil {
		return nil, nil, err
	}
	return props, kept, nil
}

// besides refuses props, systemctl's answer for unit, when it lacks a
// property the plugin asks besides the object's, which gone reads.
func besides(props map[string][]string, unit string) error {
	for _, p := range asked(unit, nil) {
		if props[p] == nil {
			return fmt.Errorf("no %s, which the plugin asks for to tell whether the unit is there", p)
		}
	}
	return nil
}

// showLine is line's property and value, once the property is among asked
// and, for an Exec command, the value is one command in { path=... }.
func showLine(line string, asked []string) (string, string, error) {
	key, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
	switch {
	case !ok || !propertyName.MatchString(key):
		return "", "", fmt.Errorf("a line that is no property=value: %q", line)
	case !slices.Contains(asked, key):
		return "", "", fmt.Errorf("a line of %s, which was not asked for, such as the second line of a command whose argument holds a line break: %q", key, line)
	case slices.Contains(execCommands, key) && (!strings.HasPrefix(value, "{ path=") || !strings.HasSuffix(value, " }")):
		return "", "", fmt.Errorf("a line of %s that is not one command in { path=... }, as when the command's argument holds a line break: %q", key, line)
	}
	return key, value, nil
}
