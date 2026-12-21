package truenas

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// apiPath is where the middleware serves its JSON-RPC 2.0 API over a
// websocket, from TrueNAS 25.04 on.
const apiPath = "/api/current"

// The bounds of a read: the whole read, a fifth of it to open the
// connection, and the messages the read passes over while it waits for a
// reply, such as event notifications. The read finishes well inside the
// 60 s errata gives it.
const (
	readTimeout = 50 * time.Second
	dialTimeout = 10 * time.Second
	maxSkipped  = 64
)

// frameRoom is what a reply's frame may hold beyond max_bytes: the
// JSON-RPC envelope around the result.
const frameRoom = 1 << 10

// pinError is a certificate that does not match the entry's pin: got is
// the sha256 of the leaf the host served, in hex, or "" when it served
// none.
type pinError struct {
	host, got string
}

func (e *pinError) Error() string {
	if e.got == "" {
		return e.host + " served no certificate, so it cannot match the pin"
	}
	return fmt.Sprintf("the certificate %s served has the sha256 %s%s, which is not the pin; if the host's certificate was replaced, check the new one and write its pin", e.host, pinPrefix, e.got)
}

// call opens a session with s's host, logs in as s.User with key, and
// returns the result of s.Method, at most maxBytes with the file's path.
// gap says why the host could not be read at all: it cannot be reached,
// or the middleware refused the key. err is anything else, which makes the
// rule unknown: a certificate off the pin, a host that is no TrueNAS
// middleware, or a method the middleware failed.
func call(ctx context.Context, s Spec, key string, maxBytes int64) (result json.RawMessage, gap string, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	d := net.Dialer{Timeout: dialTimeout}
	raw, err := d.DialContext(ctx, "tcp", s.address())
	if err != nil {
		return nil, fmt.Sprintf("cannot reach %s: %v", s.Host, err), nil
	}
	defer raw.Close()
	ws, err := open(ctx, s, raw)
	if err != nil {
		return nil, "", err
	}
	ws.MaxPayloadBytes = frameLimit(maxBytes)
	c := &session{ws: ws}
	if gap, err := c.login(s, key); gap != "" || err != nil {
		return nil, gap, err
	}
	return c.fetch(s, maxBytes)
}

// open speaks TLS over raw, the connection to s's host, under the read's
// deadline, checks the certificate against the pin, and opens the
// websocket at apiPath. A certificate off the pin is the pinError itself.
func open(ctx context.Context, s Spec, raw net.Conn) (*websocket.Conn, error) {
	if deadline, ok := ctx.Deadline(); ok {
		if err := raw.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	conn := tls.Client(raw, s.tlsConfig())
	if err := conn.HandshakeContext(ctx); err != nil {
		if pe := (*pinError)(nil); errors.As(err, &pe) {
			return nil, pe
		}
		return nil, fmt.Errorf("the TLS handshake with %s failed: %w", s.Host, err)
	}
	ws, err := websocket.NewClient(s.websocketConfig(), conn)
	if err != nil {
		return nil, fmt.Errorf("%s opened no websocket at %s, where TrueNAS 25.04 and later serve the JSON-RPC API: %w", s.Host, apiPath, err)
	}
	return ws, nil
}

// fetch calls s.Method with its params on a session that has logged in,
// and returns its result, at most maxBytes with the file's path; a method
// the middleware fails is an error.
func (c *session) fetch(s Spec, maxBytes int64) (json.RawMessage, string, error) {
	result, rpcErr, err := c.call(s.Method, s.params())
	switch {
	case err != nil:
		return nil, "", err
	case rpcErr != nil:
		return nil, "", fmt.Errorf("the middleware of %s failed %s: %s", s.Host, s.Method, rpcErr)
	case int64(len(result)+len(s.file())) > maxBytes:
		return nil, "", fmt.Errorf("the result of %s is %d bytes, more than the read's max_bytes of %d", s.Method, len(result), maxBytes)
	}
	return result, "", nil
}

// frameLimit is the largest frame a read takes: max_bytes and the room of
// the envelope, within an int.
func frameLimit(maxBytes int64) int {
	const most = int64(^uint(0)>>1) - frameRoom
	return int(min(maxBytes, most) + frameRoom)
}

// address is where s's host listens: its host and port, 443 when it
// names none.
func (s Spec) address() string {
	if _, _, err := net.SplitHostPort(s.Host); err == nil {
		return s.Host
	}
	return s.Host + ":443"
}

// hostname is s's host without its port or brackets.
func (s Spec) hostname() string {
	h := s.Host
	if name, _, err := net.SplitHostPort(h); err == nil {
		h = name
	}
	return strings.Trim(h, "[]")
}

// tlsConfig checks the host's certificate against the pin alone: the
// chain is not judged, since a NAS commonly serves a certificate it
// signed itself, and VerifyConnection refuses every certificate whose
// sha256 is not the pin, so no connection goes on without it.
func (s Spec) tlsConfig() *tls.Config {
	return &tls.Config{
		ServerName:         s.hostname(),
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // the pin is the verification: VerifyConnection refuses every certificate but the pinned one
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return &pinError{host: s.Host}
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if !bytes.Equal(sum[:], s.pin) {
				return &pinError{host: s.Host, got: hex.EncodeToString(sum[:])}
			}
			return nil
		},
	}
}

// websocketConfig is the handshake of the websocket at apiPath on s's host.
func (s Spec) websocketConfig() *websocket.Config {
	return &websocket.Config{
		Location: &url.URL{Scheme: "wss", Host: s.Host, Path: apiPath},
		Origin:   &url.URL{Scheme: "https", Host: s.Host},
		Version:  websocket.ProtocolVersionHybi13,
		Header:   http.Header{},
	}
}

