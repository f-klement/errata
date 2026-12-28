package clusterconfig

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The case that motivated the TOML reader's test, in k3s's YAML: a flag
// written under another key is part of that key's value, so k3s passes
// --kubelet-arg=[...] and leaves --cluster-cidr at its default without a
// word. The plugin reads no pod CIDR, and the kubelet arg as k3s holds it
// is a value errata does not read. Planted break: k3sArgs walking every
// mapping of the file for its keys, which reads 10.9.0.0/16.
func TestK3sAKeyUnderTheWrongParentConfiguresNothing(t *testing.T) {
	config := f("config.yaml", "node-label:\n  - tier=web\nkubelet-arg:\n  cluster-cidr: 10.9.0.0/16\n")
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "no value: config.yaml sets no pod_cidr; k3s takes its default", config)
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "config.yaml:2=tier=tier=web", config)
	holds(t, `{"tool": "k3s", "key": "kubelet-arg"}`, "error: config.yaml:4: kubelet-arg is a mapping, which k3s passes as the text Go prints for it", config)
}

// config.yaml, then its drop ins in the order of their names, each .yaml
// or .yml in any case: a key replaces the value before it, and key+
// appends. A file of another name is not read. Planted break: k3sConfigs
// keeping the drop ins in the request's order.
func TestK3sMergesItsDropInsByName(t *testing.T) {
	files := []wire.File{
		f("etc/config.yaml", "cluster-cidr: 10.1.0.0/16\nnode-label: [a=1]\nservice-cidr: 10.2.0.0/16\n"),
		f("etc/config.yaml.d/20-b.YML", "node-label+: [c=3]\n"),
		f("etc/config.yaml.d/10-a.yaml", "node-label+:\n  - b=2\ncluster-cidr: 10.3.0.0/16,fd00::/56\n"),
		f("etc/config.yaml.d/30-c.txt", "service-cidr: 10.9.0.0/16\n"),
		f("etc/config.yaml.d/sub/40.yaml", "service-cidr: 10.8.0.0/16\n"),
	}
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "etc/config.yaml.d/10-a.yaml:3=10.3.0.0/16 | etc/config.yaml.d/10-a.yaml:3=fd00::/56", files...)
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "etc/config.yaml:2=a=a=1 | etc/config.yaml.d/10-a.yaml:2=b=b=2 | etc/config.yaml.d/20-b.YML:1=c=c=3", files...)
	holds(t, `{"tool": "k3s", "fact": "service_cidr"}`, "etc/config.yaml:3=10.2.0.0/16", files...)
}

// A key without + in a drop in replaces the list before it whole, an
// empty list too, and a null appended adds nothing. Planted break:
// appended keeping a null as an item.
func TestK3sAKeyReplacesAndAPlusAppends(t *testing.T) {
	files := []wire.File{
		f("config.yaml", "node-label: [a=1, b=2]\nnode-taint: [k=v:NoSchedule]\n"),
		f("config.yaml.d/a.yaml", "node-label: []\nnode-taint+:\n"),
	}
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "no value: set no node_labels", files...)
	holds(t, `{"tool": "k3s", "fact": "node_taints"}`, "config.yaml:2=k=k=v:NoSchedule", files...)
	holds(t, `{"tool": "k3s", "key": "node-taint"}`, "config.yaml:2=k=v:NoSchedule", files...)
}

// A flag that takes one value holds the last one passed, and a list
// passes each item. Planted break: k3sFlagValues keeping the first value.
func TestK3sAFlagOfOneValueHoldsTheLast(t *testing.T) {
	files := []wire.File{
		f("config.yaml", "token: first\n"),
		f("config.yaml.d/a.yaml", "token: [second, third]\n"),
	}
	holds(t, `{"tool": "k3s", "key": "token"}`, "config.yaml.d/a.yaml:1=third", files...)
}

