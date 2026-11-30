package githubactions

import (
	"fmt"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// imageChoice is how the image kind chooses the github-actions reader: by
// a workflow's place in .github/workflows, after the GitLab CI reader and
// before the manifest reader, which reads the same file and finds no
// workload in it.
var imageChoice = check.ImageChoice{Order: 50, Chooses: chooses}

// imageRead is the image kind's reader of file: Images', with the YAML
// parser the facade hands it.
func imageRead(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	return Images(file, maxBytes, p.Noted)
}

// Images builds the extractor of the images every job of the workflow file
// runs in: its container and each of its services, a string or the image
// of a mapping, each at the line that names it, with the job and the key
// as its origin, job "test" container or job "test" service "db", the jobs
// and the services in the file's order. An image that names the job's
// matrix gives one value for each combination, with the combination as its
// condition, as Build reads a job's key; one with any other ${{ }}
// expression is not literal. A job that calls a reusable workflow, a job
// with no container, and an image written as the empty string, with which
// GitHub starts no container, give none. Steps that run docker:// actions
// are not read. The image extractor builds it.
func Images(file string, maxBytes int64, parse Parser) (check.Extractor, error) {
	src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(kindKey)
	if err != nil {
		return nil, err
	}
	return extractor{Source: src, parse: parse, every: true, images: true}, nil
}

// everyImage returns the images of every job, at most limit of them and
// max_bytes in all.
func (w *workflow) everyImage(jobs *core.Node, limit int) ([]check.Value, error) {
	all := &allValues{w: w, out: []check.Value{}, limit: limit}
	for i, name := range jobs.Keys {
		if err := w.jobImages(name, jobs.Vals[i], all); err != nil {
			return nil, err
		}
	}
	return all.out, nil
}

// jobImages adds to all the container and the services the job name runs
// in. A job that calls a reusable workflow gives none.
func (w *workflow) jobImages(name string, job *core.Node, all *allValues) error {
	if job.Shape != core.Mapping {
		return fmt.Errorf("%s: line %d: job %s is %s, not a mapping", w.file, job.Line, core.Quote(name), shapeName(job))
	}
	if job.Field["uses"] != nil {
		return nil
	}
	m, err := w.jobMatrix(name, job)
	if err != nil {
		return err
	}
	origin := "job " + core.Quote(name)
	if err := w.image(all, m, job.Field["container"], origin+" container"); err != nil {
		return err
	}
	services := job.Field["services"]
	if services == nil {
		return nil
	}
	if services.Shape != core.Mapping {
		return fmt.Errorf("%s:%d: the services of job %s are %s, not a mapping of services", w.file, services.Line, core.Quote(name), shapeName(services))
	}
	for i, s := range services.Keys {
		if err := w.image(all, m, services.Vals[i], origin+" service "+core.Quote(s)); err != nil {
			return err
		}
	}
	return nil
}

// image adds to all the image n names, with origin, for each job of the
// matrix m it names (imageNode), but for an image that is the empty
// string, with which GitHub starts no container.
func (w *workflow) image(all *allValues, m *jobMatrix, n *core.Node, origin string) error {
	n, err := w.imageNode(n, origin)
	if err != nil || n == nil {
		return err
	}
	vs, err := w.values([]candidate{{n, inJob}}, m)
	if err != nil {
		return err
	}
	started := vs[:0]
	for _, v := range vs {
		if v.Text != "" || v.NotLiteral {
			started = append(started, v)
		}
	}
	return all.keep(started, origin)
}

// imageNode is the scalar that names the image n writes: n, or the image
// of a mapping, as GitHub takes "the Docker image to use" in either form.
// It is nil for a null, or none; a mapping with no image and any other
// form are refused.
func (w *workflow) imageNode(n *core.Node, origin string) (*core.Node, error) {
	if n != nil && n.Shape == core.Mapping {
		if n = n.Field["image"]; n == nil {
			return nil, fmt.Errorf("%s: %s has no image, which GitHub requires", w.file, origin)
		}
	}
	switch {
	case n == nil || n.Type == core.TypeNull && n.Shape == core.Scalar:
		return nil, nil
	case n.Shape != core.Scalar:
		return nil, fmt.Errorf("%s:%d: %s is %s, not an image's name", w.file, n.Line, origin, shapeName(n))
	}
	return n, nil
}
