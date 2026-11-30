// Package cluster is how errata-ext-kubernetes reaches a cluster: the
// kubeconfig loaded the way kubectl loads it, from the variables Env names
// alone, a dynamic client, and a RESTMapper built from the cluster's own
// discovery, so a custom resource reads as a built in kind does, with no
// code for either. The plugin's read, and later its predict, go through
// it; its render never does.
//
// The package is the plugin's one path to the network (ADR 0025). It is
// held to its own import rule, kubernetes-reads, and the render package,
// internal/ext/kubernetes, may not link it: a test of
// cmd/errata-ext-kubernetes fails when it does, so render stays as offline
// as ADR 0024 made it. Every request a Client sends passes a Guard first,
// which ReadOnly makes refuse all but GET: a provider reads and never
// applies (ADR 0023).
package cluster

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
)

// Env are the variables the plugin's read and predict need, which its
// describe reply names and errata passes with its own values: those
// client-go's loading rules read to find the kubeconfig, KUBECONFIG and the
// home directory (HOME, or on Windows USERPROFILE, HOMEDRIVE and HOMEPATH),
// and the two that tell a pod's service account is to be used,
// KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT. None is a variable
// errata refuses a plugin (wire.ErrataEnv).
var Env = []string{"KUBECONFIG", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT"}

// RequestTimeout bounds each HTTP request a Client sends, and Deadline the
// whole of one operation, discovery included: below wire.ProviderTimeout,
// errata's 60 s, so the plugin still answers with what went wrong before
// errata kills it. They are variables so a test can shorten them.
var (
	RequestTimeout = 20 * time.Second
	Deadline       = 50 * time.Second
)

// Guard refuses a request a Client may not send, before it leaves the
// process, or lets it through with nil.
type Guard func(*http.Request) error

// ReadOnly lets through GET alone: discovery, a get and a list. A write
// is refused, and so is a GET that upgrades the connection, watches or
// follows, or reaches past the objects of a resource (refuseStreams), so
// no read reaches the cluster with a change or opens a stream, whatever
// the code above asks for.
func ReadOnly(r *http.Request) error {
	if r.Method != http.MethodGet {
		return fmt.Errorf("errata-ext-kubernetes reads and never writes: it refused a %s of %s", r.Method, r.URL.Path)
	}
	return refuseStreams(r)
}

// streamSegments are the path segments that open a stream or reach past
// the API server's objects: proxy to a pod's, a service's or a node's
// backend, exec, attach and portforward into a pod, a pod's log, which
// the server fetches from the kubelet, and the legacy watch path.
var streamSegments = []string{"proxy", "exec", "attach", "portforward", "log", "watch"}

// streamKeys are the query keys that turn a GET into a stream: a watch of
// a list, and a log that follows. A key is refused whatever its value, so
// watch=false is refused too.
var streamKeys = []string{"watch", "follow"}

// refuseStreams refuses a request that would do more than read an
// object, even as a GET: one that asks to upgrade the connection (an
// Upgrade header, or upgrade among Connection's tokens, under a key in any
// case), as a websocket, an exec or an attach does; one whose query holds
// a watch or follow key; and one whose path holds a proxy, exec, attach,
// portforward, log or watch segment. A namespace or an object of one of
// those names is refused too, which is a refusal and never a wrong value.
// Each guard of the plugin calls it.
func refuseStreams(r *http.Request) error {
	if upgrades(r.Header) {
		return fmt.Errorf("errata-ext-kubernetes reads objects alone: it refused an upgrade of the connection to %s", r.URL.Path)
	}
	query := r.URL.Query()
	for _, k := range streamKeys {
		if query.Has(k) {
			return fmt.Errorf("errata-ext-kubernetes reads objects alone: it refused %s with %s, which opens a stream", r.URL.Path, k)
		}
	}
	for seg := range strings.SplitSeq(r.URL.Path, "/") {
		if slices.Contains(streamSegments, seg) {
			return fmt.Errorf("errata-ext-kubernetes reads objects alone: it refused %s, which reaches past them", r.URL.Path)
		}
	}
	return nil
}

// upgrades reports whether h asks to upgrade the connection: an Upgrade
// header, or upgrade among the tokens of a Connection header. Each key is
// compared in any case, since Get and Values canonicalize only the key
// they look up, and a map key set raw still reaches the server.
func upgrades(h http.Header) bool {
	for k, vs := range h {
		if strings.EqualFold(k, "Upgrade") {
			return true
		}
		if !strings.EqualFold(k, "Connection") {
			continue
		}
		for _, v := range vs {
			for t := range strings.SplitSeq(v, ",") {
				if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
					return true
				}
			}
		}
	}
	return false
}

