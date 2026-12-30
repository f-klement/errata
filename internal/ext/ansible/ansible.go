// Package ansible is the Ansible extractor plugin, errata-ext-ansible. It
// provides one kind, ansible, which reads two things of an Ansible
// repository: the value a host gets from an inventory and the group_vars
// and host_vars beside it, in Ansible's order of precedence, and the hosts
// of a group; and the collections and roles a requirements.yml names.
//
// An inventory is one file, INI or YAML, read as ansible-core 2.21's ini
// and yaml inventory plugins read it: groups, children, hosts with their
// ranges expanded and their ports taken off, and the variables each sets.
// The INI file is read by the ini kind's ansible dialect
// (internal/extract/ini), and a YAML file by the yaml kind's parser. A
// value Ansible computes (Jinja2, a !vault or !unsafe tag, a literal YAML
// 1.1 or Python types otherwise than written) is returned as written and
// marked not literal, and a file errata cannot read as Ansible does (a
// dynamic inventory, a file encrypted with ansible-vault, a repeated YAML
// key) makes the entry unknown.
//
// It speaks plugin protocol 3 alone: an entry's searches name the
// group_vars and host_vars files beside the inventory and the playbook,
// and the ansible.cfg files above them, so a file the request lacks is one
// the repository lacks.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule ansible-is-offline in
// .golangci.yml holds the package to an allow list of imports, and a test
// of cmd/errata-ext-ansible builds the plugin and holds every function it
// links from os, syscall, golang.org/x/sys, io/fs, path/filepath, net and
// the packages below them to what a baseline program built beside it
// links.
package ansible

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "ansible"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-ansible/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "host", Type: wire.TypeString},
	{Name: "group", Type: wire.TypeString},
	{Name: "variable", Type: wire.TypeString},
	{Name: "hosts", Type: wire.TypeBool},
	{Name: "playbook_dir", Type: wire.TypeString},
	{Name: "collection", Type: wire.TypeString},
	{Name: "role", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the file an entry names,
// which cannot show that a group_vars or host_vars file is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every entry may
// return a value marked not literal, so its description says so.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Searches: s.searches()}
}

// extract replies to an extract request with the values s reads in the
// request's files, the entry's own file first: an error when Ansible would
// read them otherwise than the plugin can tell, and no value, saying why,
// when they set none.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return serve.Failed(errNoFile)
	}
	values, none, err := s.read(req.Files)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
