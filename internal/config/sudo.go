package config

import "context"

// RootReads are the paths the live entries of the config at path read as
// root, by the provider plugin each names, as each plugin declared them in
// its reply to protocol 4's spec request at load (plugin.Set.RootPaths),
// for errata plugin sudo to record in the lock. It loads the config as a
// run does, so it starts each plugin the config names, and the plugins
// must be installed. A config that does not load, such as one with an
// object a plugin refuses, is an error, and so is a plugin errata cannot
// ask: one the lock does not pin, one not installed or that errata cannot
// run, one whose request failed, and one of protocol 2 or 3.
func RootReads(ctx context.Context, root, path string) (map[string][]string, error) {
	_, set, err := load(ctx, root, path, BuiltIn)
	if err != nil {
		return nil, err
	}
	return set.RootPaths()
}
