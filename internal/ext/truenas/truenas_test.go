package truenas

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/ext/truenas/truenastest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The fake's user and key. The key is made up and long enough that no
// other text of a reply holds it by chance.
const (
	user = "errata"
	key  = "7-fakeKeyForTestsOnly0123456789abcdefghijklmnopqrstuvwxyzABCDEF"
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

// object is the object of a read of method from the fake m, under pin.
func object(host, method, pin string) string {
	return `{"host":"` + host + `","user":"` + user + `","method":"` + method + `","pin":"` + pin + `"}`
}

// readWith is the reply read writes for spec with k, at max_bytes 1 MiB.
func readWith(t *testing.T, spec, k string) wire.ProviderReply {
	t.Helper()
	return read(t.Context(), wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(spec), Files: []wire.File{}, MaxBytes: 1 << 20}, k)
}

// Describe chooses protocol 4 with read alone and names the key's
// variable, the read's one variable, when errata offers 4, and lists 4
// when it does not. Planted breaks: Env naming HOME besides; protocol 2
// chosen when offered.
func TestDescribeChoosesProtocol4WithReadAndTheKeysVariable(t *testing.T) {
	if got, want := respond(t, `{"op":"describe","protocols":[1,2,3,4,5]}`), `{"protocol":4,"name":"truenas","version":"0.0.0-dev","operations":["read"],"env":["ERRATA_TRUENAS_API_KEY"]}`; got != want {
		t.Errorf("describe offering [1..5] = %s, want %s", got, want)
	}
	if got, want := respond(t, `{"op":"describe","protocols":[1,2,3]}`), `{"protocols":[4],"name":"truenas","version":"0.0.0-dev"}`; got != want {
		t.Errorf("describe offering [1, 2, 3] = %s, want %s", got, want)
	}
}

// A request the plugin cannot answer is Respond's error.
func TestARequestThePluginDoesNotSpeakIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"protocol":4,"op":"render","spec":{},"files":[],"max_bytes":1}`:         "none of describe, spec and read",
		`{"protocol":2,"op":"read","spec":{"host":"a"},"files":[],"max_bytes":1}`: "speaks 4",
		`{"protocol":3,"op":"spec","entries":[]}`:                                 "speaks 4",
		`not json`: "no JSON object",
	} {
		if _, err := Respond(t.Context(), []byte(req)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Respond(%s) = %v, want an error naming %q", req, err, want)
		}
	}
}

// pin is a pin the tests' objects write where no connection is made.
var pin = "sha256:" + strings.Repeat("ab", 32)

// ParseSpec takes an object of the four keys, each well formed, and
// refuses any other, naming what is wrong. A method off the list is
// refused naming the list. Planted break: checkMethod taking any method.
func TestParseSpecRefusesWhatTheReadWouldNotUse(t *testing.T) {
	good := object("nas1.example.org", "system.version", pin)
	if s, err := ParseSpec(json.RawMessage(good)); err != nil || s.Host != "nas1.example.org" || len(s.pin) != 32 || s.pin[0] != 0xab {
		t.Fatalf("ParseSpec(%s) = %+v, %v", good, s, err)
	}
	for _, host := range []string{"nas1", "10.0.0.5:8443", "[fd00::5]:443", "[::1]"} {
		if _, err := ParseSpec(json.RawMessage(object(host, "system.version", pin))); err != nil {
			t.Errorf("host %s: %v", host, err)
		}
	}
	for spec, want := range map[string]string{
		object("nas1", "pool.dataset.delete", pin):                                                 `method "pool.dataset.delete" is not on errata-ext-truenas's list of read methods, which is system.version;`,
		object("", "system.version", pin):                                                          "host names no TrueNAS host",
		object("https://nas1", "system.version", pin):                                              `host "https://nas1" is no host name`,
		object("admin@nas1", "system.version", pin):                                                `host "admin@nas1" is no host name`,
		object("nas1/x", "system.version", pin):                                                    `host "nas1/x" is no host name`,
		object("[00]", "system.version", pin):                                                      "writes no IPv6 address in its brackets",
		object("[10.0.0.5]", "system.version", pin):                                                "writes no IPv6 address in its brackets",
		object("nas1:0", "system.version", pin):                                                    "names port 0, which is not from 1 to 65535",
		object("nas1:65536", "system.version", pin):                                                "names port 65536",
		object("-nas1", "system.version", pin):                                                     `host "-nas1" is no host name`,
		object(strings.Repeat("a", 260), "system.version", pin):                                    "is no host name",
		object("nas1", "system.version", strings.ToUpper(pin)):                                     "is no certificate pin",
		object("nas1", "system.version", "sha1:"+strings.Repeat("a", 40)):                          "is no certificate pin",
		object("nas1", "system.version", "sha256:"+strings.Repeat("a", 63)):                        "is no certificate pin",
		`{"host":"nas1","user":"a b","method":"system.version","pin":"` + pin + `"}`:               `user "a b" is no TrueNAS user name`,
		`{"host":"nas1","user":"","method":"system.version","pin":"` + pin + `"}`:                  `user "" is no TrueNAS user name`,
		`{"host":"nas1","method":"system.version","pin":"` + pin + `"}`:                            `user "" is no TrueNAS user name`,
		`{"host":"nas1","user":"e","method":"system.version","pin":"` + pin + `","insecure":true}`: `unknown field "insecure"`,
		`{"host":5}`:      "the object is no TrueNAS read",
		`{"host":"a"} {}`: "more follows the object",
	} {
		if _, err := ParseSpec(json.RawMessage(spec)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseSpec(%s) = %v, want an error naming %q", spec, err, want)
		}
	}
}

