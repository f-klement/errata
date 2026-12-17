package check

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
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

// maxHostDir is the longest directory name HostDir gives, the longest name
// of one directory most file systems hold.
const maxHostDir = 255

// HostDir is the name of the directory, below its entry's ReplyDir, of the
// reply one host of an entry with hosts sent: host with each byte other
// than an ASCII letter, a digit, '-', '_', '.' and '@' written as %XX, so
// ssh://admin@nas1:2222 is one name, ssh%3A%2F%2Fadmin@nas1%3A2222. The
// host comes from the config or, through hosts: {from: ...}, from a
// repository's file, so it is refused where its name would read another
// host's reply or none of its own: empty, . or .., which name the entry's
// directory or the provider's; one that ends with a dot, which Windows
// drops; one that ends with NoFile in any case, which would be another
// host's reply of no file, on macOS and Windows for .NONE too; and one past
// maxHostDir. The escape leaves no glob character, separator or ':' (a
// drive on Windows) in it.
func HostDir(host string) (string, error) {
	var b strings.Builder
	for i := range len(host) {
		c := host[i]
		if plainHostByte(c) {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	dir := b.String()
	switch {
	case dir == "":
		return "", errors.New("the host is empty, and an empty host's reply would be its entry's whole directory")
	case dir == "." || dir == "..":
		return "", fmt.Errorf("the host %q would name its entry's own directory or its provider's", host)
	case strings.HasSuffix(dir, "."):
		return "", fmt.Errorf("the host %q ends with a dot, which Windows drops from a name, so it would share the directory of the host without it", host)
	case strings.HasSuffix(strings.ToLower(dir), NoFile):
		return "", fmt.Errorf("the host %q ends with %s in some case, so its directory would be the file that records another host's reply of no file", host, NoFile)
	case len(dir) > maxHostDir:
		return "", fmt.Errorf("the host %q is %d bytes as a directory name, over the limit of %d", host, len(dir), maxHostDir)
	}
	return dir, nil
}

// plainHostByte reports whether HostDir keeps c as it is.
func plainHostByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-_.@", c) >= 0
}

// HostDirs is the HostDir of each of hosts, the hosts of one entry, in
// order, refused also where two differ in case alone: macOS and Windows
// open both as one directory, so one host's reply would be read, or
// written, as the other's.
func HostDirs(hosts []string) ([]string, error) {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		dir, err := HostDir(h)
		if err != nil {
			return nil, err
		}
		for j, other := range out[:i] {
			if strings.EqualFold(dir, other) {
				return nil, fmt.Errorf("the hosts %q and %q differ in case alone, and macOS and Windows open their directories as one", hosts[j], h)
			}
		}
		out[i] = dir
	}
	return out, nil
}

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
// its files, none for a reply of no file. OnHost is set for an entry with
// hosts, whose reply Host sent and goes below the entry's directory, in
// the host's own (HostDir).
type Recorded struct {
	Provider, Entry string
	Host            string
	OnHost          bool
	Files           []Reply
}

// Dir is the directory of r's reply, relative to a fixture: its entry's
// ReplyDir, and below it its host's HostDir for an entry with hosts, or
// why the host has none.
func (r Recorded) Dir() (string, error) {
	dir := ReplyDir(r.Provider, r.Entry)
	if !r.OnHost {
		return dir, nil
	}
	host, err := HostDir(r.Host)
	if err != nil {
		return "", err
	}
	return path.Join(dir, host), nil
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
