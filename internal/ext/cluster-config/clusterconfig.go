// Package clusterconfig is the cluster configuration plugin,
// errata-ext-cluster-config. It provides one kind, cluster-config, which
// reads the facts a local or self hosted Kubernetes cluster is created with
// from the file its tool reads: a kind Cluster, a k3d Simple config,
// minikube's config.json, a k3s config.yaml with its config.yaml.d drop
// ins, a k3s registries.yaml, kubeadm's ClusterConfiguration and
// InitConfiguration, and a Talos machine configuration. Each tool's facts
// have the same names: the Kubernetes version, the pod and service CIDRs,
// the API server's port, the node labels and taints, and the registry
// mirrors. A k3s or minikube entry may name a key of the tool instead, a
// flag of k3s or a setting of minikube, checked against the tool's own
// list of them.
//
// Each tool reads its file in a way of its own, and the plugin reads it
// the same way (tools.go names each tool's loader): k3s merges its drop ins
// key by key and turns each key into a flag, k3d folds the case of its keys
// and expands environment variables first, kubeadm reads YAML 1.1 and
// passes over a key it does not know, kind and Talos refuse one. A value
// the tool would read as other than the file's text is not literal, and a
// fact the tool may take from where the plugin does not read, such as a
// kind patch that names it, makes the rule unknown. A fact the file leaves
// to the tool's default has no value: the default is the tool's release's,
// which the file does not say.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: a k3s entry declares the search for its drop
// ins, so errata sends them. It reads only the bytes a request carries. It
// opens no file, starts no program and uses no network: the depguard rule
// cluster-config-is-offline in .golangci.yml holds the package to an allow
// list of imports, and a test of cmd/errata-ext-cluster-config holds every
// function the executable links to a baseline program's.
package clusterconfig

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "cluster-config"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-cluster-config/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "tool", Type: wire.TypeString, Required: true},
	{Name: "fact", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks 3, whose build reply carries the search for k3s's drop ins.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. A value may be one the
// tool reads as other than the file's text, so every description says one
// may be not literal; a k3s entry declares the search for its drop ins.
func describe(s spec) wire.Description {
	d := wire.Description{Label: Name + " " + s.tool.name, NotLiteral: true}
	if s.tool.name == toolK3s {
		d.Searches = []wire.Search{dropInSearch()}
	}
	return d
}

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order; with an error when a file does not
// parse, the tool would refuse it, or the tool may take the fact from where
// errata does not read; and with no value, saying why, when the files leave
// the fact to the tool's default.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, none, err := s.read(req.Files, req.MaxBytes)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
