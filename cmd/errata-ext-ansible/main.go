// Command errata-ext-ansible is errata's Ansible extractor plugin,
// speaking plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/ansible provides: a host's variables in a static INI or
// YAML inventory with its group_vars and host_vars, a group's hosts, and
// the collections and roles of a requirements file.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/ansible"
)

func main() { os.Exit(ansible.Main(os.Stdin, os.Stdout, os.Stderr)) }
