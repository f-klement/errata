package rustframework

import (
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// kind is how Trunk's model reads a setting (trunk 0.22.3,
// src/config/models and src/config/types).
type kind uint8

const (
	kindBool     kind = iota
	kindPort          // u16
	kindString        // String, PathBuf or BaseUrl
	kindEnum          // a unit enum, by its snake_case names
	kindIP            // IpAddr
	kindURI           // http's Uri
	kindSemver        // semver's VersionReq
	kindFeatures      // build.features: a string, or a list of strings
	kindTable         // a struct
	kindList          // a Vec of item
	kindMap           // a HashMap of strings to item
)

// setting is one setting of Trunk's model and how serde reads it.
type setting struct {
	kind kind
	// optional is an Option, which a null leaves unset.
	optional bool
	// required has no serde default, so a table without it is refused.
	required bool
	// flat is read through serde's flatten buffer (Configuration's
	// core and Hook's overrides), which types a YAML scalar before it
	// reads it, as JSON does.
	flat  bool
	alias string
	names []string // an enum's
	item  *setting // a list's or a map's
	table model    // a table's, or each table's of a list
}

// model is the settings of one table of the model, by name.
type model map[string]setting

var (
	sBool    = setting{kind: kindBool}
	sOptBool = setting{kind: kindBool, optional: true}
	sString  = setting{kind: kindString}
	sOptStr  = setting{kind: kindString, optional: true}
	sReqStr  = setting{kind: kindString, required: true}
	sStrings = setting{kind: kindList, item: &sString}
	sStrMap  = setting{kind: kindMap, item: &sString}
)

func enum(optional bool, names ...string) setting {
	return setting{kind: kindEnum, optional: optional, names: names}
}

func tableOf(f model) setting { return setting{kind: kindTable, table: f} }

func tablesOf(f model) setting {
	return setting{kind: kindList, item: &setting{kind: kindTable, table: f}}
}

// hookOverride is the table a hook's windows, macos or linux sets.
var hookOverride = setting{kind: kindTable, optional: true, flat: true, table: model{
	"command": sReqStr, "command_arguments": sStrings,
}}

// trunkModel is Trunk 0.22.3's Configuration, field for field: the
// settings it reads, each with its type, and the aliases it declares.
var trunkModel = model{
	"trunk_version": {kind: kindSemver, flat: true, alias: "trunk-version"},
	"dist":          {kind: kindString, optional: true, flat: true},
	"build": tableOf(model{
		"target": sString, "html_output": sString, "release": sBool, "cargo_profile": sOptStr,
		"dist": sString, "offline": sBool, "frozen": sBool, "locked": sBool, "public_url": sString,
		"public_url_no_trailing_slash_fix": sBool, "no_default_features": sBool, "all_features": sBool,
		"features": {kind: kindFeatures}, "filehash": sBool, "example": sOptStr, "pattern_script": sOptStr,
		"inject_scripts": sBool, "pattern_preload": sOptStr, "pattern_params": sStrMap,
		"root_certificate": sOptStr, "accept_invalid_certs": sBool,
		"minify": enum(false, "never", "on_release", "always"), "no_sri": sBool,
		"allow_self_closing_script": sBool, "create_nonce": sBool, "nonce_placeholder": sString,
	}),
	"tools": tableOf(model{"sass": sOptStr, "wasm_bindgen": sOptStr, "wasm_opt": sOptStr, "tailwindcss": sOptStr}),
	"hooks": tablesOf(model{
		"stage":   {kind: kindEnum, required: true, names: []string{"pre_build", "build", "post_build"}},
		"command": sReqStr, "command_arguments": sStrings,
		"windows": hookOverride, "macos": hookOverride, "linux": hookOverride,
	}),
	"node_packages": tablesOf(model{"registry": sOptStr, "name": sReqStr, "version": sReqStr, "target_path": sOptStr}),
	"watch":         tableOf(model{"watch": sStrings, "ignore": sStrings}),
	"serve": tableOf(model{
		"address": {kind: kindIP, optional: true}, "addresses": {kind: kindList, item: &setting{kind: kindIP}},
		"prefer_address_family": enum(true, "ipv4", "ipv6"), "disable_address_lookup": sBool,
		"port": {kind: kindPort}, "aliases": sStrings, "open": sBool, "no_autoreload": sBool,
		"headers": sStrMap, "no_error_reporting": sBool, "no_spa": sBool,
		"ws_protocol": enum(true, "wss", "ws"), "ws_base": sOptStr, "tls_key_path": sOptStr,
		"tls_cert_path": sOptStr, "serve_base": sOptStr, "proxy_no_redirect": sOptBool,
		"proxy_backend": {kind: kindURI, optional: true}, "proxy_rewrite": sOptStr, "proxy_ws": sOptBool,
		"proxy_insecure": sOptBool, "proxy_no_system_proxy": sOptBool, "disable_csp": sBool, "csp": sStrings,
	}),
	"clean": tableOf(model{"dist": sOptStr, "cargo": sBool, "preserve": sStrings}),
	"proxies": {kind: kindList, alias: "proxy", item: &setting{kind: kindTable, table: model{
		"backend": {kind: kindURI, required: true}, "rewrite": sOptStr, "request_headers": sStrMap,
		"ws": sBool, "insecure": sBool, "no_system_proxy": {kind: kindBool, alias: "no-system-proxy"},
		"no_redirect": sBool,
	}}},
}

// find is the setting key names in f, under its name or its alias, and
// that name.
func (f model) find(key string) (string, setting, bool) {
	if s, ok := f[key]; ok {
		return key, s, true
	}
	for name, s := range f {
		if s.alias != "" && s.alias == key {
			return name, s, true
		}
	}
	return "", setting{}, false
}

// trunkChecked is root, read from a file of the format form, as Trunk's
// model reads it: a null of an optional setting is left out, as the unset
// value it is, and a spelling the plugin cannot hold to Trunk's reading is
// marked not literal. A value the model does not read, such as a port
// written as a string, is an error, since Trunk refuses the whole file. A
// key the model does not declare is kept, as serde passes over it.
func trunkChecked(root *node, form format) (*node, error) {
	return modelCheck{form: form}.table(root, trunkModel, "", false)
}

// modelCheck reads a file of one format against Trunk's model.
type modelCheck struct{ form format }

// table is the table t checked against the settings f, at key.
func (c modelCheck) table(t *node, f model, key string, flat bool) (*node, error) {
	out := newTable(t.file, t.line)
	for _, k := range t.keys {
		name, s, ok := f.find(k)
		if !ok {
			out.set(k, t.field[k])
			continue
		}
		if other := t.field[name]; name != k && other != nil {
			return nil, fmt.Errorf("%s and %s set %s twice, as %s and as its alias %s, and Trunk refuses a field set twice", other.where(), t.field[k].where(), strconv.Quote(joinKey(key, name)), strconv.Quote(name), strconv.Quote(k))
		}
		v, err := c.value(t.field[k], s, joinKey(key, k), flat || s.flat)
		if err != nil {
			return nil, err
		}
		if v != nil {
			out.set(k, v)
		}
	}
	return out, required(t, f, key)
}

// required refuses a table of the model that leaves out a setting it
// requires.
func required(t *node, f model, key string) error {
	var missing []string
	for name, s := range f {
		if s.required && t.field[name] == nil {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return fmt.Errorf("%s: %s sets no %s, which Trunk's model requires, so it refuses the file", t.where(), strconv.Quote(key), strconv.Quote(missing[0]))
}

// joinKey is the key of part under key, for a message.
func joinKey(key, part string) string {
	if key == "" {
		return part
	}
	return key + "." + part
}

// value is v checked as the setting s at key, or nil for a null that
// leaves an optional setting unset.
func (c modelCheck) value(v *node, s setting, key string, flat bool) (*node, error) {
	if v.null() {
		return c.null(v, s, key, flat)
	}
	switch s.kind {
	case kindTable:
		if v.shape != table {
			return nil, refused(v, key, "a table")
		}
		return c.table(v, s.table, key, flat)
	case kindList:
		return c.list(v, *s.item, key, flat)
	case kindMap:
		return c.stringMap(v, *s.item, key, flat)
	case kindFeatures:
		return c.features(v, key, flat)
	case kindBool, kindPort, kindString, kindEnum, kindIP, kindURI, kindSemver:
	}
	return c.scalar(v, s, key, flat)
}

// null is a null at key: unset for an optional setting, and else checked
// as its setting's type, which refuses it but in YAML outside the flatten
// buffer. There serde_yaml reads a null as the text it wrote for a string,
// a URI or an IP address, so `dist: ~` is "~", and an empty value as an
// empty table or list; build.features takes no null.
func (c modelCheck) null(v *node, s setting, key string, flat bool) (*node, error) {
	switch {
	case s.optional:
		return nil, nil
	case s.kind == kindFeatures:
		return nil, refused(v, key, s.want())
	case s.kind == kindTable, s.kind == kindList, s.kind == kindMap:
		return c.empty(v, s, key, flat)
	}
	return c.scalar(v, s, key, flat)
}

// empty is the empty table or list serde_yaml reads an empty value as,
// checked as the setting s; a ~ or a null is refused.
func (c modelCheck) empty(v *node, s setting, key string, flat bool) (*node, error) {
	if v.n.Text != "" {
		return nil, refused(v, key, s.want())
	}
	if s.kind == kindList {
		return &node{shape: list, file: v.file, line: v.line}, nil
	}
	return c.value(newTable(v.file, v.line), s, key, flat)
}

// lenient reports whether a string setting takes any scalar: YAML's
// outside the flatten buffer, which serde_yaml hands a string setting as
// the text it wrote, so `dist: 5` and `dist: yes` are "5" and "yes".
func (c modelCheck) lenient(flat bool) bool { return c.form == formatYAML && !flat }

// list is the list v checked item by item as item.
func (c modelCheck) list(v *node, item setting, key string, flat bool) (*node, error) {
	if v.shape != list {
		return nil, refused(v, key, "a list")
	}
	out := &node{shape: list, file: v.file, line: v.line, items: make([]*node, len(v.items))}
	for i, it := range v.items {
		checked, err := c.value(it, item, joinKey(key, strconv.Itoa(i)), flat)
		if err != nil {
			return nil, err
		}
		out.items[i] = checked
	}
	return out, nil
}

// stringMap is the table v checked value by value as item.
func (c modelCheck) stringMap(v *node, item setting, key string, flat bool) (*node, error) {
	if v.shape != table {
		return nil, refused(v, key, "a table of strings")
	}
	out := newTable(v.file, v.line)
	for _, k := range v.keys {
		checked, err := c.value(v.field[k], item, joinKey(key, k), flat)
		if err != nil {
			return nil, err
		}
		out.set(k, checked)
	}
	return out, nil
}

// features is build.features, which Trunk reads as a string or a list of
// strings: serde_yaml types the string before Trunk reads it, so YAML's
// `features: 5` is refused where `features: [5]` is "5".
func (c modelCheck) features(v *node, key string, flat bool) (*node, error) {
	if v.shape == list {
		return c.list(v, sString, key, flat)
	}
	if !c.isString(v, true) {
		return nil, refused(v, key, "a string or a list of strings")
	}
	return v, nil
}

// scalar is the scalar v checked as the setting s.
func (c modelCheck) scalar(v *node, s setting, key string, flat bool) (*node, error) {
	if v.shape == scalar {
		if out, ok := c.scalarOf(v, s, flat); ok {
			return out, nil
		}
	}
	return nil, refused(v, key, s.want())
}

// scalarOf is the scalar v as the setting s reads it, possibly marked not
// literal, or false when Trunk refuses it.
func (c modelCheck) scalarOf(v *node, s setting, flat bool) (*node, bool) {
	switch s.kind {
	case kindBool:
		return v, v.n.Type == core.TypeBool
	case kindPort:
		return c.port(v)
	case kindEnum:
		return v, v.n.Type == core.TypeString && slices.Contains(s.names, v.n.Text)
	case kindString, kindIP, kindURI, kindSemver, kindFeatures, kindTable, kindList, kindMap:
	}
	if !c.isString(v, flat) {
		return v, false
	}
	return textual(v, s.kind)
}

// textual is v, which Trunk reads as a string, as the setting of kind k
// parses it.
func textual(v *node, k kind) (*node, bool) {
	switch k {
	case kindIP:
		return v, isIP(v.n.Text)
	case kindURI:
		return literalIf(v, uriLiteral.MatchString(v.n.Text)), isURI(v.n.Text)
	case kindSemver:
		plain := semverReq.MatchString(v.n.Text)
		return literalIf(v, plain), !plain || fitsU64(v.n.Text)
	case kindBool, kindPort, kindString, kindEnum, kindFeatures, kindTable, kindList, kindMap:
	}
	return v, true
}

// fitsU64 reports whether every number of the requirement r fits a u64,
// as the semver crate holds a version's numbers: trunk 0.22.3 refuses
// "99999999999999999999" and "1.2.99999999999999999999" (the verify
// pass's s01 and s05).
func fitsU64(r string) bool {
	for _, n := range digits.FindAllString(r, -1) {
		if _, err := strconv.ParseUint(n, 10, 64); err != nil {
			return false
		}
	}
	return true
}

// isString reports whether Trunk reads the scalar v as a string: any
// scalar of YAML outside the flatten buffer, and else a string, which
// for TOML is no date, since the toml crate hands serde a date as a table.
func (c modelCheck) isString(v *node, flat bool) bool {
	if c.lenient(flat) {
		return true
	}
	return v.n.Type == core.TypeString && (c.form == formatYAML || v.n.Form != core.FormDateTime)
}

// decimal is an integer written as JSON writes it.
var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// yamlInt is an integer as serde_yaml reads one for a u16: a + sign, and a
// 0x, 0o or 0b base, but no _ and no leading zero (serde_yaml 0.9,
// parse_unsigned_int, which Trunk's yaml_serde 0.10.7 keeps).
var yamlInt = regexp.MustCompile(`^\+?(0x[0-9A-Fa-f]+|0o[0-7]+|0b[01]+|0|[1-9][0-9]*)$`)

// port is v read as a u16 port, or false when Trunk refuses it.
func (c modelCheck) port(v *node) (*node, bool) {
	if v.n.Type != core.TypeNumber {
		return v, false
	}
	text, literal, ok := c.intText(v.n.Text)
	n, err := strconv.ParseInt(text, 0, 64)
	return literalIf(v, literal), ok && err == nil && n >= 0 && n <= math.MaxUint16
}

// intText is an integer's text as strconv reads it with base 0, whether
// the text is the number as written, and false for a spelling Trunk does
// not read as an integer. JSON takes only a decimal; TOML any integer the
// toml crate reads, its _ dropped; YAML the spellings yamlInt names, and
// one other than a plain decimal is not the number as written.
func (c modelCheck) intText(text string) (string, bool, bool) {
	switch {
	case decimal.MatchString(text):
		return text, true, true
	case c.form == formatTOML:
		return strings.ReplaceAll(text, "_", ""), true, true
	case c.form == formatYAML:
		return text, false, yamlInt.MatchString(text)
	}
	return text, true, false
}

// isIP reports whether text is an IP address both Rust's IpAddr and Go's
// netip read: netip's, without the zone Rust refuses.
func isIP(text string) bool {
	a, err := netip.ParseAddr(text)
	return err == nil && a.Zone() == ""
}

// isURI reports whether http's Uri may read text: it refuses an empty
// string and a space or a control character.
func isURI(text string) bool {
	return text != "" && !strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// uriLiteral is a URI http's Uri reads as written: an http or https
// authority, a path, or both, of the plainest characters. Any other is
// marked not literal, since the plugin does not hold Go's reading of it
// to http's.
var uriLiteral = regexp.MustCompile(`^(https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?)?(/[A-Za-z0-9._~%/-]*)?$`)

// semverReq is a version requirement the semver crate reads as written:
// one comparison of a version of up to three numbers, or *. Any other is
// marked not literal, since the plugin does not parse semver's grammar.
// A plain one whose number does not fit a u64 is refused (fitsU64).
var semverReq = regexp.MustCompile(`^(\*|(\^|~|=|>=|<=|>|<)?(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){0,2})$`)

// digits is a run of decimal digits, a number of a requirement.
var digits = regexp.MustCompile(`[0-9]+`)

// literalIf is v, or a copy of v marked not literal when literal is false.
func literalIf(v *node, literal bool) *node {
	if literal || v.n.NotLiteral {
		return v
	}
	out, n := *v, *v.n
	n.NotLiteral = true
	out.n = &n
	return &out
}

// want is what Trunk's model reads the setting as, for a message.
func (s setting) want() string {
	if s.kind == kindEnum {
		return "one of " + strings.Join(s.names, ", ")
	}
	return kindWants[s.kind]
}

var kindWants = [...]string{
	kindBool:     "a boolean",
	kindPort:     "a port number from 0 to 65535",
	kindString:   "a string",
	kindIP:       "an IP address",
	kindURI:      "a URI",
	kindSemver:   "a semver requirement",
	kindFeatures: "a string or a list of strings",
	kindTable:    "a table",
	kindList:     "a list",
	kindMap:      "a table of strings",
}

// refused is the error for v at key, which Trunk reads as want and
// refuses.
func refused(v *node, key, want string) error {
	return fmt.Errorf("%s: %s is %s, and Trunk reads it as %s, so it refuses the file", v.where(), strconv.Quote(key), v.shown(), want)
}
