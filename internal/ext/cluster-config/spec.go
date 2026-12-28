package clusterconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the cluster-config kind: the tool whose file the
// entry reads, and either a fact, one of facts, or a key of the tool's own,
// a k3s flag or a minikube setting.
type spec struct {
	tool *tool
	fact string
	key  string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Tool *string `json:"tool"`
	Fact *string `json:"fact"`
	Key  *string `json:"key"`
}

// The facts an entry may name, each the same fact of every tool that
// states it.
const (
	factVersion  = "kubernetes_version"
	factPodCIDR  = "pod_cidr"
	factSvcCIDR  = "service_cidr"
	factPort     = "api_server_port"
	factLabels   = "node_labels"
	factTaints   = "node_taints"
	factMirrors  = "registry_mirrors"
	maxKeyLength = 256
)

// facts are the facts in the order the reference lists them.
var facts = []string{factVersion, factPodCIDR, factSvcCIDR, factPort, factLabels, factTaints, factMirrors}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent, one that names a fact the tool's
// file does not state, and a key the tool does not take.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Tool == nil {
		return spec{}, errors.New("tool is required; write one of " + quoted(toolNames()))
	}
	t := toolNamed(*r.Tool)
	if t == nil {
		return spec{}, fmt.Errorf("tool is %s; write one of %s", strconv.Quote(*r.Tool), quoted(toolNames()))
	}
	s := spec{tool: t}
	switch {
	case (r.Fact == nil) == (r.Key == nil):
		return spec{}, errors.New("set one of fact and key: fact is one of " + quoted(facts) + ", key a key of the tool's own")
	case r.Fact != nil:
		s.fact = *r.Fact
		return s, s.checkFact()
	}
	s.key = *r.Key
	return s, s.checkKey()
}

// checkFact refuses a fact that is not one of facts, and one the tool's
// file does not state, saying where the tool takes it from instead.
func (s spec) checkFact() error {
	if !slices.Contains(facts, s.fact) {
		return fmt.Errorf("fact is %s; write one of %s", strconv.Quote(s.fact), quoted(facts))
	}
	if why, ok := s.tool.lacks[s.fact]; ok {
		return fmt.Errorf("%s's file states no %s: %s", s.tool.name, s.fact, why)
	}
	return nil
}

// checkKey refuses a key for a tool that takes none, and a key the tool
// does not know.
func (s spec) checkKey() error {
	if s.tool.keyed == nil {
		return fmt.Errorf("key reads a k3s flag or a minikube setting; %s takes fact, or read its file with the yaml kind", s.tool.name)
	}
	if len(s.key) > maxKeyLength {
		return fmt.Errorf("key is %d bytes long, over the limit of %d", len(s.key), maxKeyLength)
	}
	return s.tool.keyed(s.key)
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	w := map[string]string{"tool": s.tool.name}
	if s.fact != "" {
		w["fact"] = s.fact
	} else {
		w["key"] = s.key
	}
	out, _ := json.Marshal(w)
	return out
}

// what names what the spec reads, for a message: the fact, or the tool's
// key.
func (s spec) what() string {
	if s.fact != "" {
		return s.fact
	}
	return s.tool.keyWord + " " + strconv.Quote(s.key)
}

// quoted is names, quoted and joined for a message.
func quoted(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	return strings.Join(q, ", ")
}
