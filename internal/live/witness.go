package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/provider"
)

// recordedReplies is the reply of one live entry as its witness's fixture
// records it (ADR 0037): the files below check.ReplyDir of the provider
// and the entry, or none where the fixture holds the entry's check.NoFile.
// It stands in for the provider on the witness, so the witness runs with
// no plugin, no credentials and no system to reach, and the provider is
// never asked: a plugin installed all the same is not called.
type recordedReplies struct {
	ctx      context.Context
	root     string
	provider string
	entry    string
}

// onWitness is the recorded reply of the live entry ctx runs, read from
// the fixture at root, and whether ctx is a witness's run at all
// (check.RealRoot). On a witness the entry reads only this.
func onWitness(ctx context.Context, root, providerName string) (recordedReplies, bool) {
	if _, ok := check.RealRoot(ctx); !ok {
		return recordedReplies{}, false
	}
	entry, _ := check.EntryOf(ctx)
	// The replies are read below check.LiveDir, which every other read of
	// the fixture passes over (core.OnReplies).
	return recordedReplies{ctx: core.OnReplies(ctx), root: root, provider: providerName, entry: entry}, true
}

// hostCtxKey is the context key of the host a read of an entry with hosts
// runs on (withHost).
type hostCtxKey struct{}

// withHost is ctx for the read of an entry with hosts on host: its recorded
// reply is below the host's directory (check.HostDir), and its record goes
// there. Whether the level is there is the entry's form in the config,
// never what the fixture holds, so a host named like a reply's directory
// is still a host.
func withHost(ctx context.Context, host string) context.Context {
	return context.WithValue(ctx, hostCtxKey{}, host)
}

// hostOn is the host withHost put in ctx, and false for an entry of one
// host.
func hostOn(ctx context.Context) (string, bool) {
	h, ok := ctx.Value(hostCtxKey{}).(string)
	return h, ok
}

// replyAt is where the fixture records the reply of the entry ctx runs on
// the provider name: check.ReplyDir, and below it the host's directory on
// a read of an entry with hosts; with what a message calls it.
func replyAt(ctx context.Context, name string) (dir, called string, err error) {
	entry, _ := check.EntryOf(ctx)
	host, ok := hostOn(ctx)
	r := check.Recorded{Provider: name, Entry: entry, Host: host, OnHost: ok}
	called = fmt.Sprintf("entry %q", entry)
	if ok {
		called += fmt.Sprintf(" on host %q", host)
	}
	dir, err = r.Dir()
	if err != nil {
		return "", "", fmt.Errorf("%s: the recorded reply of %s: %w", Key, called, err)
	}
	return dir, called, nil
}

// files are the files of the entry's recorded reply, read in ctx, each
// under the path below its directory (replyAt), within maxBytes in all, as
// a provider's reply is. A fixture that records no reply for the entry, or
// for its host, neither its directory nor its check.NoFile, is an error
// naming it, never a reply of no file: a reply left out shows nothing
// about the rule. Both at once are an error too, and so is a symlink among
// the files, which no provider's reply holds.
func (rr recordedReplies) files(ctx context.Context, maxBytes int64) ([]provider.File, error) {
	if rr.entry == "" {
		return nil, fmt.Errorf("%s: errata ran the entry on a witness without its name, so it cannot find its recorded reply", Key)
	}
	dir, called, err := replyAt(ctx, rr.provider)
	if err != nil {
		return nil, err
	}
	named, none, err := rr.listed(dir, called, maxBytes)
	if err != nil {
		return nil, err
	}
	switch {
	case len(named) == 0 && !none:
		return nil, fmt.Errorf("%s: the witness records no reply of %s: commit the files %s would reply with below %s/, or an empty %s%s for a reply of no file; errata plugin record writes them", Key, called, rr.provider, dir, dir, check.NoFile)
	case len(named) > 0 && none:
		return nil, fmt.Errorf("%s: the witness records two replies of %s, the files below %s/ and %s%s, which says the reply holds no file; keep one", Key, called, dir, dir, check.NoFile)
	}
	return rr.read(named, dir, called, maxBytes)
}

