package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The two tool reads of OpenZFS (#374): zpool, status, runs zpool status
// -x, and zfs, {dataset, property}, runs zfs get -H -p <property>
// <dataset>. Each replies a JSON document the plugin makes of the tool's
// text, read with json, since the text says some things the tool means
// otherwise than as written: an empty answer with no pools available on
// stderr, a - for no value, and inherited from and a name in one column.
// /dev/zfs lets any user ask both (OpenZFS's udev rule makes it 0666), so
// each runs as the ssh user, whoever that is, and through sudo -n -u root
// under sudo: true, for a host that keeps /dev/zfs to root. The readers follow
// the printf calls of zpool_main.c, zfs_main.c and libzfs_util.c in
// OpenZFS 2.2.7 and 2.3.4, which agree on every line read here.

// zfsProperty is what zfs names: a dataset and one of its properties.
type zfsProperty struct {
	Dataset  string `json:"dataset"`
	Property string `json:"property"`
}

// zpoolStatus is the one value zpool takes: the plugin reads the pools
// zpool status -x says are not healthy.
const zpoolStatus = "status"

// zfsComponent is a name between the slashes of a dataset that the
// plugin hands zfs: ZFS's own characters for a component (valid_char in
// zfs_namecheck.c) less the colon and the space, which ZFS takes and
// sudoers reads as syntax or a word's end in a command's arguments, so
// the sudoers line of a gap would grant another command; errata.lock
// refuses both too. % is ZFS's for a temporary clone alone.
var zfsComponent = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// zfsPropertyName is a property's name the plugin hands zfs: a native
// property, lower case letters, digits and _, starting with a letter. A
// user property holds a colon, and userquota@ and written@ an @ and a
// name of the host's, none of which this key reads.
var zfsPropertyName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// The bounds of ZFS's names (zfs_namecheck.c): a dataset's name is
// shorter than ZFS_MAX_DATASET_NAME_LEN, 256, and a pool's shorter than
// that less 2 and twice $ORIGIN's 7 bytes.
const (
	maxDatasetName = 255
	maxPoolName    = 239
	maxPropertyLen = 255
)

// zfsReserved are the pool names pool_namecheck refuses, which no pool
// has.
var zfsReserved = []string{"mirror", "raidz", "draid"}

// parseZfs reads raw, the object's zfs, strictly, as parseTable reads
// nftables: a dataset by ZFS's grammar and a property's name, both
// required. No zfs is no dataset.
func parseZfs(raw json.RawMessage) (zfsProperty, error) {
	if raw == nil {
		return zfsProperty{}, nil
	}
	var z zfsProperty
	if err := wire.DecodeSpec(raw, &z); err != nil {
		return zfsProperty{}, fmt.Errorf("zfs names a property as {dataset: rpool/ROOT/debian, property: readonly}: %w", err)
	}
	if err := checkDataset(z.Dataset); err != nil {
		return zfsProperty{}, err
	}
	if len(z.Property) > maxPropertyLen || !zfsPropertyName.MatchString(z.Property) || z.Property == "all" {
		return zfsProperty{}, fmt.Errorf("zfs property %q is no native property's name: lower case letters, digits and _, starting with a letter, and one property, not all; a user property, which holds a colon, is not read", z.Property)
	}
	return z, nil
}

// checkDataset refuses d unless it names a file system or a volume as
// ZFS's grammar has it: a pool's name, which starts with a letter and is
// none of ZFS's reserved words, then any components after a /, none
// empty, . or .., each of zfsComponent's characters. A snapshot's @ and a
// bookmark's # are refused with the rest.
func checkDataset(d string) error {
	if strings.ContainsAny(d, ": %") {
		return fmt.Errorf("zfs dataset %q holds a colon, a space or %%, which ZFS takes in a name and the plugin does not: sudoers and errata.lock read the first two as syntax in a command's arguments", d)
	}
	if err := checkPool(d); err != nil {
		return err
	}
	for _, c := range strings.Split(d, "/") {
		if c == "." || c == ".." || !zfsComponent.MatchString(c) {
			return fmt.Errorf("zfs dataset %q is no file system or volume: names of letters, digits and the characters _.- joined by /, none of them empty, . or .. as a name", d)
		}
	}
	return nil
}

// checkPool refuses d, a dataset's name, when it or the pool it opens
// with is longer than ZFS takes, or the pool starts with no letter or is
// one of ZFS's reserved words.
func checkPool(d string) error {
	pool, _, _ := strings.Cut(d, "/")
	switch {
	case len(d) > maxDatasetName || len(pool) > maxPoolName:
		return fmt.Errorf("zfs dataset %q is longer than ZFS takes: %d bytes, and %d for the pool", d, maxDatasetName, maxPoolName)
	case pool == "" || !isLetter(pool[0]) || slices.Contains(zfsReserved, pool):
		return fmt.Errorf("zfs dataset %q names no pool: a pool's name starts with a letter and is none of %s", d, strings.Join(zfsReserved, ", "))
	}
	return nil
}

// isLetter reports whether b is an ASCII letter.
func isLetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// zfsPath is the path the reply of zfs goes under, with a / before it as
// Spec's path keeps it: the dataset, then the property. No two reads
// share one, since each ends in its property's name.
func zfsPath(z zfsProperty) string {
	return "/zfs/" + z.Dataset + "/" + z.Property + ".json"
}

// zfsModule is zfs: a dataset's property, {dataset, property}, read
// strictly (parseZfs) into zfs.
var zfsModule = module{
	key: "zfs", takes: "a property as {dataset: rpool/ROOT/debian, property: readonly}",
	set:       func(s Spec) bool { return s.Zfs != nil },
	modifiers: noModifiers,
	parse: func(s *Spec) (err error) {
		s.zfs, err = parseZfs(s.Zfs)
		return err
	},
	path:     func(s Spec) (string, error) { return zfsPath(s.zfs), nil },
	kind:     always(kindTool),
	tool:     func(s Spec) tool { return zfsTool(s.zfs) },
	sudo:     sudoOrSelf,
	document: func(s Spec) document { return document{"zfs " + s.zfs.Dataset + " " + s.zfs.Property, "value"} },
	exists:   thereAlways,
}

// zpoolModule is zpool: status, the pools zpool status -x reports.
var zpoolModule = oneValueTool(oneValueRead{
	value: zpoolStatus, field: func(s Spec) string { return s.Zpool },
	tool: zpoolTool(), path: "/zpool/status.json", what: "the pools zpool status -x reports", sudo: sudoOrSelf,
	document: func(s Spec) document { return document{"zpool " + s.Zpool, "'unhealthy[*].name'"} },
	exists:   zpoolExists,
})

// zpoolExists refuses exists over zpool, which always replies a document.
func zpoolExists(Spec) error {
	return fmt.Errorf("zpool always replies a document of what %s writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: 'unhealthy[*].name'}", zpoolTool().line())
}

// zfsTool is the tool read of z. It passes no -o: errata.lock refuses a
// comma in a command and sudoers reads one as syntax, and name, property,
// value and source are zfs get's default columns in OpenZFS 2.2 and 2.3.
func zfsTool(z zfsProperty) tool {
	return tool{
		key:     "zfs",
		argv:    []string{"zfs", "get", "-H", "-p", z.Property, z.Dataset},
		check:   alone(run.zfsReply),
		missing: func(stderr string) bool { return zfsMissing(stderr, z.Dataset) },
	}
}

// zpoolTool is the tool read of zpool: status.
func zpoolTool() tool {
	return tool{key: "zpool", argv: []string{"zpool", "status", "-x"}, check: alone(run.zpoolReply)}
}

// zfsMissing reports whether zfs get's stderr says the dataset is not
// there: libzfs writes cannot open, the name, and dataset does not exist,
// for a pool that is not there too.
func zfsMissing(stderr, dataset string) bool {
	want := "cannot open '" + dataset + "': dataset does not exist"
	for line := range strings.Lines(stderr) {
		if strings.TrimSuffix(line, "\n") == want {
			return true
		}
	}
	return false
}

// zfsValue is the reply of zfs: the dataset, the property, its value as
// zfs get -p writes it, empty where the property has no value, and where
// the value comes from: local, default, inherited, temporary, received,
// or none for a property no one sets, with the dataset an inherited value
// comes from.
type zfsValue struct {
	Name          string `json:"name"`
	Property      string `json:"property"`
	Value         string `json:"value"`
	Source        string `json:"source"`
	InheritedFrom string `json:"inherited_from"`
}

// zfsSources are the words zfs get writes in its source column but for
// inherited from (zprop_print_one_property), each as the reply names it.
var zfsSources = map[string]string{"-": "none", "default": "default", "local": "local", "temporary": "temporary", "received": "received"}

// inheritedFrom opens the source of an inherited value, before the name
// of the dataset it comes from.
const inheritedFrom = "inherited from "

// maxZfsSource is the longest source column zfs get writes: it prints
// inherited from and the name into a buffer of 128 bytes, so a longer
// one is cut, and a name cut short could name another dataset.
const maxZfsSource = 127

// zfsReply is the reply of zfs get -H -p: one line of the dataset asked
// for, the property asked for, its value and its source, joined by tabs,
// as a JSON document. zfs writes - in the value and the source alike for
// a property that has no value there, such as origin on a file system
// that is no clone, and the reply gives that as an empty value whose
// source is none, never as the value -. Anything else is an error: no
// line, as where zfs writes No such property on stderr and exits 0, more
// than one, an empty value, which the reply's empty value for none would
// hide, another dataset or property, as for an alias such as compress,
// which zfs writes as compression, or a source it does not write.
func (r run) zfsReply(data []byte) ([]byte, error) {
	z := r.spec.zfs
	f, err := zfsFields(data)
	if err != nil {
		return nil, err
	}
	if f[0] != z.Dataset || f[1] != z.Property {
		return nil, fmt.Errorf("the property %s of %s, where the one asked for is %s of %s; name the property as zfs writes it", f[1], f[0], z.Property, z.Dataset)
	}
	v := zfsValue{Name: f[0], Property: f[1], Value: f[2]}
	if err := v.source(f[3], z.Dataset); err != nil {
		return nil, err
	}
	if f[2] == "-" && f[3] == "-" {
		v.Value = ""
	}
	return json.Marshal(v)
}

// zfsFields are the four fields of data, the one line zfs get -H writes
// for a property: the dataset, the property, the value, never empty, and
// the source.
func zfsFields(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing, where it writes one line for the property")
	}
	line, ok := strings.CutSuffix(string(data), "\n")
	if !ok || strings.Contains(line, "\n") {
		return nil, fmt.Errorf("%q, which is not one line of the property", data)
	}
	f := strings.Split(line, "\t")
	if len(f) != 4 {
		return nil, fmt.Errorf("%q, which is not 4 fields joined by tabs", line)
	}
	if f[2] == "" {
		return nil, errors.New("an empty value, where zfs get writes - for none")
	}
	return f, nil
}