// A flag set by two of its names, such as token and its alias t, is a
// command line urfave/cli refuses ("Cannot use two forms of the same
// flag: t token", k3s v1.37.4+k3s1 on this case), across files too, and
// whatever is read. One name set twice, or a name set to an empty list,
// is not. Planted break: checkTwoForms comparing flags, not names.
func TestK3sAFlagAndItsAliasAreRefused(t *testing.T) {
	files := []wire.File{
		f("config.yaml", "token: x\n"),
		f("config.yaml.d/a.yaml", "t: y\n"),
	}
	holds(t, `{"tool": "k3s", "key": "token"}`, "error: config.yaml.d/a.yaml:1: token and t are two names of one flag", files...)
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "error: two names of one flag", files...)
	holds(t, `{"tool": "k3s", "key": "token"}`, "config.yaml:1=x", f("config.yaml", "token: x\nt: []\n"))
	holds(t, `{"tool": "k3s", "key": "data-dir"}`, "error: config.yaml:2: d and data-dir are two names", f("config.yaml", "d: /a\ndata-dir: /b\n"))
}

// A merge key (<<) in the file's mapping: goyaml.v2 into k3s's
// yaml.MapSlice keeps none of the keys it adds, so k3s holds no
// cluster-cidr for this file (k3s v1.37.4+k3s1), where errata's reader
// merges it. The file is refused. A quoted "<<" is an ordinary key, which
// names no flag. Planted break: loadK3s without the merge key check.
func TestK3sAMergeKeyIsRefused(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "error: config.yaml:1: the file's mapping holds a merge key (<<)", f("config.yaml", "<<: {cluster-cidr: 10.1.0.0/16}\n"))
	holds(t, `{"tool": "k3s", "key": "node-label"}`, "error: config.yaml.d/a.yaml:2: the file's mapping holds a merge key", f("config.yaml", "node-label: [a=1]\n"), f("config.yaml.d/a.yaml", "x: &m {node-label: [b=2]}\n!!merge <<: *m\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:2=10.2.0.0/16", f("config.yaml", "\"<<\": {cluster-cidr: 10.1.0.0/16}\ncluster-cidr: 10.2.0.0/16\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:2=10.2.0.0/16", f("config.yaml", "kubelet-arg: [{<<: {a: b}}]\ncluster-cidr: 10.2.0.0/16\n"))
}

// A null in config.yaml appended to adds no item, and a null in an
// appended list is an item, the empty string, as k3s v1.37.4+k3s1 holds
// both cases. So a key's value keeps its shape, a scalar or a list,
// whichever file wrote it. Planted break: merge setting list for a scalar.
func TestK3sANullOrAListKeepsItsShape(t *testing.T) {
	holds(t, `{"tool": "k3s", "key": "node-label"}`, "config.yaml.d/a.yaml:1=b=2", f("config.yaml", "node-label: ~\n"), f("config.yaml.d/a.yaml", "node-label+: [b=2]\n"))
	holds(t, `{"tool": "k3s", "key": "node-label"}`, "config.yaml:1=a=1 | config.yaml.d/a.yaml:1= | config.yaml.d/a.yaml:1=b=2",
		f("config.yaml", "node-label: [a=1]\n"), f("config.yaml.d/a.yaml", "node-label+: [~, b=2]\n"))
}

// A part of a comma separated list with a blank at either end is not
// literal: k3s keeps the value's inner blanks and parses each CIDR part
// untrimmed, so it refuses ' 10.2.0.0/16'. Nor is a label with a blank at
// either end of its key or its value: k3s passes the labels to the kubelet
// joined, and the kubelet trims each key and value apart, so it holds
// a=1 for each of the three below (ConfigurationMap of component-base
// v0.38.0, run in a pod). An empty key the kubelet refuses. Planted breaks:
// factValues without padded; labelAsWritten without its padded tests, or
// either one, or without its empty key test.
func TestK3sAPaddedPartIsNotLiteral(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:1=10.1.0.0/16  ! | config.yaml:1= 10.2.0.0/16 !", f("config.yaml", "cluster-cidr: ' 10.1.0.0/16 , 10.2.0.0/16 '\n"))
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "config.yaml:1=a=a=1 | config.yaml:1= b= b=2 !", f("config.yaml", "node-label: 'a=1, b=2'\n"))
	for _, c := range []struct{ item, want string }{{"a = 1", "a =a = 1 !"}, {"a= 1", "a=a= 1 !"}, {"a =1", "a =a =1 !"}, {"=1", "==1 !"}} {
		holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "config.yaml:2="+c.want, f("config.yaml", "node-label:\n  - '"+c.item+"'\n"))
	}
}

