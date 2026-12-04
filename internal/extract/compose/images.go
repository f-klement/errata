package compose

import (
	"maps"
	"slices"

	"github.com/compose-spec/compose-go/v2/types"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// imageChoice is how the image kind chooses the compose reader: by a name
// docker compose finds a project's file by (chooses), after the Dockerfile
// and Helm values readers and before the manifest reader, which reads the
// same file and finds no workload in it.
var imageChoice = check.ImageChoice{Order: 30, Chooses: chooses}

// imageRead is the image kind's reader of file: Images', with the YAML
// parser the facade hands it.
func imageRead(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	return Images(file, maxBytes, p.Noted)
}

// Images builds the extractor of the image every service of the Compose
// file names, active or not, in the project's effective configuration: the
// image key of each service as docker compose config writes it, at the
// file and line that set it, with the service as its origin, service
// "name", the services in the order of their names. A service with no
// image, one docker compose builds and names itself, gives none. It reads
// the file as Every does, the override beside it merged over it, and keeps
// what the read marks not literal: an image that looks up a variable no
// .env file sets, and every image of a project merged from several files or
// services in which some file looks one up (tainted). The image extractor
// builds it.
func Images(file string, maxBytes int64, parse Parser) (check.Extractor, error) {
	src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(kindKey)
	if err != nil {
		return nil, err
	}
	return extractor{Source: src, files: []core.Source{src}, parse: parse, images: true}, nil
}

// images is the image of each service of p, active or not, by the
// services' names, each with the service as its origin.
func (l *loader) images(p *project) ([]check.Value, error) {
	proj, err := l.load(p, nil, true)
	if err != nil {
		return nil, err
	}
	all := proj.AllServices()
	out := []check.Value{}
	for _, s := range slices.Sorted(maps.Keys(all)) {
		vs, err := l.image(p, s, all[s])
		if err != nil {
			return nil, err
		}
		for _, v := range vs {
			v.Key, v.HasKey = "", false
			v.Origin = "service " + core.Quote(s)
			out = append(out, v)
		}
	}
	return out, nil
}

// image is the image the service svc of p names, none when it names none,
// refused where a source the shell fills in may name one (leaves).
func (l *loader) image(p *project, name string, svc types.ServiceConfig) ([]check.Value, error) {
	t, err := serviceTree(svc)
	if err != nil {
		return nil, err
	}
	leaves, err := l.leaves(p, name, t, []string{"image"})
	if err != nil {
		return nil, err
	}
	return l.located(p, name, t, leaves)
}
