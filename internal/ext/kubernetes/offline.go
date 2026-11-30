package kubernetes

import "os"

// closedProxy is a proxy no request gets through: port 1 on the loopback
// address, where nothing listens.
const closedProxy = "http://127.0.0.1:1"

// Offline takes from the process what Kustomize would use to reach past its
// request, should a location get past checkKustomizations: PATH, so
// Kustomize finds no git to clone with, and the HTTP proxy, which Go's
// default transport reads once, at its first request, so every remote
// file Kustomize would fetch goes to a closed port. errata starts the
// plugin with neither variable; a plugin run by hand may have both.
func Offline() {
	for k, v := range map[string]string{"PATH": "", "HTTP_PROXY": closedProxy, "HTTPS_PROXY": closedProxy, "NO_PROXY": "", "http_proxy": closedProxy, "https_proxy": closedProxy, "no_proxy": ""} {
		_ = os.Setenv(k, v)
	}
}