// source sets v's source and the dataset it inherits from by col, the
// source column zfs wrote for dataset, and refuses one zfs does not
// write: an inherited value names a dataset above dataset, and a column
// that zfs may have cut short is refused, since the name in it may be
// another dataset's.
func (v *zfsValue) source(col, dataset string) error {
	if s, ok := zfsSources[col]; ok {
		v.Source = s
		return nil
	}
	from, ok := strings.CutPrefix(col, inheritedFrom)
	switch {
	case !ok:
		return fmt.Errorf("the source %q, which zfs get does not write", col)
	case len(col) >= maxZfsSource:
		return fmt.Errorf("the source %q, which zfs get cuts at %d bytes, so the dataset it names may be another", col, maxZfsSource)
	case !strings.HasPrefix(dataset, from+"/"):
		return fmt.Errorf("the source %q, which names no dataset above %s", col, dataset)
	}
	v.Source = "inherited"
	v.InheritedFrom = from
	return nil
}

// pool is a pool zpool status -x reports, by its name and the state it
// writes: ONLINE among them, for a pool with errors or a device that
// needs attention while the pool still runs.
type pool struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// poolStates are the states zpool status writes of a pool
// (zpool_get_state_str and zpool_state_to_name in libzfs_pool.c).
var poolStates = []string{"ONLINE", "DEGRADED", "FAULTED", "OFFLINE", "REMOVED", "UNAVAIL", "SPLIT", "SUSPENDED", "UNKNOWN"}

