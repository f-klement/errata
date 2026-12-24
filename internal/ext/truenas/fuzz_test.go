package truenas

import (
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever an object holds, one ParseSpec accepts calls a method of the
// read list, at a websocket URL whose host is the object's host and whose
// path is /api/current, so no host moves the call to another path or
// host; dials an address with a port from 1 to 65535; and holds a pin of
// 32 bytes, so VerifyConnection compares a whole sha256.
func FuzzParseSpec(f *testing.F) {
	f.Add("nas1.example.org", "errata", "system.version", pin)
	f.Add("[fd00::5]:8443", "a", "system.version", pin)
	f.Add("nas1/x?y#z", "a@b", "system.reboot", "sha256:")
	f.Add("10.0.0.5:0", "_", "system.version", strings.ToUpper(pin))
	f.Fuzz(func(t *testing.T, host, user, method, p string) {
		raw, err := json.Marshal(Spec{Host: host, User: user, Method: method, Pin: p})
		if err != nil {
			t.Skip()
		}
		s, err := ParseSpec(raw)
		if err != nil {
			return
		}
		if !isMethod(s.Method) || len(s.pin) != 32 {
			t.Errorf("ParseSpec(%s) took method %q and a pin of %d bytes", raw, s.Method, len(s.pin))
		}
		u, err := url.Parse(s.websocketConfig().Location.String())
		if err != nil || u.Host != s.Host || u.Path != apiPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			t.Errorf("ParseSpec(%s) took a host whose URL reads as %+v, %v", raw, u, err)
		}
		_, port, err := net.SplitHostPort(s.address())
		if n, perr := strconv.Atoi(port); err != nil || perr != nil || n < 1 || n > 65535 {
			t.Errorf("ParseSpec(%s) dials %q", raw, s.address())
		}
	})
}

// Whatever an entry of a spec request holds, the plugin's result for it is
// one errata reads: exactly one of root and error. An entry it takes is
// one ParseSpec takes under json, with root [].
func FuzzSpecs(f *testing.F) {
	f.Add("json", object("nas1", "system.version", pin))
	f.Add("exists", object("nas1", "system.version", pin))
	f.Add("json", `{"host":"nas1"}`)
	f.Fuzz(func(t *testing.T, reader, obj string) {
		req, err := json.Marshal(map[string]any{"protocol": 4, "op": "spec", "entries": []map[string]any{{"reader": reader, "object": json.RawMessage(obj)}}})
		if err != nil {
			t.Skip()
		}
		var sr wire.SpecRequest
		if wire.Decode(req, &sr) != nil {
			t.Skip()
		}
		b, err := json.Marshal(Specs(sr))
		if err != nil {
			t.Fatal(err)
		}
		var reply wire.SpecReply
		if err := wire.Decode(b, &reply); err != nil || len(reply.Specs) != 1 {
			t.Fatalf("a reply errata cannot read: %v: %s", err, b)
		}
		_, perr := ParseSpec(sr.Entries[0].Object)
		took := perr == nil && reader == jsonReader
		if r := reply.Specs[0]; took != (r.Error == nil) || (took && len(r.Root) != 0) {
			t.Errorf("Specs of %s under %s = %s, want it taken: %v", obj, reader, b, took)
		}
	})
}

// Whatever a message of the middleware holds, answer either passes it
// over, or is done with exactly one of a result that is JSON, the
// middleware's error with a message, and an error.
func FuzzAnswer(f *testing.F) {
	f.Add(`{"jsonrpc":"2.0","id":2,"result":"25.10.1"}`)
	f.Add(`{"jsonrpc":"2.0","id":2,"error":{"code":13,"message":"no"}}`)
	f.Add(`{"jsonrpc":"2.0","method":"collection_update","params":{}}`)
	f.Add(`{"id":2}`)
	f.Fuzz(func(t *testing.T, msg string) {
		result, rpcErr, done, err := answer([]byte(msg), 2)
		set := 0
		for _, b := range []bool{result != nil, rpcErr != nil, err != nil} {
			if b {
				set++
			}
		}
		switch {
		case !done && (result != nil || rpcErr != nil):
			t.Errorf("answer(%q) passed the message over with a result or an rpc error", msg)
		case done && set != 1:
			t.Errorf("answer(%q) is done with %d of result, rpc error and error", msg, set)
		case result != nil && !json.Valid(result):
			t.Errorf("answer(%q) took the result %q, which is no JSON", msg, result)
		case rpcErr != nil && rpcErr.Message == "":
			t.Errorf("answer(%q) took an rpc error with no message", msg)
		}
	})
}

// Whatever filters and options an object writes, from queryGen's draws
// among others, one ParseSpec accepts
// sends its method params the middleware reads as a query's: none for a
// method that is no query, and for a query a list of filters and an
// object of options, the options' keys among those a read takes.
func FuzzQueryParams(f *testing.F) {
	f.Add("tunable.query", `[["var","=","vm.swappiness"]]`, `{"select":["var"]}`)
	f.Add("cronjob.query", `[["OR",[["a","C^","b"],[["c","=",1],["d","!$","e"]]]]]`, `{"limit":5}`)
	f.Add("system.version", `[]`, ``)
	f.Add("container.query", `["OR",[]]`, `{"extend":"x"}`)
	g := newQueryGen(398)
	for range 16 {
		f.Add("cronjob.query", g.filters(), g.options())
	}
	f.Fuzz(func(t *testing.T, method, filters, opts string) {
		more := ""
		if filters != "" {
			more = `"filters":` + filters
		}
		if opts != "" {
			if more != "" {
				more += ","
			}
			more += `"options":` + opts
		}
		s, err := ParseSpec(json.RawMessage(queryObject("nas1", method, pin, more)))
		if err != nil {
			return
		}
		b, err := json.Marshal(s.params())
		if err != nil {
			t.Fatalf("the params of %s do not marshal: %v", more, err)
		}
		var params []json.RawMessage
		if err := json.Unmarshal(b, &params); err != nil {
			t.Fatalf("the params %s are no list: %v", b, err)
		}
		if !isQuery(s.Method) {
			if len(params) != 0 {
				t.Errorf("%s with %s is sent the params %s", s.Method, more, b)
			}
			return
		}
		var list []json.RawMessage
		var obj map[string]json.RawMessage
		if len(params) != 2 || json.Unmarshal(params[0], &list) != nil || json.Unmarshal(params[1], &obj) != nil || obj == nil {
			t.Fatalf("%s with %s is sent the params %s, no filter list and options", s.Method, more, b)
		}
		for k := range obj {
			if _, ok := options[k]; !ok {
				t.Errorf("%s with %s is sent the option %q", s.Method, more, k)
			}
		}
	})
}
