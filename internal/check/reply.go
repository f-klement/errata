package check

import (
	"context"
	"path"
	"sync"
)

// LiveDir is the directory of a fixture that holds the replies a live
// rule's provider would send, which the rule reads on the witness in place
// of the provider (ADR 0037). A repository file the rule reads sits in the
// fixture as in the repository, beside it.
const LiveDir = "_live"

// NoFile is the suffix of the file, beside an entry's directory of replies,
// that records a reply of no file: git holds no empty directory, and an
// entry whose directory is missing must stay unknown, never read as
// nothing there.
const NoFile = ".none"

// ReplyDir is the directory, relative to a fixture and written with
// slashes, of the reply the provider name sent the live entry entry of a
// rule: LiveDir/<provider>/<entry>. Each file of the reply sits below it at
// the path the provider gave it. An extractor's name holds no dot
// (ExtractorName), so ReplyDir plus NoFile names no other entry's
// directory.
func ReplyDir(provider, entry string) string { return path.Join(LiveDir, provider, entry) }

// entryKey is the context key of the extractor a rule runs.
type entryKey struct{}

// WithEntry is ctx for a run of the extractor name of a rule, which a live
// entry reads on a witness to find its reply (ReplyDir) and on a record to
// file it.
func WithEntry(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, entryKey{}, name)
}

// EntryOf is the extractor's name WithEntry put in ctx, and false when
// none was.
func EntryOf(ctx context.Context) (string, bool) {
	name, ok := ctx.Value(entryKey{}).(string)
	return name, ok && name != ""
}

// Reply is one file of a provider's reply: its path, as the provider named
// it, and its bytes.
type Reply struct {
	Path string
	Data []byte
}

// Recorded is the reply the provider Provider sent the live entry Entry:
// its files, none for a reply of no file.
type Recorded struct {
	Provider, Entry string
	Files           []Reply
}

// Recorder keeps the replies a run's live entries read, for errata plugin
// record, which writes them into a fixture. Safe for concurrent use.
type Recorder struct {
	mu      sync.Mutex
	replies []Recorded
}

// Add keeps r.
func (rec *Recorder) Add(r Recorded) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.replies = append(rec.replies, r)
}

// Replies is what Add kept, in the order it was added.
func (rec *Recorder) Replies() []Recorded {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]Recorded(nil), rec.replies...)
}

// recorderKey is the context key of a run's Recorder.
type recorderKey struct{}

// WithRecorder is ctx for a run whose live entries hand rec what they read.
func WithRecorder(ctx context.Context, rec *Recorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, rec)
}

// RecorderOf is the Recorder of ctx, nil on a run that records nothing.
func RecorderOf(ctx context.Context) *Recorder {
	rec, _ := ctx.Value(recorderKey{}).(*Recorder)
	return rec
}
