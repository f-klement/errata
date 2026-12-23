// Package baremetal is the bare metal provider plugin, errata-ext-baremetal.
// Its one operation, read, reaches a host over ssh and returns what the
// read's spec names: the bytes of a file by its absolute path, the type,
// mode and owner of what is at a path without reading it (stat.go), the
// paths a pattern matches or their files (glob.go), an effective sysctl from
// /proc/sys, /proc/cmdline or /proc/modules, the mount table or the
// listening sockets parsed into JSON (table.go), a systemd unit's properties
// as systemctl show writes them (unit.go), the version of a package
// that dpkg or rpm says is installed, or what one fixed command of a
// host's tool writes: an nftables table, sshd's effective settings or the
// audit rules (tool.go), the pools zpool says are not healthy and a
// dataset's property as zfs gets it (zfs.go), what needrestart finds,
// the journal's boots, systemd's own properties or a network interface's
// features (hoststate.go), or ufw's rules and a fail2ban jail's status,
// parsed into JSON (ufw.go, fail2ban.go). It has
// no render and no predict, since a host has no source to render and no
// dry run, and it reports no reconciler, since nothing applies a host's
// files (#23).
//
// The plugin runs the system's ssh, so ~/.ssh/config, ProxyJump, the agent
// and known_hosts work as the user set them up, and refuses a host key ssh
// does not know (ssh.go). It never runs text the config writes: every
// remote command is one fixed script that reads a file or stats it,
// handed the path as its argument and quoted, one that expands a pattern
// handed the same way as data, or one that runs
// systemctl show, handed the unit and its properties alike (unit.go), or
// one that runs a tool's command the plugin builds from words it checked
// (tool.go), and it takes an answer only behind the script's mark
// (spec.go). A file named with sudo is read through exactly sudo -n -u
// root cat -- <path>, a tool's command named with sudo runs as sudo -n -u
// root <program> <arguments>, and nothing else runs through sudo; a sudo
// that refuses or would prompt is a gap. A path or a sysctl key that a
// shell could read as syntax, and a destination whose user or host
// could reach a program as an option, are refused before ssh starts.
package baremetal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name.
const Name = "baremetal"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-baremetal/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// Env are the variables the read needs, which describe names and errata
// passes to the read alone (ADR 0023): HOME, the home directory ssh's
// ProxyCommand and the programs it starts find the user's files under,
// and SSH_AUTH_SOCK, the agent's socket, which holds the user's keys.
// errata passes no PATH, so the plugin starts ssh by its absolute path.
var Env = []string{"HOME", "SSH_AUTH_SOCK"}

// Main runs the plugin: it reads one request from stdin, writes the reply
// to stdout, and returns the process's exit status. A request it cannot
// answer is reported on stderr with status 2.
func Main(stdin io.Reader, stdout, stderr io.Writer) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = Respond(context.Background(), request); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-baremetal:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. The plugin
// speaks protocols 4 and 7, provides read and answers a spec request
// (docs/plugin-protocol.md). An error is a request the plugin cannot
// answer, such as one that breaks the protocol or asks for an operation
// it does not provide; a host it cannot read is a reply with an error or
// a gap.
func Respond(ctx context.Context, request []byte) ([]byte, error) {
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(request, &head); err != nil {
		return nil, fmt.Errorf("the request is no JSON object: %w", err)
	}
	switch head.Op {
	case wire.OpDescribe:
		return describe(request)
	case wire.OpSpec:
		var req wire.SpecRequest
		if err := decode(request, &req, &req.Protocol); err != nil {
			return nil, err
		}
		return json.Marshal(Specs(req))
	case wire.OpRead:
		var req wire.ProviderRequest
		if err := decode(request, &req, &req.Protocol); err != nil {
			return nil, err
		}
		return json.Marshal(Read(ctx, req))
	}
	return nil, fmt.Errorf("the request's op is %s, none of %s, %s and %s", strconv.Quote(head.Op), wire.OpDescribe, wire.OpSpec, wire.OpRead)
}

// speaks are the versions of the protocol the plugin speaks, lowest first:
// 4, whose spec request lets it refuse at load an object it would not
// read, and 7, whose read reply marks the values it cannot read for sure
// (marks.go). Every request and reply of 7 is 4's but for that mark.
var speaks = []int{wire.Protocol4, wire.Protocol7}

// describe replies to a describe request: the newest version of speaks
// that errata offers, with read and the variables it needs, else the
// versions the plugin speaks.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	chosen := 0
	for _, v := range speaks {
		if slices.Contains(req.Protocols, v) {
			chosen = v
		}
	}
	if chosen == 0 {
		return json.Marshal(wire.Version{Protocols: speaks, Name: Name, Version: Version})
	}
	return json.Marshal(wire.DescribeReply{Protocol: chosen, Name: Name, Version: Version, Operations: []string{wire.OpRead}, Env: Env})
}

// decode reads request into req, whose protocol member is protocol, and
// refuses one in a version the plugin does not speak.
func decode(request []byte, req any, protocol *int) error {
	if err := wire.Decode(request, req); err != nil {
		return err
	}
	if !slices.Contains(speaks, *protocol) {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-baremetal speaks %d and %d", *protocol, wire.Protocol4, wire.Protocol7)
	}
	return nil
}

// Specs answers a spec request: for each entry, the error of an object
// the plugin would not read, or one it would not read under the entry's
// reader (readBy), or the paths its read reads as root, none in this
// release.
func Specs(req wire.SpecRequest) wire.SpecReply {
	out := wire.SpecReply{Specs: make([]wire.SpecResult, len(req.Entries))}
	for i, e := range req.Entries {
		s, err := ParseSpec(e.Object)
		if err == nil {
			err = s.readBy(e.Reader)
		}
		if err != nil {
			msg := err.Error()
			out.Specs[i] = wire.SpecResult{Error: &msg}
			continue
		}
		out.Specs[i] = wire.SpecResult{Root: s.root()}
	}
	return out
}

// Read answers a read request: the file its spec names on its host, as one
// file under the path without its leading /, or a glob's files, no file when
// nothing is at the path (ADR 0006), a gap when the host cannot be reached
// or the ssh user may not read the file, or an error. A spec it does not read is an
// error before ssh starts. A reply of protocol 7 marks the fields a
// document writes without reading them for sure (notLiteral).
func Read(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply {
	spec, err := ParseSpec(req.Spec)
	if err != nil {
		return errorReply(err)
	}
	spec.marks = req.Protocol >= wire.Protocol7
	files, gap, err := fetch(ctx, spec, req.MaxBytes)
	switch {
	case gap != "":
		return wire.ProviderReply{Gap: &gap}
	case err != nil:
		return errorReply(err)
	}
	if !spec.marks {
		return wire.ProviderReply{Files: files}
	}
	return wire.ProviderReply{Files: files, NotLiteral: notLiteral(spec, files)}
}

// errorReply is a reply with err's message.
func errorReply(err error) wire.ProviderReply {
	msg := err.Error()
	return wire.ProviderReply{Error: &msg}
}