// Client is a connection to the cluster the kubeconfig names: Dynamic gets
// and lists objects of any resource, and Mapper maps a kind to its
// resource from the cluster's discovery. Host is the server's URL, for
// messages.
type Client struct {
	Dynamic dynamic.Interface
	Mapper  meta.RESTMapper
	Host    string
	groups  []*restmapper.APIGroupResources
	// failed are the groups some version of which failed discovery, such
	// as an aggregated API that is down, "core" for the core group, in
	// order: any kind could be one of theirs.
	failed []string
}

// Unreached is why the cluster cannot be reached at all: no kubeconfig, a
// server that does not answer, or no permission to read. The plugin replies
// to it with a gap, which skips the check (docs/plugin-protocol.md); any
// other error is a reply's error, which makes the check unknown.
type Unreached struct{ Why string }

func (u *Unreached) Error() string { return u.Why }

// Connect loads the kubeconfig the standard way, from the variables in the
// process's environment, which errata set to Env's, builds the client
// whose every request guard holds first, and reads the cluster's
// discovery for the Mapper. A kubeconfig that names no cluster, a server
// that does not answer and a refusal of the credentials are *Unreached;
// a kubeconfig that does not load is another error. ctx bounds discovery.
func Connect(ctx context.Context, guard Guard) (*Client, error) {
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{}).ClientConfig()
	if clientcmd.IsEmptyConfig(err) {
		return nil, &Unreached{Why: "no cluster: no kubeconfig names one, from KUBECONFIG or the home directory's .kube/config, and no service account is mounted"}
	}
	if err != nil {
		return nil, fmt.Errorf("the kubeconfig: %w", err)
	}
	return connect(ctx, cfg, guard)
}

// connect is Connect from cfg, a loaded kubeconfig.
func connect(ctx context.Context, cfg *rest.Config, guard Guard) (*Client, error) {
	cfg = rest.CopyConfig(cfg)
	cfg.Timeout = RequestTimeout
	cfg.UserAgent = "errata-ext-kubernetes"
	cfg.Wrap(func(rt http.RoundTripper) http.RoundTripper { return guarded{next: rt, guard: guard} })
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("the kubeconfig: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("the kubeconfig: %w", err)
	}
	gs, rs, err := discovery.ServerGroupsAndResourcesWithContext(ctx, discovery.ToDiscoveryInterfaceWithContext(dc))
	var partial *discovery.ErrGroupDiscoveryFailed
	if gs == nil || rs == nil || err != nil && !errors.As(err, &partial) {
		return nil, Classify(cfg.Host, fmt.Errorf("discovery: %w", err))
	}
	// A group whose discovery failed, such as an aggregated API that is
	// down, maps none of its kinds, as kubectl maps none; it is kept in
	// failed, so that a kind named with no apiVersion is refused rather
	// than found in another group.
	groups := groupResources(gs, rs)
	return &Client{Dynamic: dyn, Mapper: restmapper.NewDiscoveryRESTMapper(groups), Host: cfg.Host, groups: groups, failed: failedGroups(partial)}, nil
}