// The answers of zpool status -x that report no pool: every pool healthy,
// on stdout, and none imported, which it writes on stderr with nothing on
// stdout and a status of 0 (zpool_do_status).
const (
	allPoolsHealthy  = "all pools are healthy\n"
	noPoolsAvailable = "no pools available\n"
)

// The lines that open a pool's report in zpool status, before its name
// and its state.
const (
	poolLine  = "  pool: "
	stateLine = " state: "
)

// zpoolReply is the reply of zpool status -x as a JSON document:
// imported, false where zpool says no pools are available and true
// otherwise, and unhealthy, each pool it reports, which is every pool
// that is not healthy. No pools is a value of its own, never read as all
// healthy: a host whose pool failed to import has none. An empty answer
// without that line on stderr (noPools), a pool's report that does not open on its
// name and a state zpool writes, and any line before the first, are
// errors, so a rule never reads an answer it does not know as no pool
// unhealthy.
func (r run) zpoolReply(data []byte) ([]byte, error) {
	doc := struct {
		Imported  bool   `json:"imported"`
		Unhealthy []pool `json:"unhealthy"`
	}{true, []pool{}}
	switch {
	case len(data) == 0 && noPools(r.stderr):
		doc.Imported = false
	case len(data) == 0:
		return nil, errors.New("nothing, where it writes all pools are healthy, or no pools available on stderr")
	case string(data) != allPoolsHealthy:
		pools, err := unhealthyPools(data)
		if err != nil {
			return nil, err
		}
		doc.Unhealthy = pools
	}
	return json.Marshal(doc)
}

