package gitlabci

import (
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// imageChoice is how the image kind chooses the gitlab-ci reader: by the
// name GitLab reads a project's configuration from, after the Compose
// reader and before the manifest reader, which reads the same file and
// finds no workload in it.
var imageChoice = check.ImageChoice{Order: 40, Chooses: chooses}

// imageRead is the image kind's reader of file: Images', with the YAML
// parser the facade hands it.
func imageRead(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	return Images(file, maxBytes, p.NotedYAML11Bools)
}

// Images builds the extractor of the images every job of the GitLab CI file
// runs in: its image and each of its services, the job's own after extends
// or the default's it inherits, each at the line that names it, with the
// job and the keyword as its origin, job "build" image or job "build"
// services[1], the jobs in the order the file and its includes list them.
// An image is the keyword's string, or the name of its mapping. One that
// names a variable GitLab expands, such as $CI_REGISTRY_IMAGE/app, is not
// literal, nor is one Psych reads as no string, as Build reads every
// keyword. A hidden job, a global keyword, a job with no image and a
// trigger job, which runs no container, give none. The image extractor
// builds it.
func Images(file string, maxBytes int64, parse Parser) (check.Extractor, error) {
	src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(kindKey)
	if err != nil {
		return nil, err
	}
	return extractor{Source: src, parse: parse, images: true}, nil
}

// everyImage returns the images of every job that runs, at most limit of
// them and max_bytes in all.
func (c *config) everyImage(limit int) ([]check.Value, error) {
	out := []check.Value{}
	var total int64
	for _, job := range c.top.Keys {
		if runsNoJob(job) {
			continue
		}
		vs, err := c.jobImages(job)
		if err != nil {
			return nil, err
		}
		if out, err = c.appendJob(out, &total, vs, job, limit); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// jobImages is the image and the services the job name runs in, each with
// the keyword as its origin; none for a trigger job.
func (c *config) jobImages(name string) ([]check.Value, error) {
	job, err := c.jobToRun(name)
	if err != nil {
		return nil, err
	}
	if t, err := c.field(job, "trigger"); err != nil || t != nil {
		return nil, err
	}
	s := valueSink{c: c}
	image, err := c.keywordOf(job, "image")
	if err != nil {
		return nil, err
	}
	if err := c.imageOf(&s, image, "image"); err != nil {
		return nil, err
	}
	services, err := c.keywordOf(job, "services")
	if err != nil || services == nil {
		return s.out, err
	}
	return s.out, c.servicesOf(&s, services)
}

// servicesOf adds to s the image of each item of the services list n, as
// GitLab flattens it.
func (c *config) servicesOf(s *valueSink, n *core.Node) error {
	if n.Shape != core.Sequence {
		return fmt.Errorf("%s: services is %s, not a list of images", c.at(n), shapeName(n))
	}
	items, err := c.flatten(n, 0)
	if err != nil {
		return err
	}
	for i, it := range items {
		if err := c.imageOf(s, it, "services["+strconv.Itoa(i)+"]"); err != nil {
			return err
		}
	}
	return nil
}

// imageOf adds to s the image n names, with origin (imageName). A null,
// none or the empty string adds nothing: the runner runs a job whose image
// is empty in its own default image, which the file does not name.
func (c *config) imageOf(s *valueSink, n *core.Node, origin string) error {
	n, err := c.imageName(n, origin)
	if err != nil || n == nil || n.Type == core.TypeNull {
		return err
	}
	if err := s.add("", n, n.Line, n.Text, true); err != nil {
		return err
	}
	if v := &s.out[len(s.out)-1]; v.Text != "" || v.NotLiteral {
		v.Origin = origin
		return nil
	}
	s.out = s.out[:len(s.out)-1]
	return nil
}

// imageName is the scalar that names the image n writes: n, or the name of
// a mapping, as GitLab takes "the full name of the image" in either form.
// It is nil for none; any other form is refused.
func (c *config) imageName(n *core.Node, origin string) (*core.Node, error) {
	if n == nil {
		return nil, nil
	}
	if n.Shape == core.Mapping {
		name, err := c.field(n, "name")
		if err != nil {
			return nil, err
		}
		if name == nil {
			return nil, fmt.Errorf("%s: %s is a mapping with no name, which GitLab requires", c.at(n), origin)
		}
		n = name
	}
	if n.Shape != core.Scalar {
		return nil, fmt.Errorf("%s: %s is %s, not an image's name", c.at(n), origin, shapeName(n))
	}
	return n, nil
}