// A spec request is answered entry by entry, in order: the refusal of an
// object the plugin would not read, or of one it would not read under the
// entry's reader, json alone; and root [] for one it takes. Planted
// breaks: readBy dropped; the results in another order.
func TestASpecRequestRefusesAMethodOffTheListAndEveryReaderButJSON(t *testing.T) {
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"json","object":` + object("nas1", "system.version", pin) + `},` +
		`{"reader":"json","object":` + object("nas1", "system.reboot", pin) + `},` +
		`{"reader":"exists","object":` + object("nas1", "system.version", pin) + `},` +
		`{"reader":"regex","object":` + object("nas1", "system.version", pin) + `}]}`
	var reply wire.SpecReply
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{"", `method "system.reboot" is not on errata-ext-truenas's list of read methods, which is system.version`, "which exists would not read", "which regex would not read"}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		switch {
		case w == "" && (r.Error != nil || r.Root == nil || len(r.Root) != 0):
			t.Errorf("entry %d: %+v, want root []", i, r)
		case w != "" && (r.Error == nil || !strings.Contains(*r.Error, w)):
			t.Errorf("entry %d: %+v, want an error naming %q", i, r, w)
		}
	}
}

// The acceptance's read: over the fake middleware, the read logs in with
// the key and replies system.version's result as one file,
// system.version.json, passing over the notification the fake sends
// before each reply. Planted breaks: answer taking the notification as the
// reply; the login left out.
func TestAReadRepliesTheMethodsResultAsOneFile(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	r := readWith(t, object(m.Host, "system.version", m.Pin), key)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != "system.version.json" || string(r.Files[0].Data) != `"25.10.1"` {
		t.Fatalf("read = %+v", r)
	}
	if got := m.Calls(); !slices.Equal(got, []string{"auth.login_ex", "system.version"}) {
		t.Errorf("the fake was called with %q, want the login and then system.version", got)
	}
}

