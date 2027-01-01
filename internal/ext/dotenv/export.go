package dotenv

import "github.com/f-klement/errata/internal/plugin/wire"

// PythonValues are the values python-dotenv 1.0.1's dotenv_values holds
// once it reads f, interpolating as it does by default: each key the file
// sets, at the line of its key, its text the value the loader holds, or as
// the file writes it and not literal where the value depends on the
// environment or the key has no value. An error names the file and the
// line, as the dotenv kind's does. A value that interpolates past maxBytes
// is not literal, the read is held to the dotenv kind's work bound, and the
// values together are not held to maxBytes: the python-framework plugin
// reads a pydantic settings class's env_file through it, takes from it only
// the value of the field it reads, and holds its whole reply, conditions
// and every entry file included, to max_bytes itself.
func PythonValues(f wire.File, maxBytes int64) ([]wire.Value, error) {
	return spec{dialect: dialectPython, expand: true}.read(f, maxBytes, wire.MaxValues, newReply(1<<63-1))
}
