package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// flux is the top level flux key: what errata cannot learn of Flux from
// the repository it checks. Substitutes says Flux's post-build
// substitution reaches the repository's manifests, for a fleet whose
// Flux Kustomizations live in another repository (ADR 0035).
type flux struct {
	Substitutes *bool `json:"substitutes"`
}

// parseFlux decodes raw, the value of the top level flux key, as the
// checks are decoded: strictly, with keys matched in case. It returns
// whether flux.substitutes is true. No key, flux: null and a flux that
// does not write substitutes leave it to the scan. substitutes takes a
// bool as YAML reads one: a string, a number, a null or a list is
// refused, since a value that loads as false would turn the mark off with
// the key still in the file.
func parseFlux(raw json.RawMessage) (bool, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false, nil
	}
	if errs := exactKeys(raw, reflect.TypeFor[flux](), "flux"); len(errs) > 0 {
		return false, errors.Join(errs...)
	}
	var f flux
	if err := decodeStrict(raw, &f); err != nil {
		return false, fmt.Errorf("flux: %w", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return false, fmt.Errorf("flux: %w", err)
	}
	if _, written := keys["substitutes"]; written && f.Substitutes == nil {
		return false, errors.New("flux.substitutes takes true or false; null is not accepted")
	}
	return f.Substitutes != nil && *f.Substitutes, nil
}