// noPools reports whether stderr holds zpool's line that no pool is
// imported, as a line of its own: stderr is ssh's, so a Banner sshd sends
// or a word the login's rc writes may come before it, and a host whose
// pool failed to import must read as none imported, not as unknown.
func noPools(stderr string) bool {
	for line := range strings.Lines(stderr) {
		if line == noPoolsAvailable {
			return true
		}
	}
	return false
}

// unhealthyPools reads the pools of zpool status -x's report, data, each
// opening on its name and its state, a blank line before every one but
// the first.
func unhealthyPools(data []byte) ([]pool, error) {
	text, ok := strings.CutSuffix(string(data), "\n")
	if !ok {
		return nil, errors.New("a last line with no line break")
	}
	lines := strings.Split(text, "\n")
	var pools []pool
	for i, line := range lines {
		name, opens := strings.CutPrefix(line, poolLine)
		switch {
		case i == 0 && !opens:
			return nil, fmt.Errorf("%q, where a pool's report opens with pool: and its name", line)
		case !opens:
			continue
		case i > 0 && lines[i-1] != "":
			return nil, fmt.Errorf("the pool %s with no blank line before it", name)
		}
		p, err := poolState(name, lines[i+1:])
		if err != nil {
			return nil, err
		}
		pools = append(pools, p)
	}
	return pools, nil
}

// poolState is the pool name, whose report's lines after its name are
// rest, with the state the first of them names.
func poolState(name string, rest []string) (pool, error) {
	if name == "" {
		return pool{}, errors.New("a pool's report with no name")
	}
	if len(rest) == 0 {
		return pool{}, fmt.Errorf("the pool %s with no state", name)
	}
	state, ok := strings.CutPrefix(rest[0], stateLine)
	if !ok || !slices.Contains(poolStates, state) {
		return pool{}, fmt.Errorf("the pool %s with %q, where its state follows, one of %s", name, rest[0], strings.Join(poolStates, ", "))
	}
	return pool{Name: name, State: state}, nil
}
