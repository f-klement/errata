package rendered

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"

	"github.com/f-klement/errata/internal/provider"
)

// sentObjects are the objects of each file of files, its YAML or JSON
// documents in order, by the file's path. An empty document is left out.
// They are decoded as the Kubernetes plugin decodes what it applies, with
// apimachinery's decoder, whose sigs.k8s.io/yaml reads YAML 1.1: the plain
// key on is the key "true" there, and so on the server, where YAML 1.2
// would keep it as "on" and report the server's "true" as a field git does
// not write.
func sentObjects(files []provider.File) (map[string][]map[string]any, error) {
	out := map[string][]map[string]any{}
	for _, f := range files {
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(f.Data), 4096)
		for n := 1; ; n++ {
			var doc map[string]any
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %s: document %d: %w", AppliedKey, f.Path, n, err)
			}
			if doc != nil {
				out[f.Path] = append(out[f.Path], doc)
			}
		}
	}
	return out, nil
}
