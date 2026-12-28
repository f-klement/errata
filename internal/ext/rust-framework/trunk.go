package rustframework

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// trunkFiles are the names Trunk tries in the directory it runs in, in its
// order, before Cargo.toml's [package.metadata.trunk] (trunk 0.22.3,
// src/config/models/source/mod.rs, CANDIDATES and Source::find).
var trunkFiles = []string{"Trunk.toml", ".trunk.toml", "Trunk.yaml", ".trunk.yaml", "Trunk.json", ".trunk.json"}

// cargoManifest is the file Trunk falls back on.
const cargoManifest = "Cargo.toml"

func trunkNames(spec) []string { return append(slices.Clone(trunkFiles), cargoManifest) }

// The settings Trunk moves when it loads its configuration
// (Configuration::migrate and Serve::migrate, trunk 0.22.3,
// src/config/models): clean.dist becomes dist, overriding it, and
// serve.address joins the end of serve.addresses. serve.proxy_backend
// becomes an entry of proxies, made with the other serve.proxy_ settings.
const (
	keyDist         = "dist"
	keyCleanDist    = "clean.dist"
	keyAddress      = "serve.address"
	keyAddresses    = "serve.addresses"
	keyProxyBackend = "proxy_backend"
)

// readTrunk reads the key from the configuration Trunk would load: the
// first of its files in the entry's dir, or else the root package's
// [package.metadata.trunk] in the Cargo.toml there, as Trunk's model reads
// it (trunkChecked), with the settings Trunk moves at load moved.
func readTrunk(s spec, x *sent.Files) ([]wire.Value, string, error) {
	root, what, none, err := trunkConfig(s, x)
	if root == nil || err != nil {
		return nil, none, err
	}
	if moved := s.movedBy(); moved != "" {
		return nil, fmt.Sprintf("Trunk moves %s to %s when it loads %s, so its configuration holds no %s; read %s", strconv.Quote(s.key), strconv.Quote(moved), what, strconv.Quote(s.key), strconv.Quote(moved)), nil
	}
	if err := s.proxyBackend(root); err != nil {
		return nil, "", err
	}
	n, none, err := s.lookup(migrateTrunk(root), what, trunkSpelling)
	if n == nil {
		return nil, none, err
	}
	vs, err := values(s.key, n)
	return vs, "", err
}

// proxyBackend refuses a key of proxies or a serve.proxy_ setting while
// serve.proxy_backend is set, from which Trunk makes an entry of proxies.
func (s spec) proxyBackend(root *node) error {
	if s.path[0] == "proxies" || s.path[0] == "proxy" || (s.path[0] == "serve" && len(s.path) > 1 && strings.HasPrefix(s.path[1], "proxy_")) {
		if b := root.at("serve", keyProxyBackend); b != nil {
			return fmt.Errorf("%s sets serve.proxy_backend, from which Trunk makes an entry of proxies at load, and errata reads neither proxies nor the serve.proxy_ settings then", b.where())
		}
	}
	return nil
}

// trunkConfig is the configuration Trunk reads in the entry's dir, as its
// model reads it, and what names it for a message, or why there is none.
// Trunk reads the Cargo.toml's table through cargo metadata's JSON, which
// keeps TOML's types, so it is checked as TOML.
func trunkConfig(s spec, x *sent.Files) (*node, string, string, error) {
	if f, ok := first(x, s.dir, trunkFiles); ok {
		root, err := parse(f)
		if err == nil {
			root, err = checkedTable(root, f.Path, formatOf(f.Path))
		}
		return root, f.Path, "", err
	}
	f, ok := x.File(path.Join(s.dir, cargoManifest))
	if !ok {
		return nil, "", fmt.Sprintf("none of %s and %s is in %s, so Trunk finds no configuration there and refuses to run, unless --config or TRUNK_CONFIG names one", strings.Join(trunkFiles, ", "), cargoManifest, s.where()), nil
	}
	manifest, err := parse(f)
	if err != nil {
		return nil, "", "", err
	}
	pkg := manifest.at("package")
	if pkg == nil || pkg.shape != table {
		return nil, "", "", fmt.Errorf("%s has no [package] table, and Trunk reads its configuration from the root package's [package.metadata.trunk], so it refuses to run there", f.Path)
	}
	what := f.Path + "'s [package.metadata.trunk]"
	root := pkg.at("metadata", "trunk")
	if root == nil {
		return nil, "", f.Path + " has no [package.metadata.trunk], so Trunk uses its defaults", nil
	}
	root, err = checkedTable(root, what, formatTOML)
	return root, what, "", err
}

