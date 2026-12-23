package baremetal

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// respond is the reply to request, failing the test on an error.
func respond(t *testing.T, request string) string {
	t.Helper()
	reply, err := Respond(t.Context(), []byte(request))
	if err != nil {
		t.Fatalf("Respond(%s): %v", request, err)
	}
	return string(reply)
}

// Describe chooses the newest of 4 and 7 that errata offers, with read
// alone, and names HOME and SSH_AUTH_SOCK, the read's variables, and lists
// 4 and 7 when errata offers neither: protocol 2 and 3 have no spec
// request, which refuses at load an object the plugin would not read.
// Planted breaks: Env naming PATH besides; operations naming render;
// protocol 2 chosen when offered; 4 chosen where 7 is offered.
func TestDescribeChoosesTheNewestProtocolWithRead(t *testing.T) {
	for offered, protocol := range map[string]string{"[1,2,3,4]": "4", "[1,2,3,4,5,6]": "4", "[1,2,3,4,5,6,7]": "7", "[7]": "7"} {
		if got, want := respond(t, `{"op":"describe","protocols":`+offered+`}`), `{"protocol":`+protocol+`,"name":"baremetal","version":"0.0.0-dev","operations":["read"],"env":["HOME","SSH_AUTH_SOCK"]}`; got != want {
			t.Errorf("describe offering %s = %s, want %s", offered, got, want)
		}
	}
	for _, offered := range []string{"[1]", "[1,2,3]", "[5,6]"} {
		if got, want := respond(t, `{"op":"describe","protocols":`+offered+`}`), `{"protocols":[4,7],"name":"baremetal","version":"0.0.0-dev"}`; got != want {
			t.Errorf("describe offering %s = %s, want %s", offered, got, want)
		}
	}
}

// A request the plugin cannot answer is Respond's error: an op it does
// not provide, a read or a spec request in another protocol than 4 or 7, a
// spec request that breaks the protocol, and no JSON at all.
func TestARequestThePluginDoesNotSpeakIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"protocol":4,"op":"render","spec":{},"files":[],"max_bytes":1}`:         "none of describe, spec and read",
		`{"protocol":2,"op":"read","spec":{"host":"a"},"files":[],"max_bytes":1}`: "speaks 4",
		`{"protocol":3,"op":"spec","entries":[]}`:                                 "speaks 4",
		`{"protocol":6,"op":"read","spec":{"host":"a"},"files":[],"max_bytes":1}`: "speaks 4 and 7",
		`{"protocol":4,"op":"spec","entries":[{"reader":"exists"}]}`:              `the member "object" is missing`,
		`not json`: "no JSON object",
	} {
		if _, err := Respond(t.Context(), []byte(req)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Respond(%s) = %v, want an error naming %q", req, err, want)
		}
	}
}

// A spec request is answered entry by entry, in order: the refusal of an
// object the plugin would not read, the same words a read of it gives, or
// of one it would not read under the entry's reader; and for an object it
// takes, root, the paths read as root: its file when it sets sudo, and
// [] otherwise. stat goes with exists and json alone, and exists with
// stat, unit, package or a glob alone.
// Planted breaks: readBy dropped; root left out of a taken entry; the
// results in another order; root not naming a sudo read's file.
func TestASpecRequestRefusesWhatTheReadWouldNotRead(t *testing.T) {
	var reply wire.SpecReply
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"regex","object":{"host":"nas1","kernel":"cmdline"}},` +
		`{"reader":"exists","object":{"host":"nas1","stat":"/etc/sudoers.d/x"}},` +
		`{"reader":"exists","object":{"host":"nas1","unit":"k3s.service","properties":["ActiveState"]}},` +
		`{"reader":"exists","object":{"host":"nas1","package":"telnetd"}},` +
		`{"reader":"text","object":{"host":"-oProxyCommand=x","kernel":"cmdline"}},` +
		`{"reader":"exists","object":{"host":"nas1","file":"/etc/sudoers.d/x"}},` +
		`{"reader":"exists","object":{"host":"nas1","kernel":"modules"}},` +
		`{"reader":"ini","object":{"host":"nas1","stat":"/etc/ssh/sshd_config"}},` +
		`{"reader":"ini","object":{"host":"nas1","file":"/etc/x","extra":1}},` +
		`{"reader":"ini","object":{"host":"nas1","file":"/etc/shadow","sudo":true}}]}`
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"",
		"",
		"",
		"",
		`host "-oProxyCommand=x" starts with -, which ssh would read as an option`,
		"exists asks whether a file is there, which stat asks without reading the file; write stat: /etc/sudoers.d/x, since a read of the file's bytes skips the rule when the ssh user may not read it, where exists says true",
		"write stat: /proc/modules",
		`stat /etc/ssh/sshd_config replies a JSON document, which ini would not read as its fields; read it with json, such as json: {path: mode}, or with exists`,
		`unknown field "extra"`,
		"/etc/shadow",
	}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		switch {
		case strings.HasPrefix(w, "/") && (r.Error != nil || !slices.Equal(r.Root, []string{w})):
			t.Errorf("entry %d: %+v, want root [%s]", i, r, w)
		case strings.HasPrefix(w, "/"):
		case w == "" && (r.Error != nil || r.Root == nil || len(r.Root) != 0):
			t.Errorf("entry %d: %+v, want root []", i, r)
		case w != "" && (r.Error == nil || !strings.Contains(*r.Error, w)):
			t.Errorf("entry %d: %+v, want an error naming %q", i, r, w)
		}
	}
}

// readReply is the reply Respond writes to a read of spec in protocol 4,
// decoded.
func readReply(t *testing.T, spec string, maxBytes int64) wire.ProviderReply {
	t.Helper()
	return readReplyIn(t, wire.Protocol4, spec, maxBytes)
}

// readReplyIn is the reply Respond writes to a read of spec in protocol,
// decoded.
func readReplyIn(t *testing.T, protocol int, spec string, maxBytes int64) wire.ProviderReply {
	t.Helper()
	req, err := json.Marshal(wire.ProviderRequest{Protocol: protocol, Op: wire.OpRead, Spec: json.RawMessage(spec), Files: []wire.File{}, MaxBytes: maxBytes})
	if err != nil {
		t.Fatal(err)
	}
	var r wire.ProviderReply
	if err := wire.Decode([]byte(respond(t, string(req))), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// Main writes Respond's reply with status 0, and a request it cannot
// answer on stderr with status 2 and nothing on stdout.
func TestMainRepliesOrFailsWithStatus2(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"describe","protocols":[4]}`), &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), `{"protocol":4,"name":"baremetal"`) {
		t.Errorf("describe: status %d, stdout %s, stderr %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Main(strings.NewReader(`{"op":"predict"}`), &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "errata-ext-baremetal: the request's op is \"predict\"") {
		t.Errorf("predict: status %d, stdout %s, stderr %s", code, out.String(), errOut.String())
	}
}