// A certificate that does not match the pin makes the rule unknown: an
// error naming the sha256 the host served, before the login is sent, so
// the key never reaches a host that is not the pinned one. Planted
// breaks: VerifyConnection accepting any certificate; the mismatch
// replied as a gap.
func TestACertificateOffThePinIsAnErrorAndSendsNoKey(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	r := readWith(t, object(m.Host, "system.version", pin), key)
	if r.Error == nil || r.Gap != nil || r.Files != nil || !strings.Contains(*r.Error, "which is not the pin") || !strings.Contains(*r.Error, m.Pin) {
		t.Fatalf("read under another pin = %+v, want an error naming the served sha256 %s", r, m.Pin)
	}
	if got := m.Calls(); len(got) != 0 {
		t.Errorf("the fake was called with %q, want no call", got)
	}
}

// A wrong key, an unset key and a host that cannot be reached skip the
// rule: each is a gap that says why. Planted breaks: a refused login
// replied as an error; a refused dial replied as an error.
func TestAWrongKeyAnUnsetKeyOrAnUnreachableHostIsAGap(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	closed := closedAddress(t)
	for name, c := range map[string]struct {
		spec, key, want string
	}{
		"wrong key":   {object(m.Host, "system.version", m.Pin), "7-notTheKey", `refused the API key of errata: "AUTH_ERR"`},
		"unset key":   {object(m.Host, "system.version", m.Pin), "", "ERRATA_TRUENAS_API_KEY is not set"},
		"unreachable": {object(closed, "system.version", m.Pin), key, "cannot reach " + closed},
	} {
		r := readWith(t, c.spec, c.key)
		if r.Gap == nil || r.Error != nil || r.Files != nil || !strings.Contains(*r.Gap, c.want) {
			t.Errorf("%s: read = %+v, want a gap naming %q", name, r, c.want)
		}
	}
}

