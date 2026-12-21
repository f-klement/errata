// Package truenastest is a fake TrueNAS middleware on the loopback for the
// tests of errata-ext-truenas: a TLS server, with the certificate of
// net/http/httptest, that serves the JSON-RPC 2.0 API over a websocket at
// /api/current, as TrueNAS 25.04 and later do. It answers auth.login_ex
// with one user's API key, and after the login each method it is given,
// whatever its params, recording the params of each call.
// Only test files import it, so no plugin links it.
package truenastest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"
)

// Middleware is a running fake: Host, its address as an object's host
// writes it, and Pin, its certificate's pin.
type Middleware struct {
	Host, Pin string

	user, key string
	mu        sync.Mutex
	results   map[string]string
	failures  map[string]string
	refuse    Refusal
	calls     []string
	params    []string
}

// Start runs a fake whose user user logs in with key, and whose methods
// answer results, each a method's result in JSON. The test stops it.
func Start(tb testing.TB, user, key string, results map[string]string) *Middleware {
	tb.Helper()
	m := &Middleware{user: user, key: key, results: results, failures: map[string]string{}}
	mux := http.NewServeMux()
	mux.Handle("/api/current", websocket.Server{Handler: m.serve})
	srv := httptest.NewTLSServer(mux)
	tb.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	m.Host = strings.TrimPrefix(srv.URL, "https://")
	m.Pin = "sha256:" + hex.EncodeToString(sum[:])
	return m
}

// Set makes method answer result, in JSON, from the next call on.
func (m *Middleware) Set(method, result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[method] = result
}

// Fail makes method fail with message, from the next call on, as the
// middleware fails a method it cannot answer.
func (m *Middleware) Fail(method, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[method] = message
}

// Refusal is the member a fake answers a login it refuses with,
// `"result":...` or `"error":...`, given the call's params as JSON and the
// API key they carry.
type Refusal func(params []byte, apiKey string) string

// Refuse makes a refused login answer with r's member, as a careless or
// hostile server might, in place of a result whose response_type is
// AUTH_ERR.
func (m *Middleware) Refuse(r Refusal) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refuse = r
}

// EchoParams makes a refused login answer with an error whose message
// echoes the call's params, key and all, as JSON writes them.
func (m *Middleware) EchoParams() {
	m.Refuse(func(params []byte, _ string) string {
		text, _ := json.Marshal("login refused for " + string(params))
		return `"error":{"code":13,"message":` + string(text) + `}`
	})
}

// Calls are the methods called since the fake started, in order.
func (m *Middleware) Calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}

// Params are the params of each call since the fake started, in order,
// each as JSON writes the list: the calls of Calls, one for one, with
// "[]" for a call that sent none.
func (m *Middleware) Params() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.params...)
}

// request is a JSON-RPC 2.0 call.
type request struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

// serve answers the calls of one websocket until it closes. Before each
// reply it sends a notification, which carries no id, as the middleware
// sends events.
func (m *Middleware) serve(ws *websocket.Conn) {
	in := false
	for {
		var msg []byte
		if websocket.Message.Receive(ws, &msg) != nil {
			return
		}
		var req request
		if json.Unmarshal(msg, &req) != nil {
			return
		}
		m.mu.Lock()
		m.calls = append(m.calls, req.Method)
		params, _ := json.Marshal(req.Params)
		if req.Params == nil {
			params = []byte("[]")
		}
		m.params = append(m.params, string(params))
		m.mu.Unlock()
		reply := m.answer(req, &in)
		if websocket.Message.Send(ws, `{"jsonrpc":"2.0","method":"notify_unsubscribed","params":{"collection":"x"}}`) != nil ||
			websocket.Message.Send(ws, `{"jsonrpc":"2.0","id":`+string(req.ID)+`,`+reply+`}`) != nil {
			return
		}
	}
}

// answer is the member of the reply to req, result or error; in says the
// session has logged in, which a login that succeeds sets.
func (m *Middleware) answer(req request, in *bool) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.Method == "auth.login_ex" {
		var p struct {
			Mechanism string `json:"mechanism"`
			Username  string `json:"username"`
			APIKey    string `json:"api_key"`
		}
		if len(req.Params) == 1 && json.Unmarshal(req.Params[0], &p) == nil && p.Mechanism == "API_KEY_PLAIN" && p.Username == m.user && p.APIKey == m.key {
			*in = true
			return `"result":{"response_type":"SUCCESS","authenticator":"LEVEL_1"}`
		}
		if m.refuse != nil {
			params, _ := json.Marshal(req.Params)
			return m.refuse(params, p.APIKey)
		}
		return `"result":{"response_type":"AUTH_ERR"}`
	}
	if !*in {
		return `"error":{"code":13,"message":"Not authenticated"}`
	}
	if msg, ok := m.failures[req.Method]; ok {
		text, _ := json.Marshal(msg)
		return `"error":{"code":22,"message":` + string(text) + `}`
	}
	if r, ok := m.results[req.Method]; ok {
		return `"result":` + r
	}
	return `"error":{"code":-32601,"message":"Method does not exist"}`
}
