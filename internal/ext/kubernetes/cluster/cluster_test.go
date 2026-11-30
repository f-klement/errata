package cluster

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
)

// widgets is a custom resource, which the Mapper finds from discovery as
// it finds a built in one.
var widgets = clustertest.Resource{Group: "example.com", Version: "v1", Kind: "Widget", Plural: "widgets", Namespaced: true}

// noKubeconfig sets the environment client-go's loading rules read to
// name no kubeconfig and no service account.
func noKubeconfig(t *testing.T) {
	t.Helper()
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
}

// connectTo connects through a kubeconfig that names s.
func connectTo(t *testing.T, s *clustertest.Server) (*Client, error) {
	t.Helper()
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return Connect(t.Context(), ReadOnly)
}

// The variables the plugin names are those client-go's loading rules read,
// and none of them is one errata refuses a plugin. Planted break: GITHUB_TOKEN
// added to Env.
func TestEnvIsWhatTheLoadingRulesRead(t *testing.T) {
	for _, want := range []string{"KUBECONFIG", "HOME", "KUBERNETES_SERVICE_HOST"} {
		if !strings.Contains(" "+strings.Join(Env, " ")+" ", " "+want+" ") {
			t.Errorf("Env %v lacks %s", Env, want)
		}
	}
	for _, n := range Env {
		if strings.EqualFold(n, "GITHUB_TOKEN") || strings.EqualFold(n, "ERRATA_PLUGIN_SOURCE") {
			t.Errorf("Env names %s, errata's own", n)
		}
	}
}

// With no kubeconfig and no service account there is no cluster, which is
// Unreached, the gap, and no error of the kubeconfig. Planted break:
// Connect returning the empty config's error as it is.
func TestNoKubeconfigIsUnreached(t *testing.T) {
	noKubeconfig(t)
	_, err := Connect(t.Context(), ReadOnly)
	var u *Unreached
	if !errors.As(err, &u) || !strings.Contains(u.Why, "no cluster") {
		t.Fatalf("err %v, want Unreached naming no cluster", err)
	}
}

// A kubeconfig that does not parse is an error, not a gap: there is a
// kubeconfig, and it is wrong. Planted break: every error of the
// kubeconfig made Unreached.
func TestABrokenKubeconfigIsAnError(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	p := s.Kubeconfig(t)
	t.Setenv("KUBECONFIG", p)
	writeFile(t, p, "current-context: [")
	_, err := Connect(t.Context(), ReadOnly)
	var u *Unreached
	if err == nil || errors.As(err, &u) || !strings.Contains(err.Error(), "kubeconfig") {
		t.Fatalf("err %v, want an error of the kubeconfig that is not Unreached", err)
	}
}

// The Mapper is built from the cluster's discovery, aggregated as servers
// since 1.30 serve it or legacy as older ones do, so a custom resource maps
// as a built in kind does, by kind alone or with its apiVersion. Planted
// breaks: servesKind matching no kind; Mapping ignoring apiVersion's group;
// clustertest answering legacy discovery whatever the client asks.
func TestTheMapperReadsDiscovery(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		s := clustertest.New(t, clustertest.ConfigMaps, clustertest.Deployments, widgets)
		if legacy {
			s.LegacyDiscovery()
		}
		c, err := connectTo(t, s)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			apiVersion, kind string
			want             schema.GroupVersionResource
		}{
			{"", "Widget", schema.GroupVersionResource{Group: "example.com", Version: "v1", Resource: "widgets"}},
			{"example.com/v1", "Widget", schema.GroupVersionResource{Group: "example.com", Version: "v1", Resource: "widgets"}},
			{"", "Deployment", schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}},
			{"v1", "ConfigMap", schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}},
		} {
			m, err := c.Mapping(tc.apiVersion, tc.kind)
			if err != nil || m.Resource != tc.want {
				t.Errorf("legacy %v: Mapping(%q, %q) = %v, %v; want %v", legacy, tc.apiVersion, tc.kind, m, err, tc.want)
			}
		}
		if _, err := c.Mapping("apps/v1", "Widget"); err == nil {
			t.Errorf("legacy %v: Mapping(apps/v1, Widget) found a mapping in a group that serves no Widget", legacy)
		}
		if _, err := c.Mapping("", "Gadget"); err == nil || !strings.Contains(err.Error(), "serves no kind Gadget") {
			t.Errorf("legacy %v: Mapping of a kind no group serves: %v", legacy, err)
		}
		// Aggregated discovery is two requests, /api and /apis; legacy
		// discovery asks each group version for its resources too.
		perVersion := slices.ContainsFunc(s.Requests(), func(r string) bool { return strings.HasPrefix(r, "GET /apis/apps/v1?") })
		if perVersion != legacy {
			t.Errorf("legacy %v: a request of /apis/apps/v1 %v, in %v", legacy, perVersion, s.Requests())
		}
	}
}

