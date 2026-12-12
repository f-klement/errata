package check

// Description is what an extractor returns, as its kind tells it from the
// spec before the extractor is built or run: the label a message names it
// by, whether a value may be not literal, the shape assert reads each value
// in, and the extractors of its rule whose values it reads. A built in kind
// fills it from its spec; a plugin will fill it from its handshake.
type Description struct {
	// Label names the kind for a message: its key, such as json, and for
	// ini the dialect and the file's name, "ini, plain dialect on
	// pytest.ini". It is "" for an ini spec that names no dialect errata
	// reads.
	Label string
	// NotLiteral is whether the extractor may return a value marked
	// NotLiteral, which skip_not_literal can then leave out.
	NotLiteral bool
	// Shape is how assert reads each value.
	Shape Shape
	// Fields are the keys of each record, in the order of a record's keys,
	// for ShapeRecord; nil for any other shape.
	Fields []string
	// Reads names the extractors of the rule whose values the extractor
	// reads, which the rule runs before it.
	Reads []string
	// ReadsAny is whether the extractor may read any extractor of its
	// rule: a plugin's that errata cannot run, so cannot ask which it
	// reads. The rule then refuses none of them as unused; the extractor
	// fails when it runs, and its rule is unknown.
	ReadsAny bool
	// RootPaths is whether each value is a path from the root, as gitops'
	// value_files gives one, which no extractor may read from the file
	// that names it (PathsFromFile).
	RootPaths bool
	// PathsFromFile is whether the extractor reads the values of the
	// extractors Reads names as paths from the directory of the file that
	// names each, as exists does with relative_to: file.
	PathsFromFile bool
	// MaxBytes is the spec's max_bytes, 0 for DefaultMaxBytes: the most
	// bytes the extractor's values hold in all, which the rule holds them
	// to where they reach it, beside MaxValues.
	MaxBytes int64
	// Scope is the scope of what the extractor reads: "" for files under
	// the root, which a rule of any scope may read, and ScopeLive for a live
	// system, read through Provider, which only a rule of that scope and
	// provider may.
	Scope Scope
	// Provider is the provider plugin the extractor reads through, "" for
	// one that reads files.
	Provider string
	// Hosts is whether each value carries the host it was read on
	// (Value.Host): a live entry that reads each host of a list. assert's
	// by_host takes only such an extractor.
	Hosts bool
}

// The bounds of ADR 0003 on what one extractor returns, which the rule
// holds every extractor's values to where they reach it, whatever its
// reader checked. internal/extract/core names them too, beside the
// measurements that chose them.
const (
	// MaxValues is the most values one extractor returns, each node of a
	// value handed over whole counting one (Value.Size).
	MaxValues = 100_000
	// DefaultMaxBytes is the max_bytes of a spec that sets none.
	DefaultMaxBytes = 32 << 20
)

// Bytes is d's MaxBytes, with DefaultMaxBytes for 0.
func (d Description) Bytes() int64 {
	if d.MaxBytes == 0 {
		return DefaultMaxBytes
	}
	return d.MaxBytes
}

// Shape is how assert reads each value an extractor returns.
type Shape uint8

// The shapes of an extractor's values.
const (
	// ShapeFlat is a string, the value's Text.
	ShapeFlat Shape = iota
	// ShapeMap is each mapping a path selects, whole (as: map).
	ShapeMap
	// ShapeRecord is a mapping of the fields a rule names (as: record).
	ShapeRecord
)

// Whole reports whether the extractor hands assert each value whole, as a
// map or a record, rather than as its text: assert reads it as a list of
// maps, and agree, which compares flat values, does not take it.
func (d Description) Whole() bool { return d.Shape != ShapeFlat }