// groupResources are the groups gs with the resources rs lists for their
// versions, as restmapper.GetAPIGroupResourcesWithContext builds them; a
// version with no list, whose discovery failed, has no resources.
func groupResources(gs []*metav1.APIGroup, rs []*metav1.APIResourceList) []*restmapper.APIGroupResources {
	byGV := map[string]*metav1.APIResourceList{}
	for _, r := range rs {
		byGV[r.GroupVersion] = r
	}
	out := make([]*restmapper.APIGroupResources, 0, len(gs))
	for _, g := range gs {
		gr := &restmapper.APIGroupResources{Group: *g, VersionedResources: map[string][]metav1.APIResource{}}
		for _, v := range g.Versions {
			if r, ok := byGV[v.GroupVersion]; ok {
				gr.VersionedResources[v.Version] = r.APIResources
			}
		}
		out = append(out, gr)
	}
	return out
}

// failedGroups are the groups of the group versions whose discovery
// failed, named as Mapping names them, sorted, with none for a nil err.
func failedGroups(err *discovery.ErrGroupDiscoveryFailed) []string {
	var out []string
	if err != nil {
		for gv := range err.Groups {
			out = append(out, groupName(gv.Group))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// groupName is group as a message names it: "core" for the core group.
func groupName(group string) string {
	if group == "" {
		return "core"
	}
	return group
}

// guarded is a transport that holds each request to guard before next
// sends it.
type guarded struct {
	next  http.RoundTripper
	guard Guard
}

func (g guarded) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := g.guard(r); err != nil {
		return nil, err
	}
	return g.next.RoundTrip(r)
}

// Mapping is the resource of kind, of the group and version apiVersion
// names. With no apiVersion it is the kind in whichever group serves it,
// at that group's preferred version, and a kind two groups serve is
// refused, naming them, since a selector could mean either. So is any
// kind while a group's discovery has failed: that group could serve it
// too, and the one that answered would be read in its place.
func (c *Client) Mapping(apiVersion, kind string) (*meta.RESTMapping, error) {
	if apiVersion != "" {
		gv, err := schema.ParseGroupVersion(apiVersion)
		if err != nil {
			return nil, fmt.Errorf("apiVersion %s: %w", strconv.Quote(apiVersion), err)
		}
		return c.Mapper.RESTMapping(gv.WithKind(kind).GroupKind(), gv.Version)
	}
	if len(c.failed) > 0 {
		return nil, fmt.Errorf("the kind %s could be served by the groups %s, whose discovery failed at %s: write object.apiVersion to say which group", kind, strings.Join(c.failed, ", "), c.Host)
	}
	var in []string
	for _, g := range c.groups {
		if servesKind(g, kind) {
			in = append(in, g.Group.Name)
		}
	}
	switch len(in) {
	case 0:
		return nil, fmt.Errorf("the cluster at %s serves no kind %s", c.Host, kind)
	case 1:
		return c.Mapper.RESTMapping(schema.GroupKind{Group: in[0], Kind: kind})
	}
	for i, g := range in {
		in[i] = groupName(g)
	}
	return nil, fmt.Errorf("the kind %s is served by the groups %s: write object.apiVersion to say which", kind, strings.Join(in, ", "))
}

// servesKind reports whether some version of g serves kind as a resource,
// not as a subresource such as deployments/scale.
func servesKind(g *restmapper.APIGroupResources, kind string) bool {
	for _, rs := range g.VersionedResources {
		if slices.ContainsFunc(rs, func(r metav1.APIResource) bool { return r.Kind == kind && !strings.Contains(r.Name, "/") }) {
			return true
		}
	}
	return false
}

// Classify is err, from a request to the server at host, as an *Unreached
// when the cluster cannot be reached at all: the server does not answer,
// or it refuses the credentials (401) or the read (403). Any other error
// is err.
func Classify(host string, err error) error {
	var u *Unreached
	var dial *net.OpError
	var dns *net.DNSError
	switch {
	case err == nil || errors.As(err, &u):
		return err
	case apierrors.IsUnauthorized(err):
		return &Unreached{Why: "the cluster at " + host + " refused the kubeconfig's credentials: " + err.Error()}
	case apierrors.IsForbidden(err):
		return &Unreached{Why: "no permission to read: " + err.Error()}
	case errors.As(err, &dns), errors.As(err, &dial) && dial.Op == "dial":
		return &Unreached{Why: "the cluster at " + host + " does not answer: " + err.Error()}
	}
	return err
}
