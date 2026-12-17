package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// ReadObjects reads the objects q selects through the plugin. It sends a
// read request whose spec is q's selector, and reads each file of the
// reply as the objects of a render's are read (objects), one document or
// more each, at that file's path, with the reconciler the reply gives the
// file (reconcilerOf); it holds them to q (provider.Query.Check). The gap
// is the plugin's: why its live system cannot be reached at all.
func (v *Provider) ReadObjects(ctx context.Context, q provider.Query) ([]provider.Object, string, error) {
	spec, err := json.Marshal(q)
	if err != nil {
		return nil, "", err
	}
	r, gap, err := v.exchange(ctx, wire.OpRead, spec, nil, q.MaxBytes)
	if err != nil || gap != "" {
		return nil, gap, err
	}
	of := make(map[string]*provider.Reconciler, len(r.Reconcilers))
	for _, rc := range r.Reconcilers {
		of[rc.File] = reconcilerOf(rc)
	}
	var objs []provider.Object
	for _, f := range r.Files {
		got, err := objects(f, v.p.desc.Protocol)
		if err != nil {
			return nil, "", fmt.Errorf("plugin %s read %s: %w", v.p.exe.label, f.Path, err)
		}
		for i := range got {
			got[i].Reconciler = of[f.Path]
		}
		objs = append(objs, got...)
	}
	if err := q.Check(objs); err != nil {
		return nil, "", fmt.Errorf("plugin %s: %w", v.p.exe.label, err)
	}
	return objs, "", nil
}

// reconcilerOf is rc, a read reply's reconciler, as the objects of its
// file carry it.
func reconcilerOf(rc wire.Reconciler) *provider.Reconciler {
	out := &provider.Reconciler{
		Kind: rc.Kind, Namespace: rc.Namespace, Name: rc.Name, Unread: rc.Unread,
		Automated: rc.Automated, SelfHeals: rc.SelfHeal, Prunes: rc.Prune,
		Sync: rc.Sync, Phase: rc.Phase, AnyRevision: rc.AnyRevision != nil && *rc.AnyRevision, Interval: time.Duration(rc.Interval) * time.Second,
	}
	for _, s := range rc.Sources {
		out.Sources = append(out.Sources, provider.ReconcilerSource{Repository: s.Repository, Revision: s.Revision, Operated: s.Operated, Compared: s.Compared})
	}
	return out
}

// ReadFiles sends the plugin a read request whose spec is spec, unchanged,
// and returns the reply's files as the plugin named them, checked as every
// reply's are, or the plugin's gap (provider.FilesReader). It reads only a
// spec its plugin may read (rootRecorded): through protocol 4, one a spec
// reply took at load whose root paths the lock records.
func (v *Provider) ReadFiles(ctx context.Context, spec json.RawMessage, maxBytes int64) ([]provider.File, string, error) {
	if err := v.p.rootRecorded(spec); err != nil {
		return nil, "", err
	}
	files, gap, err := v.Read(ctx, spec, maxBytes)
	if err != nil || gap != "" {
		return nil, gap, err
	}
	out := make([]provider.File, len(files))
	for i, f := range files {
		out[i] = provider.File{Path: f.Path, Data: f.Data}
	}
	return out, "", nil
}