// listed is the files the fixture commits below dir, the directory of the
// reply called, and whether it commits dir's check.NoFile.
func (rr recordedReplies) listed(dir, called string, maxBytes int64) ([]core.Named, bool, error) {
	set, err := core.CheckFiles(Key, []string{dir + "/**"}, maxBytes)
	if err != nil {
		return nil, false, err
	}
	named, err := set.List(rr.ctx, rr.root)
	if err != nil {
		return nil, false, fmt.Errorf("%s: the recorded reply of %s: %w", Key, called, err)
	}
	none, err := rr.noFile(dir, called)
	return named, none, err
}

// noFile reports whether the fixture commits dir's check.NoFile, which
// records a reply of no file.
func (rr recordedReplies) noFile(dir, called string) (bool, error) {
	name := dir + check.NoFile
	src, err := core.CheckSource(Key, name, 0)
	if err != nil {
		return false, err
	}
	_, err = src.Read(rr.ctx, rr.root)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, fmt.Errorf("%s: the recorded reply of %s: %w", Key, called, err)
}

// read reads named, the files of the directory dir of the reply called,
// within maxBytes in all.
func (rr recordedReplies) read(named []core.Named, dir, called string, maxBytes int64) ([]provider.File, error) {
	out := make([]provider.File, 0, len(named))
	left := maxBytes
	for _, n := range named {
		if n.Link {
			return nil, fmt.Errorf("%s: the recorded reply of %s holds the symlink %s; a reply is files, so commit the file in its place", Key, called, n.File)
		}
		if left <= 0 {
			return nil, fmt.Errorf("%s: the recorded reply of %s comes to more than max_bytes, %d", Key, called, maxBytes)
		}
		data, err := core.Source{File: n.File, Limit: left}.Read(rr.ctx, rr.root)
		if err != nil {
			return nil, fmt.Errorf("%s: the recorded reply of %s: %w", Key, called, err)
		}
		left -= int64(len(data))
		out = append(out, provider.File{Path: strings.TrimPrefix(n.File, dir+"/"), Data: data})
	}
	return out, nil
}

// ReadFiles is the recorded reply, as a provider's read of its own object
// returns it (provider.FilesReader). spec is not looked at: the entry's
// directory, or its host's on a read of an entry with hosts (withHost),
// holds the reply to its object.
func (rr recordedReplies) ReadFiles(ctx context.Context, _ json.RawMessage, maxBytes int64) ([]provider.File, string, error) {
	files, err := rr.files(ctx, maxBytes)
	return files, "", err
}

// ReadObjects is the objects of the recorded reply, held to q as a
// plugin's read is (provider.Query.Check): one object a file, as JSON, at
// the path the kubernetes provider gives it (replyPath), so a reply
// committed at another path, or an object q does not select, makes the
// entry unknown rather than read as something else (provider.Reader).
func (rr recordedReplies) ReadObjects(ctx context.Context, q provider.Query) ([]provider.Object, string, error) {
	files, err := rr.files(ctx, q.MaxBytes)
	if err != nil {
		return nil, "", err
	}
	objs := make([]provider.Object, 0, len(files))
	for _, f := range files {
		o, err := recordedObject(f)
		if err != nil {
			return nil, "", fmt.Errorf("%s: the recorded reply of entry %q: %w", Key, rr.entry, err)
		}
		objs = append(objs, o)
	}
	if err := q.Check(objs); err != nil {
		return nil, "", fmt.Errorf("%s: the recorded reply of entry %q: %w", Key, rr.entry, err)
	}
	return objs, "", nil
}