// closedAddress is a loopback address where nothing listens.
func closedAddress(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// No reply, gap, error or stderr holds a run of 16 bytes of the key the
// read was given, whatever the middleware does with the key in its
// refusal of the login: echo the params as JSON escapes them, the key
// with a quote among them; echo part of the key; write part of it as the
// response_type. A key with whitespace or a control character is sent to
// no host, and the gap names the variable, not the key. Each row runs the
// whole plugin, through Main with the key in its variable. Planted
// breaks: the login's gap carrying the middleware's message; the
// response_type quoted whatever it is; keyGap taking any key.
func TestNoReplyHoldsTheKey(t *testing.T) {
	partial := func(_ []byte, apiKey string) string {
		text, _ := json.Marshal("login refused for " + apiKey[:len(apiKey)-1])
		return `"error":{"code":13,"message":` + string(text) + `}`
	}
	asResponseType := func(_ []byte, apiKey string) string {
		text, _ := json.Marshal(apiKey[1:])
		return `"result":{"response_type":` + string(text) + `}`
	}
	for name, c := range map[string]struct {
		key    string
		refuse truenastest.Refusal
		want   string
		sent   bool
	}{
		"echoed params":                       {key + "x", nil, "refused the login of errata with the error code 13", true},
		"echoed params of a key with a quote": {key + `"x`, nil, "refused the login of errata with the error code 13", true},
		"a partial echo":                      {key + "x", partial, "refused the login of errata with the error code 13", true},
		"the key as response_type":            {key + "x", asResponseType, "refused the API key of errata: a response_type auth.login_ex does not define", true},
		"a key with a trailing newline":       {key + "\n", nil, "ERRATA_TRUENAS_API_KEY holds whitespace or a control character", false},
		"a key with a space":                  {key[:32] + " " + key[32:], nil, "ERRATA_TRUENAS_API_KEY holds whitespace", false},
		"a key with an escape":                {key + "\x1b", nil, "ERRATA_TRUENAS_API_KEY holds whitespace or a control character", false},
	} {
		m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
		m.EchoParams()
		if c.refuse != nil {
			m.Refuse(c.refuse)
		}
		t.Setenv(KeyEnv, c.key)
		req, err := json.Marshal(wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(object(m.Host, "system.version", m.Pin)), Files: []wire.File{}, MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		code := Main(bytes.NewReader(req), &out, &errOut)
		var r wire.ProviderReply
		if err := json.Unmarshal(out.Bytes(), &r); err != nil || code != 0 || r.Gap == nil || !strings.Contains(*r.Gap, c.want) {
			t.Errorf("%s: status %d, reply %s, stderr %s; want a gap naming %q", name, code, out.String(), errOut.String(), c.want)
		}
		for what, text := range map[string]string{"stdout": out.String(), "stderr": errOut.String(), "gap": deref(r.Gap), "error": deref(r.Error)} {
			if run := keyRun(text, c.key); run != "" {
				t.Errorf("%s: the %s holds %q of the key: %s", name, what, run, text)
			}
		}
		if sent := slices.Contains(m.Calls(), "auth.login_ex"); sent != c.sent {
			t.Errorf("%s: the key was sent: %v, want %v", name, sent, c.sent)
		}
	}
}

// keyRun is the first run of 16 bytes of k that text holds, or "".
func keyRun(text, k string) string {
	for i := 0; i+16 <= len(k); i++ {
		if strings.Contains(text, k[i:i+16]) {
			return k[i : i+16]
		}
	}
	return ""
}

// deref is *s, or "" for nil.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// redact takes the key out of a message wherever it holds it whole: as
// it is, as JSON escapes it with and without the escape of <, > and &,
// and as Go quotes it, for keys each of those forms changes. Planted
// breaks: each form left out; the forms replaced shortest first.
func TestRedactTakesOutEveryFormTheKeyIsWrittenIn(t *testing.T) {
	for _, k := range []string{key, key + `"x`, key + "\n", key + "<&>", key + "\x01", key + "<\x01", key + "\xff", `\n` + key, key + "\u2028"} {
		var plain bytes.Buffer
		enc := json.NewEncoder(&plain)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(k); err != nil {
			t.Fatal(err)
		}
		escaped, err := json.Marshal(k)
		if err != nil {
			t.Fatal(err)
		}
		for form, want := range map[string]string{
			k:                                        "refused <ERRATA_TRUENAS_API_KEY> here",
			strings.TrimSuffix(plain.String(), "\n"): `refused "<ERRATA_TRUENAS_API_KEY>" here`,
			string(escaped):                          `refused "<ERRATA_TRUENAS_API_KEY>" here`,
			strconv.Quote(k):                         `refused "<ERRATA_TRUENAS_API_KEY>" here`,
		} {
			msg := "refused " + form + " here"
			if got := redact(msg, k); got != want {
				t.Errorf("redact(%q) = %q, want %q", msg, got, want)
			}
		}
	}
	if got := redact("no key here", ""); got != "no key here" {
		t.Errorf("redact with no key = %q", got)
	}
}

// A method the middleware fails, a result past max_bytes, and a host that
// serves no websocket at /api/current make the rule unknown. Planted
// break: the bound's check left out.
func TestAFailedMethodAnOversizedResultOrNoAPIIsAnError(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{})
	spec := object(m.Host, "system.version", m.Pin)
	r := readWith(t, spec, key)
	if r.Error == nil || r.Gap != nil || !strings.Contains(*r.Error, "failed system.version: Method does not exist (code -32601)") {
		t.Errorf("a method the middleware fails: %+v", r)
	}
	m.Set("system.version", `"`+strings.Repeat("9", 100)+`"`)
	req := wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(spec), Files: []wire.File{}, MaxBytes: 102 + int64(len("system.version.json")) - 1}
	if r := read(t.Context(), req, key); r.Error == nil || !strings.Contains(*r.Error, "is 102 bytes, more than the read's max_bytes of 120") {
		t.Errorf("a result a byte past max_bytes: %+v", r)
	}
	req.MaxBytes++
	if r := read(t.Context(), req, key); r.Error != nil || len(r.Files) != 1 {
		t.Errorf("a result at max_bytes: %+v", r)
	}
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	none := object(strings.TrimPrefix(srv.URL, "https://"), "system.version", "sha256:"+hex.EncodeToString(sum[:]))
	if r := readWith(t, none, key); r.Error == nil || r.Gap != nil || !strings.Contains(*r.Error, "opened no websocket at /api/current, where TrueNAS 25.04 and later serve the JSON-RPC API") {
		t.Errorf("a host with no API: %+v", r)
	}
}

