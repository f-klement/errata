package config

import (
	"slices"
	"strings"
	"testing"
)

// provider takes one plugin's name or a list of them (ADR 0038). A list
// of one is the name; a list of none is refused rather than read as the
// key left out, which would load on a repo check; a value that is no name
// says what to write; several load only on a rule of scope live. Planted
// breaks: the list form refused; an empty list read as none; the string
// form taking only the list's first name; the list test reading the first
// byte of a value that has none.
func TestProviderTakesANameOrAList(t *testing.T) {
	entry := func(provider, scope string) string {
		return "checks:\n  - id: a\n    reason: r\n    scope: " + scope + "\n    provider: " + provider + "\n    run: [x]\n"
	}
	for provider, want := range map[string][]string{"kube": {"kube"}, "[kube]": {"kube"}, "'kube'": {"kube"}} {
		cfg, err := parseRaw([]byte(entry(provider, "live")))
		if err != nil || !slices.Equal(cfg.Checks[0].Providers, want) {
			t.Errorf("provider: %s = %v, %v; want %v", provider, cfg.Checks[0].Providers, err, want)
		}
	}
	if cfg, err := parseRaw([]byte(entry("~", "repo"))); err != nil || len(cfg.Checks[0].Providers) != 0 {
		t.Errorf("provider: ~ on a repo check = %v, %v; want it read as left out", cfg.Checks, err)
	}
	for provider, want := range map[string]string{
		"[]":            "provider lists no plugin",
		"5":             "provider takes a plugin's name, such as provider: kubernetes, or a list of them, such as provider: [baremetal, kubernetes]",
		"{a: b}":        "provider takes a plugin's name",
		"[kube, 5]":     "provider's list takes plugins' names, each a string",
		"[kube, kube]":  `provider lists "kube" twice`,
		"[kube, metal]": "provider lists 2 plugins, and only a rule of scope live reads more than one, each through its own live entries; name one",
	} {
		if _, err := parseRaw([]byte(entry(provider, "live"))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("provider: %s: %v, want %q", provider, err, want)
		}
	}
	if _, err := parseRaw([]byte(entry("[]", "repo"))); err == nil || !strings.Contains(err.Error(), "provider lists no plugin") {
		t.Errorf("provider: [] on a repo check: %v, want it refused", err)
	}
	// An empty name is a provider named, not the key left out, so a repo
	// check with it does not load.
	if _, err := parseRaw([]byte(entry(`""`, "repo"))); err == nil || !strings.Contains(err.Error(), "provider is for a live or applied check") {
		t.Errorf(`provider: "" on a repo check: %v, want it refused`, err)
	}
	// encoding/json hands over no blank value, but a caller of the method
	// may: it is refused, not read past its end.
	var p providerList
	if err := p.UnmarshalJSON([]byte(" ")); err == nil {
		t.Errorf("provider: a blank value loaded as %v, want it refused", p)
	}
}
