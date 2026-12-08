package config

import (
	"strings"
	"testing"
)

// fluxChecks is a config's checks key, to follow a flux key.
const fluxChecks = "checks:\n- {id: a, reason: r, scope: repo, run: [x]}\n"

// flux.substitutes loads as a bool, as YAML 1.1 reads one, so yes is true
// as it is under in_place. No flux key, flux: null, a flux that does not
// write substitutes and substitutes: false leave the repository to the
// scan. Planted breaks: the value not handed to the Config; a written
// false read as true.
func TestFluxSubstitutesLoads(t *testing.T) {
	for _, c := range []struct {
		flux string
		want bool
	}{
		{"", false},
		{"flux: null\n", false},
		{"flux: {}\n", false},
		{"flux: {substitutes: false}\n", false},
		{"flux: {substitutes: true}\n", true},
		{"flux:\n  substitutes: yes\n", true},
	} {
		cfg, err := parseRaw([]byte(c.flux + fluxChecks))
		if err != nil {
			t.Errorf("%q: %v", c.flux, err)
			continue
		}
		if cfg.FluxSubstitutes != c.want {
			t.Errorf("%q: substitutes %v, want %v", c.flux, cfg.FluxSubstitutes, c.want)
		}
	}
}

// A flux.substitutes that is no bool does not load, nor does a flux that
// is no mapping, a key of another name or of another case, and the error
// names the key. A check's own error is reported beside it. Planted
// breaks: null read as false; the keys' case not checked; flux's error
// dropped.
func TestFluxSubstitutesRefuses(t *testing.T) {
	for flux, want := range map[string]string{
		`flux: {substitutes: "true"}`:                   "flux: json: cannot unmarshal string",
		"flux: {substitutes: 1}":                        "flux: json: cannot unmarshal number",
		"flux: {substitutes: null}":                     "flux.substitutes takes true or false; null is not accepted",
		"flux: {substitutes: [true]}":                   "flux: json: cannot unmarshal array",
		"flux: {substitutes: maybe}":                    "flux: json: cannot unmarshal string",
		"flux: true":                                    "flux: json: cannot unmarshal bool",
		"flux: {substitute: true}":                      `flux: json: unknown field "substitute"`,
		"flux: {Substitutes: true}":                     `flux: key "Substitutes" must be spelled "substitutes"`,
		"flux: {substitutes: true, substitutes: false}": "already",
	} {
		_, err := parseRaw([]byte(flux + "\n" + fluxChecks))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error holding %q", flux, err, want)
		}
	}
	_, err := parseRaw([]byte("flux: {substitutes: 1}\nchecks:\n- {id: a, scope: repo, run: [x]}\n"))
	if err == nil || !strings.Contains(err.Error(), "flux: json") || !strings.Contains(err.Error(), "reason is required") {
		t.Errorf("flux and a check: %v, want both errors", err)
	}
}