// checkedTable is the configuration root, read from what in the format
// form, as Trunk's model reads it (trunkChecked), or an error for one
// that is no table or that the model refuses.
func checkedTable(root *node, what string, form format) (*node, error) {
	if err := mustBeTable(root, what); err != nil {
		return nil, err
	}
	return trunkChecked(root, form)
}

// mustBeTable refuses a configuration that is not a table, which Trunk's
// model cannot be read from.
func mustBeTable(root *node, what string) error {
	if root.shape != table {
		return fmt.Errorf("%s is %s at line %d, and Trunk reads its configuration from a table", what, root.what(), root.line)
	}
	return nil
}

// at is the node of t at the parts, nil when one is not there or a node on
// the way is not a table.
func (t *node) at(parts ...string) *node {
	for _, p := range parts {
		if t == nil || t.shape != table {
			return nil
		}
		t = t.field[p]
	}
	return t
}

// movedBy is the key Trunk moves the spec's key to at load, "" for one it
// leaves in place.
func (s spec) movedBy() string {
	switch s.key {
	case keyCleanDist:
		return keyDist
	case keyAddress:
		return keyAddresses
	}
	return ""
}

// migrateTrunk is root with clean.dist moved to dist and serve.address to
// the end of serve.addresses, as Trunk moves them at load. The tables it
// changes are copies, and root is left as it was.
func migrateTrunk(root *node) *node {
	dist := root.at("clean", "dist")
	address := root.at("serve", "address")
	if dist == nil && address == nil {
		return root
	}
	out := copyTable(root)
	if dist != nil {
		clean := copyTable(root.field["clean"])
		clean.drop("dist")
		out.set("clean", clean)
		out.set(keyDist, dist)
	}
	if address != nil {
		serve := copyTable(root.field["serve"])
		serve.drop("address")
		addresses := &node{shape: list, file: address.file, line: address.line}
		if prev := serve.field["addresses"]; prev != nil && prev.shape == list {
			addresses.file, addresses.line = prev.file, prev.line
			addresses.items = slices.Clone(prev.items)
		}
		addresses.items = append(addresses.items, address)
		serve.set("addresses", addresses)
		out.set("serve", serve)
	}
	return out
}

// copyTable is a table with t's keys and values.
func copyTable(t *node) *node {
	out := newTable(t.file, t.line)
	for _, k := range t.keys {
		out.set(k, t.field[k])
	}
	return out
}

// trunkSpelling is the alias Trunk's model declares for a part: proxy for
// proxies and trunk-version for trunk_version at the top, and
// no-system-proxy for no_system_proxy in an entry of proxies, each read
// either way round.
func trunkSpelling(above []string, part string) (string, string) {
	pairs := map[string]string{}
	switch {
	case len(above) == 0:
		pairs = map[string]string{"proxies": "proxy", "proxy": "proxies", "trunk_version": "trunk-version", "trunk-version": "trunk_version"}
	case len(above) == 2 && (above[0] == "proxies" || above[0] == "proxy"):
		pairs = map[string]string{"no_system_proxy": "no-system-proxy", "no-system-proxy": "no_system_proxy"}
	}
	return pairs[part], ""
}