// answer takes the reply to its call alone: a message of another id or of
// none is passed over, and a reply that breaks JSON-RPC 2.0 is an error.
// Planted break: the id's comparison left out.
func TestAnswerTakesTheReplyToItsCallAlone(t *testing.T) {
	for msg, want := range map[string]struct {
		result string
		rpc    string
		done   bool
		err    string
	}{
		`{"jsonrpc":"2.0","id":2,"result":"25.10.1"}`:                          {result: `"25.10.1"`, done: true},
		`{"jsonrpc":"2.0","id":2,"result":null}`:                               {result: `null`, done: true},
		`{"jsonrpc":"2.0","id":2,"error":{"code":13,"message":"no"}}`:          {rpc: "no (code 13)", done: true},
		`{"jsonrpc":"2.0","id":1,"result":"x"}`:                                {},
		`{"jsonrpc":"2.0","id":"2","result":"x"}`:                              {},
		`{"jsonrpc":"2.0","method":"collection_update","params":{}}`:           {},
		`{"jsonrpc":"2.0","id":2}`:                                             {done: true, err: "both result and error, or neither"},
		`{"jsonrpc":"2.0","id":2,"result":1,"error":{"code":1,"message":"x"}}`: {done: true, err: "both result and error, or neither"},
		`{"jsonrpc":"2.0","id":2,"error":{"code":1}}`:                          {done: true, err: "no JSON-RPC error object"},
		`[1]`: {err: "no JSON object"},
	} {
		result, rpcErr, done, err := answer([]byte(msg), 2)
		gotRPC := ""
		if rpcErr != nil {
			gotRPC = rpcErr.String()
		}
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if string(result) != want.result || gotRPC != want.rpc || done != want.done || !strings.Contains(gotErr, want.err) || (want.err == "") != (err == nil) {
			t.Errorf("answer(%s) = %s, %q, %v, %v; want %+v", msg, result, gotRPC, done, err, want)
		}
	}
}

// The frame bound is max_bytes and the envelope's room, and never
// overflows an int.
func TestFrameLimitHoldsTheEnvelopeAndNoMore(t *testing.T) {
	if got := frameLimit(100); got != 100+frameRoom {
		t.Errorf("frameLimit(100) = %d", got)
	}
	if got := frameLimit(1 << 62); got <= 0 {
		t.Errorf("frameLimit(1<<62) = %d, which overflowed", got)
	}
}

// Main writes Respond's reply with status 0, and a request it cannot
// answer on stderr with status 2 and nothing on stdout.
func TestMainRepliesOrFailsWithStatus2(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"describe","protocols":[4]}`), &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), `{"protocol":4,"name":"truenas"`) {
		t.Errorf("describe: status %d, stdout %s, stderr %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Main(strings.NewReader(`{"op":"predict"}`), &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "errata-ext-truenas: the request's op is \"predict\"") {
		t.Errorf("predict: status %d, stdout %s, stderr %s", code, out.String(), errOut.String())
	}
}

// Read takes the key from its variable: a read through Respond with the
// variable set logs in and replies the result.
func TestReadTakesTheKeyFromItsVariable(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	t.Setenv(KeyEnv, key)
	req, err := json.Marshal(wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(object(m.Host, "system.version", m.Pin)), Files: []wire.File{}, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var r wire.ProviderReply
	if err := wire.Decode([]byte(respond(t, string(req))), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Files) != 1 || string(r.Files[0].Data) != `"25.10.1"` {
		t.Errorf("read = %+v", r)
	}
}
