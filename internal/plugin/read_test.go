package plugin

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/provider"
)

// ReadObjects sends the query's selector as the read's spec, with its
// bound, and reads each reply file as an object at that file's path.
// Planted breaks: the query's name left out of the spec; File left empty.
func TestReadObjectsReadsEachFileAsAnObject(t *testing.T) {
	v := kubeProvider(t)
	objs, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Deployment", Namespace: "prod", Name: "api", MaxBytes: 1000})
	if err != nil || gap != "" {
		t.Fatal(err, gap)
	}
	if len(objs) != 1 {
		t.Fatalf("objects %v, want the one named api", objs)
	}
	o := objs[0]
	if got := strings.Join([]string{o.File, o.APIVersion, o.Kind, o.Namespace, o.Name}, " "); got != "apps/v1/Deployment/prod/api.json apps/v1 Deployment prod api" {
		t.Errorf("object %q", got)
	}
	if r := o.Doc["spec"].(map[string]any)["replicas"]; r != 3 {
		t.Errorf("replicas %v", r)
	}
}

// A gap is returned as the plugin gave it, a reply with no file is no
// object, and an object the query did not select is refused. Planted
// breaks: the gap dropped; q.Check not called.
func TestReadObjectsGapAndRefusal(t *testing.T) {
	v := kubeProvider(t)
	if _, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Gap"}); err != nil || !strings.Contains(gap, "no cluster here") {
		t.Errorf("gap %q, %v", gap, err)
	}
	if objs, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "None"}); err != nil || gap != "" || len(objs) != 0 {
		t.Errorf("none: %v %q %v", objs, gap, err)
	}
	if _, _, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Other"}); err == nil || !strings.Contains(err.Error(), "which the read did not select") {
		t.Errorf("another kind: %v", err)
	}
}
