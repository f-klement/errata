package config

import (
	"bytes"
	"encoding/json"
	"errors"
)

// providerList is a check's provider key: one plugin's name, as every
// live or applied check writes it, or a list of names, for a live rule
// whose entries read several providers (ADR 0038). A list of none is
// refused here, where it is still told apart from a key left out: read as
// none, it would load on a repo check and skip nothing.
type providerList []string

func (p *providerList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if string(data) == "null" {
		// As encoding/json leaves any value at null: the key left out.
		return nil
	}
	if len(data) > 0 && data[0] != '[' {
		var one string
		if json.Unmarshal(data, &one) != nil {
			return errors.New("provider takes a plugin's name, such as provider: kubernetes, or a list of them, such as provider: [baremetal, kubernetes]")
		}
		*p = providerList{one}
		return nil
	}
	var many []string
	if json.Unmarshal(data, &many) != nil {
		return errors.New("provider's list takes plugins' names, each a string, such as provider: [baremetal, kubernetes]")
	}
	if len(many) == 0 {
		return errors.New("provider lists no plugin: name the plugin that reaches the running system, or leave the key out on a repo check")
	}
	*p = many
	return nil
}