// recordedObject is the one object f holds, as JSON, refused unless f is
// at its reply path. Numbers are kept as written, so an integer past 2^53
// reads as the cluster stores it.
func recordedObject(f provider.File) (provider.Object, error) {
	dec := json.NewDecoder(bytes.NewReader(f.Data))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil || doc == nil {
		return provider.Object{}, fmt.Errorf("%s holds no object as JSON: a recorded object is one JSON object a file", f.Path)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return provider.Object{}, fmt.Errorf("%s holds more than one JSON value: a recorded object is one JSON object a file", f.Path)
	}
	meta, _ := doc["metadata"].(map[string]any)
	o := provider.Object{File: f.Path, Doc: doc}
	o.APIVersion, _ = doc["apiVersion"].(string)
	o.Kind, _ = doc["kind"].(string)
	o.Namespace, _ = meta["namespace"].(string)
	o.Name, _ = meta["name"].(string)
	if want := replyPath(o); f.Path != want {
		return provider.Object{}, fmt.Errorf("%s holds %s %s %s/%s, whose reply path is %s; commit it there", f.Path, o.APIVersion, o.Kind, o.Namespace, o.Name, want)
	}
	return o, nil
}

// replyPath is the path of o's file in a kubernetes read's reply:
// <apiVersion>/<kind>/<namespace>/<name>.json, without the namespace for
// a cluster scoped object, as the plugin names it.
func replyPath(o provider.Object) string {
	names := []string{o.APIVersion, o.Kind, o.Namespace, o.Name}
	if o.Namespace == "" {
		names = []string{o.APIVersion, o.Kind, o.Name}
	}
	return path.Join(names...) + ".json"
}

// unwitnessed refuses form, a form of entry that no recorded reply stands
// in for yet, on a witness and on a record: pinned reads pods and the
// objects above them in several reads, and orphans reads what a
// reconciler says of its objects, neither of which a fixture records.
func unwitnessed(ctx context.Context, form string) error {
	if _, ok := check.RealRoot(ctx); ok {
		return fmt.Errorf("%s: a witness cannot stand in for an entry with %s yet, since a fixture records the files of one read and %s reads more; leave the witness off this rule", Key, form, form)
	}
	if check.RecorderOf(ctx) != nil {
		return fmt.Errorf("%s: errata plugin record cannot record an entry with %s, since a fixture records the files of one read and %s reads more", Key, form, form)
	}
	return nil
}

// record hands the recorder of ctx, if any, files, the reply the provider
// name sent the entry ctx runs, and on a read of an entry with hosts, the
// host it was read on (withHost). A file with marks is refused: the
// fixture would drop them, and its witness read their values as literal.
func record(ctx context.Context, name string, files []provider.File) error {
	rec := check.RecorderOf(ctx)
	if rec == nil {
		return nil
	}
	entry, ok := check.EntryOf(ctx)
	if !ok {
		return fmt.Errorf("%s: errata recorded the entry without its name, so it cannot say where its reply goes", Key)
	}
	out := make([]check.Reply, len(files))
	for i, f := range files {
		if len(f.Marks) > 0 {
			return fmt.Errorf("%s: %s marks values of %s that it could not read for sure, and a fixture records files alone, so a witness would read them as literal; record the entry where the provider reads every value, or write the fixture by hand", Key, name, f.Path)
		}
		out[i] = check.Reply{Path: f.Path, Data: f.Data}
	}
	host, ok := hostOn(ctx)
	rec.Add(check.Recorded{Provider: name, Entry: entry, Host: host, OnHost: ok, Files: out})
	return nil
}

// recordObjects hands the recorder of ctx, if any, objs as the files of
// a reply: each object as JSON at its reply path. A Secret is refused,
// whatever its group: a fixture is committed, and its data would be too.
func recordObjects(ctx context.Context, name string, objs []provider.Object) error {
	if check.RecorderOf(ctx) == nil {
		return nil
	}
	files := make([]provider.File, len(objs))
	for i, o := range objs {
		if o.Kind == "Secret" {
			return fmt.Errorf("%s: errata plugin record does not write the Secret %s/%s into a fixture, which is committed with its data; select objects that hold no secret, or write the fixture by hand", Key, o.Namespace, o.Name)
		}
		data, err := json.MarshalIndent(o.Doc, "", "  ")
		if err != nil {
			return fmt.Errorf("%s: the object %s %s from %s: %w", Key, o.Kind, o.Name, o.File, err)
		}
		files[i] = provider.File{Path: o.File, Data: append(data, '\n')}
	}
	return record(ctx, name, files)
}
