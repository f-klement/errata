// Package imageref reads a container image reference, such as nginx:1.27 or
// ghcr.io/org/app@sha256:..., into its parts as docker and containerd read
// it. It parses with github.com/distribution/reference, the package both
// tools parse a reference with, and so follows the grammar of the OCI
// distribution specification that package documents, with Docker Hub's
// normalisation: a name with no registry is on docker.io, a name of one
// part on docker.io is in the library/ namespace, and index.docker.io is
// docker.io. agree's compare: image and the assert helper image_ref() both
// call it, so the two never read one reference two ways.
//
// A reference that holds a variable, a template or any other text the
// grammar has no place for, such as ${REGISTRY}/app or {{ .Values.tag }},
// is no reference: Parse refuses it rather than return parts that look
// literal.
package imageref

import (
	"fmt"
	"strings"

	"github.com/distribution/reference"
)

// MaxLength is the longest reference, in bytes, Parse reads; a longer one
// is refused before the grammar sees it. The grammar holds a name to 255
// bytes and a tag to 128, and a sha512 digest is 135, so no reference a
// registry takes comes near it.
const MaxLength = 1024

// DefaultTag is the tag docker pull reads a reference with neither a tag
// nor a digest as.
const DefaultTag = "latest"

// Ref is a reference's parts, normalised as docker reads them.
type Ref struct {
	// Registry is the registry's host, and its port when the reference
	// writes one: docker.io for a reference that names none.
	Registry string
	// Repository is the path in the registry, library/nginx for nginx on
	// Docker Hub.
	Repository string
	// Tag is the tag the reference writes, DefaultTag when it writes
	// neither a tag nor a digest, and "" when it writes a digest alone.
	Tag string
	// Digest is the digest the reference writes, such as sha256:..., or "".
	Digest string
}

// Name is the registry and the repository: docker.io/library/nginx.
func (r Ref) Name() string { return r.Registry + "/" + r.Repository }

// String is the reference written out whole, normalised:
// docker.io/library/nginx:latest for nginx.
func (r Ref) String() string {
	s := r.Name()
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// Parse reads s as a reference. A reference over MaxLength bytes, or one
// the grammar refuses, is an error that says why: an upper case letter in
// the repository, an empty one, a tag or digest of the wrong form, or
// anything else the grammar has no place for. So is a name whose first
// component holds a dot but is no host, such as a_b.c/app: the parser
// keeps it off Docker Hub, since it has a dot, and takes it as no
// registry either, since a host holds no _, so it names no registry
// docker could pull it from.
func Parse(s string) (Ref, error) {
	if len(s) > MaxLength {
		return Ref{}, fmt.Errorf("the reference is %d bytes, over the limit of %d", len(s), MaxLength)
	}
	named, err := reference.ParseNormalizedNamed(s)
	if err != nil {
		return Ref{}, err
	}
	r := Ref{Registry: reference.Domain(named), Repository: reference.Path(named)}
	if r.Registry == "" {
		return Ref{}, fmt.Errorf("%s names no registry: its first component is no host, and its dot keeps it off Docker Hub", s)
	}
	if t, ok := named.(reference.Tagged); ok {
		r.Tag = t.Tag()
	}
	if d, ok := named.(reference.Digested); ok {
		r.Digest = d.Digest().String()
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = DefaultTag
	}
	return r, nil
}

// Disagree is the first pair of refs, by their indices, that do not name
// one image, and ok false when every pair does. Two references name one
// image when their names and their tags are equal, the registry's host
// in any case, since a host name is one in any case and distribution keeps
// the case a reference writes, and their digests are
// equal where both write one. A digest one reference writes and the other
// does not decides nothing. The pair is either the first reference and
// the first whose name or tag differs from it, or the first reference
// that writes a digest and the first whose digest differs from that one.
func Disagree(refs []Ref) (first, second int, ok bool) {
	digested := -1
	for i, r := range refs {
		if !sameName(r, refs[0]) || r.Tag != refs[0].Tag {
			return 0, i, true
		}
		if r.Digest == "" {
			continue
		}
		if digested < 0 {
			digested = i
		} else if r.Digest != refs[digested].Digest {
			return digested, i, true
		}
	}
	return 0, 0, false
}

// sameName reports whether a and b name one repository: the registries
// equal in any case, the repositories equal as written.
func sameName(a, b Ref) bool {
	return strings.EqualFold(a.Registry, b.Registry) && a.Repository == b.Repository
}