// A value k3s holds as other than the text is not literal: a port written
// in hex, which urfave/cli reads in base 0, and a plain yes, which goyaml.v2
// reads as true. A value's blanks are trimmed, as k3s trims them. Planted
// break: literalArg without the number check.
func TestK3sTypedValuesAreNotLiteral(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "api_server_port"}`, "config.yaml:1=0x1A0B !", f("config.yaml", "https-listen-port: \"0x1A0B\"\n"))
	holds(t, `{"tool": "k3s", "fact": "api_server_port"}`, "config.yaml:1=7443", f("config.yaml", "https-listen-port: 7443\n"))
	holds(t, `{"tool": "k3s", "key": "cluster-init"}`, "config.yaml:1=yes !", f("config.yaml", "cluster-init: yes\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:1=10.7.0.0/16", f("config.yaml", "cluster-cidr: \" 10.7.0.0/16 \"\n"))
}

// k3s reads a file's first document alone. Planted break: loadK3s taking
// the last document.
func TestK3sReadsTheFirstDocument(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:1=10.1.0.0/16", f("config.yaml", "cluster-cidr: 10.1.0.0/16\n---\ncluster-cidr: 10.2.0.0/16\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "no value: sets no pod_cidr", f("config.yaml", "---\n---\ncluster-cidr: 10.2.0.0/16\n"))
}

// An extra arg of a component that sets the flag k3s sets from the fact
// makes the rule unknown, written with dashes or +=. Planted break: argSets
// without the TrimLeft.
func TestK3sAnOverridingExtraArgIsRefused(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "error: config.yaml:2: kube-controller-manager-arg sets --cluster-cidr of kube-controller-manager", f("config.yaml", "cluster-cidr: 10.1.0.0/16\nkube-controller-manager-arg: [--cluster-cidr=10.5.0.0/16]\n"))
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "error: kubelet-arg sets --node-labels", f("config.yaml", "kubelet-arg:\n  - node-labels+=x=y\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, "config.yaml:1=10.1.0.0/16", f("config.yaml", "cluster-cidr: 10.1.0.0/16\nkube-controller-manager-arg: [node-cidr-mask-size=24]\n"))
}

// A key starting with -, or holding =, is refused. Planted break:
// checkConfigKey without the = test.
func TestK3sAKeyItPassesOnOddlyIsRefused(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, `error: config.yaml:1: the key "node-label=a"`, f("config.yaml", "node-label=a: b\n"))
	holds(t, `{"tool": "k3s", "fact": "pod_cidr"}`, `error: config.yaml:2: the key "--cluster-cidr"`, f("config.yaml", "x: 1\n--cluster-cidr: 10.1.0.0/16\n"))
}

// A label with no = and a taint with no effect are not literal: the
// kubelet refuses each. Planted break: pairValue without the ok test.
func TestK3sAMalformedLabelOrTaintIsNotLiteral(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "config.yaml:1=x=x !", f("config.yaml", "node-label: x\n"))
	holds(t, `{"tool": "k3s", "fact": "node_taints"}`, "config.yaml:1=k=k=v !", f("config.yaml", "node-taint: k=v\n"))
}

// registries.yaml's mirrors, each endpoint under its registry. A registry
// written at the top, outside mirrors, configures nothing, as goyaml.v2
// passes over the key. Planted break: mirrors reading the document's keys
// as registries.
func TestRegistriesMirrors(t *testing.T) {
	spec := `{"tool": "k3s-registries", "fact": "registry_mirrors"}`
	holds(t, spec, "registries.yaml:4=docker.io=https://m1.example | registries.yaml:5=docker.io=http://10.0.0.1:5000 | registries.yaml:7=*=https://all.example",
		f("registries.yaml", "mirrors:\n  docker.io:\n    endpoint:\n      - https://m1.example\n      - \"http://10.0.0.1:5000\"\n  \"*\":\n    endpoint: [https://all.example]\n"))
	holds(t, spec, "no value: sets no registry_mirrors", f("registries.yaml", "docker.io:\n  endpoint:\n    - https://wrong.example\n"))
	holds(t, spec, "no value: sets no registry_mirrors", f("registries.yaml", "mirrors:\n  docker.io:\n    endpoints: [https://misspelt.example]\n"))
	holds(t, spec, "error: registries.yaml:3: the endpoint of", f("registries.yaml", "mirrors:\n  docker.io:\n    endpoint: https://single.example\n"))
	holds(t, spec, "registries.yaml:3=1.5=https://m.example !", f("registries.yaml", "mirrors:\n  1.5:\n    endpoint: [https://m.example]\n"))
}