// A group whose discovery failed, such as an aggregated API that is down,
// could serve any kind, so a kind with no apiVersion is refused, naming
// that group, rather than read from the group that answered; with its
// apiVersion it maps as before. Planted breaks: connect dropping the
// failed groups; Mapping not looking at them.
func TestAFailedGroupRefusesAKindAlone(t *testing.T) {
	other := clustertest.Resource{Group: "extensions.example", Version: "v1", Kind: "Deployment", Plural: "deployments", Namespaced: true}
	for _, legacy := range []bool{false, true} {
		s := clustertest.New(t, clustertest.Deployments, other)
		s.FailPath("/apis/extensions.example/v1", http.StatusServiceUnavailable)
		if legacy {
			s.LegacyDiscovery()
		}
		c, err := connectTo(t, s)
		if err != nil {
			t.Fatalf("legacy %v: %v", legacy, err)
		}
		for _, kind := range []string{"Deployment", "Gadget"} {
			_, err := c.Mapping("", kind)
			if err == nil || !strings.Contains(err.Error(), "extensions.example") || !strings.Contains(err.Error(), "object.apiVersion") || strings.Contains(err.Error(), "serves no kind") {
				t.Errorf("legacy %v: Mapping(\"\", %s) err %v, want a refusal naming extensions.example and object.apiVersion", legacy, kind, err)
			}
		}
		if m, err := c.Mapping("apps/v1", "Deployment"); err != nil || m.Resource.Group != "apps" {
			t.Errorf("legacy %v: Mapping(apps/v1, Deployment) = %v, %v", legacy, m, err)
		}
	}
}

// The refusal of a kind alone names each failed group once, however many
// of its versions failed, names the core group core, and names the server.
// Planted breaks: the failed groups not deduplicated; the core group named
// by its empty name; the host dropped from the message.
func TestTheFailedGroupsMessage(t *testing.T) {
	v1 := clustertest.Resource{Group: "extensions.example", Version: "v1", Kind: "Gadget", Plural: "gadgets", Namespaced: true}
	v2 := v1
	v2.Version = "v2"
	s := clustertest.New(t, clustertest.ConfigMaps, clustertest.Deployments, v1, v2)
	for _, p := range []string{"/api/v1", "/apis/extensions.example/v1", "/apis/extensions.example/v2"} {
		s.FailPath(p, http.StatusServiceUnavailable)
	}
	c, err := connectTo(t, s)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Mapping("", "Deployment")
	want := "the groups core, extensions.example, whose discovery failed at " + s.URL + ":"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err %v, want it to hold %q", err, want)
	}
}

// A kind two groups serve, with no apiVersion, is refused naming both, as
// a selector could mean either. Planted break: Mapping taking the first.
func TestAKindOfTwoGroupsNeedsItsAPIVersion(t *testing.T) {
	other := clustertest.Resource{Group: "extensions.example", Version: "v1", Kind: "Deployment", Plural: "deployments", Namespaced: true}
	c, err := connectTo(t, clustertest.New(t, clustertest.Deployments, other))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Mapping("", "Deployment")
	if err == nil || !strings.Contains(err.Error(), "apps, extensions.example") || !strings.Contains(err.Error(), "object.apiVersion") {
		t.Fatalf("err %v, want a refusal naming both groups and object.apiVersion", err)
	}
}

// Every request passes the guard before it leaves the process: ReadOnly
// refuses a delete, and the server never sees it. Planted break: guarded
// sending the request before asking the guard.
func TestReadOnlyRefusesAWrite(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	c, err := connectTo(t, s)
	if err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	err = c.Dynamic.Resource(gvr).Namespace("prod").Delete(t.Context(), "api", metav1.DeleteOptions{})
	if err == nil || !strings.Contains(err.Error(), "never writes") || !strings.Contains(err.Error(), "DELETE") {
		t.Fatalf("err %v, want the guard's refusal of the DELETE", err)
	}
	for _, r := range s.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("the server got %s", r)
		}
	}
}

