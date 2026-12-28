package rustframework

import (
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// framework is one framework the kind reads: its name as an entry writes
// it, its name in a message, the names it tries for its configuration, in
// its order, and its read of the setting from the files the request holds.
type framework struct {
	name  string
	title string
	names func(s spec) []string
	read  func(s spec, x *sent.Files) ([]wire.Value, string, error)
}

// The frameworks, each read in a file of its own.
var (
	rocket = &framework{name: "rocket", title: "Rocket", names: rocketNames, read: readRocket}
	tauri  = &framework{name: "tauri", title: "Tauri", names: tauriNames, read: readTauri}
	trunk  = &framework{name: "trunk", title: "Trunk", names: trunkNames, read: readTrunk}
)

var frameworks = []*framework{rocket, tauri, trunk}

func frameworkNamed(name string) *framework {
	for _, f := range frameworks {
		if f.name == name {
			return f
		}
	}
	return nil
}

func frameworkNames() []string {
	out := make([]string, len(frameworks))
	for i, f := range frameworks {
		out[i] = f.name
	}
	return out
}
