package plugin

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/f-klement/errata/internal/provider"
)

// ReadObjects reads the objects q selects through the plugin. It sends a
// read request whose spec is q's selector, and reads each file of the
// reply as the objects of a render's are read (objects), one document or
// more each, at that file's path; it holds them to q (provider.Query.Check).
// The gap is the plugin's: why its live system cannot be reached at all.
func (v *Provider) ReadObjects(ctx context.Context, q provider.Query) ([]provider.Object, string, error) {
	spec, err := json.Marshal(q)
	if err != nil {
		return nil, "", err
	}
	files, gap, err := v.Read(ctx, spec, q.MaxBytes)
	if err != nil || gap != "" {
		return nil, gap, err
	}
	var objs []provider.Object
	for _, f := range files {
		got, err := objects(f)
		if err != nil {
			return nil, "", fmt.Errorf("plugin %s read %s: %w", v.p.exe.label, f.Path, err)
		}
		objs = append(objs, got...)
	}
	if err := q.Check(objs); err != nil {
		return nil, "", fmt.Errorf("plugin %s: %w", v.p.exe.label, err)
	}
	return objs, "", nil
}