// ReadOnly lets a GET of an object through and refuses every other method,
// a GET that upgrades the connection under a header key in any case, a GET
// that watches or follows, and a GET of a path that reaches past the
// objects. Planted breaks: ReadOnly allowing POST; ReadOnly not calling
// refuseStreams; watch, follow, log or the watch segment left out of its
// list; the header keys compared as they are.
func TestReadOnlyLetsGetAlone(t *testing.T) {
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		r, err := http.NewRequestWithContext(t.Context(), m, "http://127.0.0.1/api", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := ReadOnly(r); (err == nil) != (m == http.MethodGet) {
			t.Errorf("ReadOnly(%s) = %v", m, err)
		}
	}
	for _, tc := range []struct {
		name, path, header, value string
		ok                        bool
	}{
		{"a get", "/apis/apps/v1/namespaces/prod/deployments/api", "", "", true},
		{"a keep alive", "/api/v1/namespaces/prod/pods", "Connection", "keep-alive", true},
		{"an upgrade", "/api/v1/namespaces/prod/pods", "Upgrade", "websocket", false},
		{"Connection: upgrade", "/api/v1/namespaces/prod/pods", "Connection", "keep-alive, Upgrade", false},
		{"an exec", "/api/v1/namespaces/prod/pods/api/exec", "", "", false},
		{"an attach", "/api/v1/namespaces/prod/pods/api/attach", "", "", false},
		{"a port forward", "/api/v1/namespaces/prod/pods/api/portforward", "", "", false},
		{"a proxy", "/api/v1/namespaces/prod/services/api/proxy/admin", "", "", false},
		{"a list with a limit", "/api/v1/namespaces/prod/pods?limit=500", "", "", true},
		{"a watch", "/api/v1/namespaces/prod/pods?watch=true", "", "", false},
		{"a watch of false", "/api/v1/namespaces/prod/pods?watch=false", "", "", false},
		{"a watch by path", "/api/v1/watch/namespaces/prod/pods", "", "", false},
		{"a log", "/api/v1/namespaces/prod/pods/api/log", "", "", false},
		{"a follow", "/api/v1/namespaces/prod/pods/api?follow=true", "", "", false},
		{"a lowercase upgrade", "/api/v1/namespaces/prod/pods", "upgrade", "websocket", false},
		{"a lowercase connection", "/api/v1/namespaces/prod/pods", "connection", "Upgrade", false},
	} {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1"+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.header != "" {
			r.Header[tc.header] = []string{tc.value}
		}
		if err := ReadOnly(r); (err == nil) != tc.ok {
			t.Errorf("%s: ReadOnly = %v, want ok %v", tc.name, err, tc.ok)
		}
	}
}

// A server that refuses the credentials or the read, or does not answer,
// is Unreached, the gap; one that fails otherwise is an error, which makes
// the check unknown. Planted breaks: Classify leaving 403 as it is; the
// same for a refused dial; every error made Unreached.
func TestWhatIsAGap(t *testing.T) {
	for status, want := range map[int]string{http.StatusForbidden: "no permission to read", http.StatusUnauthorized: "refused the kubeconfig's credentials", http.StatusInternalServerError: ""} {
		s := clustertest.New(t, clustertest.Deployments)
		s.Fail(status)
		_, err := connectTo(t, s)
		var u *Unreached
		switch {
		case want == "" && (err == nil || errors.As(err, &u)):
			t.Errorf("%d: err %v, want an error that is no gap", status, err)
		case want != "" && (!errors.As(err, &u) || !strings.Contains(u.Why, want)):
			t.Errorf("%d: err %v, want Unreached saying %s", status, err, want)
		}
	}
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	for name, server := range map[string]string{"a closed port": "http://" + addr, "a name that does not resolve": "https://errata.invalid"} {
		t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
		_, err = Connect(t.Context(), ReadOnly)
		var u *Unreached
		if !errors.As(err, &u) || !strings.Contains(u.Why, "does not answer") {
			t.Errorf("%s: err %v, want Unreached saying the cluster does not answer", name, err)
		}
	}
	// Go's dialer wraps a failed lookup in a dial's *net.OpError; another
	// path to the network may return the *net.DNSError alone. A read that
	// fails after the request went out is an error of a server that
	// answered: the chain is the one client-go returns for a server that
	// resets the connection once it has read the request. That server is
	// not run here, since client-go retries a reset GET ten times a second
	// apart, and the test would take ten seconds, and each mutant with it.
	reset := fmt.Errorf("discovery: %w", &url.Error{Op: "Get", URL: "http://127.0.0.1:1/api", Err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}})
	for name, tc := range map[string]struct {
		err error
		gap bool
	}{
		"a lookup's error alone":               {&net.DNSError{Err: "no such host", Name: "errata.invalid", IsNotFound: true}, true},
		"a connection reset after the request": {reset, false},
	} {
		var u *Unreached
		if err := Classify("http://127.0.0.1:1", tc.err); errors.As(err, &u) != tc.gap {
			t.Errorf("%s: %v, want a gap %v", name, err, tc.gap)
		}
	}
}

// A request the server does not answer within RequestTimeout fails as an
// error, not a gap, and does not hang the plugin past errata's bound.
// Planted break: connect not setting the config's Timeout.
func TestARequestIsBounded(t *testing.T) {
	hang := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	// Cleanups run last first: the handlers return before Close waits on them.
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(hang) })
	old := RequestTimeout
	RequestTimeout = 200 * time.Millisecond
	t.Cleanup(func() { RequestTimeout = old })
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, s.URL))
	start := time.Now()
	_, err := Connect(t.Context(), ReadOnly)
	var u *Unreached
	if err == nil || errors.As(err, &u) {
		t.Fatalf("err %v, want an error that is no gap", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("Connect took %v against a server that never answers", d)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
