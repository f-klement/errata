// Package truenas is the TrueNAS provider plugin, errata-ext-truenas. Its
// one operation, read, asks a TrueNAS host's middleware for the result of
// one read method of its JSON-RPC API, over a websocket at /api/current,
// and replies the result as one JSON file. The methods it calls are a
// fixed list in this package (methods.go), none of which changes state;
// an object that names another method is refused when the config loads,
// and the list grows only with a release of the plugin. It has no render
// and no predict, since a host's settings have no source to render and no
// dry run, and it reports no reconciler, since nothing applies them.
//
// The read logs in with an API key, which it takes from one variable of
// errata's environment, KeyEnv, and writes it nowhere itself: not in a
// reply, not in an error, not on stderr. A refused login is named by its
// code, or by a response_type auth.login_ex defines, never by the
// middleware's text (login); a key that holds whitespace or a control
// character is sent nowhere (keyGap); and every other message has the key
// taken out wherever it holds it whole, as it is or escaped (redact). A
// method's error after the login is the middleware's own text with only
// that taken out: a host that passed the pin and took the key could write
// part of it there. errata.lock records the variable's name alone, as it
// records baremetal's SSH_AUTH_SOCK. The host's certificate is checked
// against the pin the object writes, the sha256 of the leaf certificate's
// DER, and nothing else: a NAS commonly serves a self-signed certificate,
// so the chain is not judged, and there is no way to read without the pin
// (session.go).
//
// A host the read cannot reach, an unset key and a key the middleware
// refuses are gaps, which skip the rule: the run lacked the host. A
// certificate that does not match the pin, a host that answers in another
// protocol, and a method the middleware fails are errors, which make the
// rule unknown: the run reached something, and it was not what the
// config says.
package truenas

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name.
const Name = "truenas"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-truenas/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// KeyEnv is the variable that holds the API key the read logs in with,
// one bound to a read-only admin user. Its name starts with ERRATA_ so a
// key exported for another tool, which may hold write access, is never
// sent by mistake.
const KeyEnv = "ERRATA_TRUENAS_API_KEY"

// Env are the variables the read needs, which describe names and errata
// passes to the read alone (ADR 0023): KeyEnv, and nothing else.
var Env = []string{KeyEnv}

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
		fmt.Fprintln(stderr, "errata-ext-truenas:", redact(err.Error(), os.Getenv(KeyEnv)))
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. The plugin
// speaks protocol 4, provides read and answers a spec request
// (docs/plugin-protocol.md). An error is a request the plugin cannot
// answer; a host it cannot read is a reply with an error or a gap.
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

// describe replies to a describe request: protocol 4 with read and the
// variable it needs when errata offers 4, else the versions the plugin
// speaks. It speaks 4 alone, whose spec request refuses at load a method
// off the list.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if !slices.Contains(req.Protocols, wire.Protocol4) {
		return json.Marshal(wire.Version{Protocols: []int{wire.Protocol4}, Name: Name, Version: Version})
	}
	return json.Marshal(wire.DescribeReply{Protocol: wire.Protocol4, Name: Name, Version: Version, Operations: []string{wire.OpRead}, Env: Env})
}

// decode reads request into req, whose protocol member is protocol, and
// refuses one in another protocol than 4.
func decode(request []byte, req any, protocol *int) error {
	if err := wire.Decode(request, req); err != nil {
		return err
	}
	if *protocol != wire.Protocol4 {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-truenas speaks %d", *protocol, wire.Protocol4)
	}
	return nil
}

// Specs answers a spec request: for each entry, the error of an object
// the plugin would not read, or would not read under the entry's reader
// (readBy), or root [], since nothing it reads goes through sudo.
func Specs(req wire.SpecRequest) wire.SpecReply {
	out := wire.SpecReply{Specs: make([]wire.SpecResult, len(req.Entries))}
	for i, e := range req.Entries {
		_, err := ParseSpec(e.Object)
		if err == nil {
			err = readBy(e.Reader)
		}
		if err != nil {
			msg := err.Error()
			out.Specs[i] = wire.SpecResult{Error: &msg}
			continue
		}
		out.Specs[i] = wire.SpecResult{Root: []string{}}
	}
	return out
}

// Read answers a read request with the key in errata's environment.
func Read(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply {
	return read(ctx, req, os.Getenv(KeyEnv))
}

// read answers a read request with key: the method's result as one file,
// <method>.json, a gap when the key is unset, the host cannot be reached
// or the middleware refuses the key, or an error. A spec it does not read
// is an error before any connection opens. No message of the reply holds
// the key.
func read(ctx context.Context, req wire.ProviderRequest, key string) wire.ProviderReply {
	spec, err := ParseSpec(req.Spec)
	if err != nil {
		return errorReply(err, key)
	}
	if gap := keyGap(spec, key); gap != "" {
		return wire.ProviderReply{Gap: &gap}
	}
	result, gap, err := call(ctx, spec, key, req.MaxBytes)
	switch {
	case gap != "":
		gap = redact(gap, key)
		return wire.ProviderReply{Gap: &gap}
	case err != nil:
		return errorReply(err, key)
	}
	return wire.ProviderReply{Files: []wire.File{{Path: spec.file(), Data: result}}}
}

// keyGap says why the read sends key to spec's host not at all, or is ""
// when it may: the key is unset, or it holds whitespace or a control
// character, as a variable that kept the newline of the file or the
// command it was set from does. No API key holds either, and the read
// never sends a key the middleware would refuse and might echo. The gap
// says what the key holds in general terms, never the key.
func keyGap(spec Spec, key string) string {
	if key == "" {
		return KeyEnv + " is not set, so the read has no API key to log in to " + spec.Host + " with"
	}
	if strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return KeyEnv + " holds whitespace or a control character, such as a trailing newline, which no API key holds, so the read sends it to no host; set the variable to the key alone"
	}
	return ""
}

// errorReply is a reply with err's message, the key taken out of it.
func errorReply(err error, key string) wire.ProviderReply {
	msg := redact(err.Error(), key)
	return wire.ProviderReply{Error: &msg}
}
