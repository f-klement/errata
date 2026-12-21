package truenas

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// Spec is what one read names, as a live entry's object writes it: Host,
// the middleware's host name or address with an optional port, which the
// read reaches at wss://<Host>/api/current; User, the user the API key is
// bound to, which auth.login_ex takes beside the key; Method, a method of
// the read list (methods.go); and Pin, sha256: and the 64 lower case hex
// digits of the sha256 of the host's leaf certificate in DER. Those four
// are required. A query method also takes Filters and Options, its query
// filters and options as JSON, which the read sends as the method's
// params (query.go).
type Spec struct {
	Host    string          `json:"host"`
	User    string          `json:"user"`
	Method  string          `json:"method"`
	Pin     string          `json:"pin"`
	Filters json.RawMessage `json:"filters,omitempty"`
	Options json.RawMessage `json:"options,omitempty"`

	// pin is Pin's digest, 32 bytes.
	pin []byte
}

// pinPrefix opens a pin: the only digest this release takes.
const pinPrefix = "sha256:"

// The patterns a host and a user are held to: a DNS name or an IPv4
// address, or an IPv6 address in brackets, then an optional port; and a
// user name as TrueNAS takes one. Neither holds /, @, ?, # or a space, so
// neither can move the request to another path or host.
var (
	hostPattern = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*|\[[0-9A-Fa-f:.]{2,45}\])(?::([0-9]{1,5}))?$`)
	userPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
	pinPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// maxHost bounds a host as DNS bounds a name, with room for a port.
const maxHost = 253 + len(":65535")

// ParseSpec reads raw, a live entry's object, strictly: a JSON object of
// the keys of Spec, and no other key. It refuses a host, user, method,
// pin, filters or options it would not use, before any connection opens.
func ParseSpec(raw json.RawMessage) (Spec, error) {
	var s Spec
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return Spec{}, fmt.Errorf("the object is no TrueNAS read: %w", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return Spec{}, errors.New("the object is no TrueNAS read: more follows the object")
	}
	for _, check := range []func(*Spec) error{checkHost, checkUser, checkMethod, checkQuery, checkPin} {
		if err := check(&s); err != nil {
			return Spec{}, err
		}
	}
	return s, nil
}

// checkHost refuses a host that is empty, too long, or no host name or
// address with an optional port from 1 to 65535.
func checkHost(s *Spec) error {
	if s.Host == "" {
		return errors.New("host names no TrueNAS host; write its name or address as the certificate's pin was taken from it, such as nas1.example.org or nas1.example.org:8443")
	}
	m := hostPattern.FindStringSubmatch(s.Host)
	if len(s.Host) > maxHost || m == nil {
		return fmt.Errorf("host %s is no host name or address with an optional port; write it without a scheme, user or path, such as nas1.example.org", strconv.Quote(s.Host))
	}
	return checkHostParts(s, m[1])
}

// checkHostParts refuses a host the pattern took whose brackets hold no
// IPv6 address without a zone, or whose port, when it names one, is not
// from 1 to 65535.
func checkHostParts(s *Spec, port string) error {
	if strings.HasPrefix(s.Host, "[") {
		if a, err := netip.ParseAddr(s.hostname()); err != nil || !a.Is6() || a.Zone() != "" {
			return fmt.Errorf("host %s writes no IPv6 address in its brackets", strconv.Quote(s.Host))
		}
	}
	if port != "" {
		if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("host %s names port %s, which is not from 1 to 65535", strconv.Quote(s.Host), port)
		}
	}
	return nil
}

// checkUser refuses a user that is not a user name TrueNAS takes.
func checkUser(s *Spec) error {
	if !userPattern.MatchString(s.User) {
		return fmt.Errorf("user %s is no TrueNAS user name; write the read-only user the API key is bound to, such as errata", strconv.Quote(s.User))
	}
	return nil
}

// checkMethod refuses a method off the read list, naming the list.
func checkMethod(s *Spec) error {
	if !isMethod(s.Method) {
		return fmt.Errorf("method %s is not on errata-ext-truenas's list of read methods, which is %s; a method joins the list with a release of the plugin", strconv.Quote(s.Method), strings.Join(Methods, ", "))
	}
	return nil
}

// checkPin refuses a pin that is not sha256: and 64 lower case hex digits,
// and keeps its digest.
func checkPin(s *Spec) error {
	digits, ok := strings.CutPrefix(s.Pin, pinPrefix)
	if !ok || !pinPattern.MatchString(digits) {
		return fmt.Errorf("pin %s is no certificate pin; write sha256: and the 64 lower case hex digits of the sha256 of the host's certificate in DER, which openssl s_client -connect <host>:443 </dev/null | openssl x509 -outform der | sha256sum prints", strconv.Quote(s.Pin))
	}
	s.pin, _ = hex.DecodeString(digits)
	return nil
}

// jsonReader is the reader a method's result is read with.
const jsonReader = "json"

// readBy refuses reader, the key of an entry's reader, unless it is json:
// a read replies a JSON document whatever the host holds, so exists would
// always say true, and a reader of another format would not read its
// fields.
func readBy(reader string) error {
	if reader != jsonReader {
		return fmt.Errorf("a TrueNAS read replies the method's result as a JSON document whatever the host holds, which %s would not read as its fields; read it with json, such as json: {path: $}", reader)
	}
	return nil
}

// file is the path of the one file a read of s replies: the method and
// .json.
func (s Spec) file() string { return s.Method + ".json" }
