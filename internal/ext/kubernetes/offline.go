package kubernetes

import (
	"errors"
	"net/http"
	"os"
)

// closedProxy is a proxy no request gets through: port 1 on the loopback
// address, where nothing listens.
const closedProxy = "http://127.0.0.1:1"

// errFetch is what every HTTP request of the process fails with once
// Offline has run.
var errFetch = errors.New("errata-ext-kubernetes fetches nothing: errata sends every file a render reads")

// refuse is a RoundTripper that refuses every request without a dial.
type refuse struct{}

// RoundTrip refuses req.
func (refuse) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return nil, errFetch
}

// Offline takes from the process what Helm and Kustomize would use to reach
// past their request, should a location get past the guards. Go's default
// transport refuses every request: Kustomize fetches a remote file with an
// http.Client of no transport of its own, which uses it, so no request is
// sent, to the loopback address included. PATH is emptied, so Kustomize
// finds no git to clone with. The HTTP proxy points at a closed port, so a
// client with a transport of its own that reads the proxy from the
// environment reaches no remote host; Go never proxies the loopback
// address, so that alone would not stop a request to it. errata starts the
// plugin with none of the variables; a plugin run by hand may have them.
func Offline() {
	http.DefaultTransport = refuse{}
	for k, v := range map[string]string{"PATH": "", "HTTP_PROXY": closedProxy, "HTTPS_PROXY": closedProxy, "NO_PROXY": "", "http_proxy": closedProxy, "https_proxy": closedProxy, "no_proxy": ""} {
		_ = os.Setenv(k, v)
	}
}
