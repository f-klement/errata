package provider

import (
	"context"
	"encoding/json"
	"errors"
)

// RenderSource is the render an entry of a plugin's kind reads in place of
// the files it names, when its plugin reads rendered objects (ADR 0036):
// the provider that renders, the chart's or the kustomization's
// directory, and the provider's settings, each as an entry of the rendered
// kind writes them. It is here, and not in package rendered, which checks
// and runs it, because the plugin host decodes it and must not import
// rendered: rendered imports every reader, and a reader's tests import the
// plugin host.
type RenderSource struct {
	Provider string              `json:"provider"`
	Dir      string              `json:"dir"`
	Settings map[string]Settings `json:"settings,omitempty"`
}

// Settings are the values of one setting of a render: one string, or a
// list.
type Settings []string

// UnmarshalJSON reads a string as a list of one.
func (s *Settings) UnmarshalJSON(raw []byte) error {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		*s = Settings{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return errors.New("a setting is a string or a list of strings")
	}
	*s = many
	return nil
}

// Rendering is a RenderSource checked for one entry: Render reads the
// entry's files under root and renders them through p, the provider the
// source names. It returns nil and no error when the entry's globs match
// no file.
type Rendering interface {
	Render(ctx context.Context, root string, p Provider) (Rendered, error)
}

// Rendered is what a Rendering returned: Files, its objects as the files
// errata sends a plugin, and NotLiteral, whether a value with text that
// the plugin read on line of file, one of them, is not literal for what
// the render says of its object.
type Rendered interface {
	Files() []File
	NotLiteral(file string, line int, text string) bool
}