// session is one websocket to the middleware, and the id of its last call.
type session struct {
	ws *websocket.Conn
	id int
}

// login logs in with auth.login_ex as s.User with key. A middleware that
// refuses the call or answers anything but SUCCESS refused the key, which
// is a gap: the run lacked access to the host. The gap names the refusal
// by its code, or by its response_type when that is one auth.login_ex
// defines, and never carries the middleware's own text: the login's params
// hold the key, and a middleware may echo them in any form, whole or in
// part, which no redaction can be sure to find.
func (c *session) login(s Spec, key string) (gap string, err error) {
	params := []any{map[string]string{"mechanism": "API_KEY_PLAIN", "username": s.User, "api_key": key}}
	result, rpcErr, err := c.call("auth.login_ex", params)
	if err != nil {
		return "", err
	}
	if rpcErr != nil {
		return fmt.Sprintf("the middleware of %s refused the login of %s with the error code %d", s.Host, s.User, rpcErr.Code), nil
	}
	var reply struct {
		ResponseType string `json:"response_type"`
	}
	if err := json.Unmarshal(result, &reply); err != nil {
		return "", fmt.Errorf("the middleware of %s answered the login with no auth.login_ex result: %w", s.Host, err)
	}
	if reply.ResponseType != "SUCCESS" {
		return fmt.Sprintf("the middleware of %s refused the API key of %s: %s", s.Host, s.User, responseType(reply.ResponseType)), nil
	}
	return "", nil
}

// responseType names t, the response_type of a login the middleware
// refused: one that auth.login_ex defines as itself, quoted, and any other
// in general terms, since a middleware may write anything there, the key
// it was sent among it.
func responseType(t string) string {
	switch t {
	case "AUTH_ERR", "EXPIRED", "OTP_REQUIRED", "REDIRECT":
		return strconv.Quote(t)
	}
	return "a response_type auth.login_ex does not define"
}

// call sends one JSON-RPC 2.0 call of method with params and waits for
// its reply: the result, or the middleware's error, passing over at most
// maxSkipped messages that are not the reply. Each message is one frame,
// as the middleware sends it; x/net/websocket reads a frame, not a
// fragmented message.
func (c *session) call(method string, params any) (json.RawMessage, *rpcError, error) {
	c.id++
	msg, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", c.id, method, params})
	if err != nil {
		return nil, nil, err
	}
	if err := websocket.Message.Send(c.ws, string(msg)); err != nil {
		return nil, nil, fmt.Errorf("sending %s: %w", method, err)
	}
	for range maxSkipped + 1 {
		var in []byte
		if err := websocket.Message.Receive(c.ws, &in); err != nil {
			return nil, nil, fmt.Errorf("waiting for the reply to %s: %w", method, err)
		}
		result, rpcErr, done, err := answer(in, c.id)
		if err != nil {
			return nil, nil, fmt.Errorf("the reply to %s: %w", method, err)
		}
		if done {
			return result, rpcErr, nil
		}
	}
	return nil, nil, fmt.Errorf("the middleware sent %d messages and none answered %s", maxSkipped+1, method)
}

// rpcError is a JSON-RPC error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) String() string {
	return fmt.Sprintf("%s (code %d)", e.Message, e.Code)
}

// answer reads msg, one message of the middleware, as the reply to the
// call whose id is id. done is false for a message that is not that
// reply, such as a notification, which carries no id. A reply holds
// exactly one of result and error; err is a message that is no JSON
// object, or a reply that breaks JSON-RPC 2.0.
func answer(msg []byte, id int) (result json.RawMessage, rpcErr *rpcError, done bool, err error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(msg, &m); err != nil {
		return nil, nil, false, fmt.Errorf("the middleware sent no JSON object: %w", err)
	}
	if !answers(m["id"], id) {
		return nil, nil, false, nil
	}
	r, hasResult := m["result"]
	e, hasError := m["error"]
	switch {
	case hasResult == hasError:
		return nil, nil, true, errors.New("the reply holds both result and error, or neither")
	case hasError:
		var re rpcError
		if err := json.Unmarshal(e, &re); err != nil || re.Message == "" {
			return nil, nil, true, errors.New("the reply's error is no JSON-RPC error object with a message")
		}
		return nil, &re, true, nil
	}
	return r, nil, true, nil
}

// answers reports whether raw, a message's id, is the number id; a
// message with no id, or another, answers another call or none.
func answers(raw json.RawMessage, id int) bool {
	var got int
	return raw != nil && json.Unmarshal(raw, &got) == nil && got == id
}

// redact is s with the key replaced by the variable's name wherever s
// holds it whole in a form the plugin writes a string in: as it is, as
// JSON escapes it (with and without the escape of <, > and &), and as Go
// quotes it. A message that holds only part of the key keeps that part,
// so a text the middleware wrote around the key, as its refusal of the
// login, never goes into a message (login).
func redact(s, key string) string {
	if key == "" {
		return s
	}
	for _, form := range keyForms(key) {
		s = strings.ReplaceAll(s, form, "<"+KeyEnv+">")
	}
	return s
}

// keyForms are the forms of key that redact replaces, the longest first:
// a form may hold a shorter one, as Go's quotes of a key that starts with
// a backslash and n hold the key itself, and replacing the shorter first
// would leave the rest of the longer in the message.
func keyForms(key string) []string {
	var plain strings.Builder
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(key) // a string always encodes
	escaped, _ := json.Marshal(key)
	forms := []string{key, unquote(strings.TrimSuffix(plain.String(), "\n")), unquote(string(escaped)), unquote(strconv.Quote(key))}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return forms
}

// unquote is q, a quoted string, without its quotes.
func unquote(q string) string {
	return q[1 : len(q)-1]
}
