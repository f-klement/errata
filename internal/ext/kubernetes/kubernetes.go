// Package kubernetes is the Kubernetes provider plugin, errata-ext-kubernetes.
// Its render operation turns a Helm chart or a kustomization, handed to it
// as bytes, into the objects they describe, with Helm's and Kustomize's Go
// libraries in process: no helm or kustomize binary, no cluster and no
// network (ADR 0024).
//
// Helm and Kustomize link packages that can reach the network and start
// programs, so this package is not held to plugin-is-offline. It stays
// offline by what it refuses, each refusal with a test seen failing on a
// planted break: a kustomization, or a plugin config it names, that names a
// location errata did not send, a URL or a git address (checkKustomizations);
// a chart that calls lookup (offline); a chart whose Chart.yaml names a
// dependency its charts directory does not hold (checkVendored); a
// values.schema.json that refers outside itself (validateSchemas). Behind
// them, Offline puts a transport that refuses every request in place of
// http.DefaultTransport, empties the process's PATH, so no git is found,
// and points its HTTP proxy at a closed local port. The depguard rule
// kubernetes-renders and a test of cmd/errata-ext-kubernetes name exactly
// the packages it may link beyond the offline set, and a test of this
// package's source holds its use of os and net/http to offline.go.
//
// A chart renders once. Every object of a template whose parse tree can
// reach a value errata cannot vouch for, such as a random function, the
// clock or the Capabilities (reach.go), carries wire.NotLiteralAnnotation
// in the reply. In a reply of protocol 6, where the template's varying
// source writes only some scalars of its objects, a second render shows
// which (narrow.go), and each object carries their paths in
// wire.NotLiteralPathsAnnotation instead.
//
// The plugin's read reaches a cluster, through internal/ext/kubernetes/cluster,
// which this package does not import: the command hands it to Main as an
// Online, and a render request never reaches it (ADR 0025).
package kubernetes

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name.
const Name = "kubernetes"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-kubernetes/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// Spec is what one render reads, as a render request's spec writes it: the
// directory to render, relative to the root with /, and the settings in the
// config's order. Helm reads three: release, the release name, release by
// default; namespace, the release's namespace (Spec.namespace); values, a
// values file, which may be given more than once, a later file overriding
// an earlier one. Kustomize reads none. Predict is set when errata sends
// the objects to the plugin's predict next: that predict's settings.
type Spec struct {
	Dir      string    `json:"dir"`
	Settings []Setting `json:"settings"`
	Predict  *Next     `json:"predict,omitempty"`
}

// Next is the predict a render's objects are sent to: its settings, as the
// predict's spec writes them.
type Next struct {
	Settings []Setting `json:"settings"`
}

// Setting is one of a render's settings.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ParseSpec reads a render request's spec strictly: dir is required, and a
// member the spec does not define is refused, as the protocol asks.
func ParseSpec(raw json.RawMessage) (Spec, error) {
	var s Spec
	if err := wire.DecodeSpec(raw, &s); err != nil {
		return Spec{}, err
	}
	if s.Dir == "" || path.Clean(s.Dir) != s.Dir || path.IsAbs(s.Dir) || strings.HasPrefix(s.Dir, "../") || s.Dir == ".." {
		return Spec{}, fmt.Errorf("dir %q is not a directory inside the root written with /", s.Dir)
	}
	return s, nil
}

// helmSettings are the settings of a Helm render, from s.
type helmSettings struct {
	release, namespace string
	values             []string
}

// settings reads s's settings for Helm, refusing a key it does not read and
// release or namespace given twice.
func (s Spec) settings() (helmSettings, error) {
	h := helmSettings{release: "release"}
	seen := map[string]bool{}
	for _, st := range s.Settings {
		switch st.Key {
		case "values":
			h.values = append(h.values, st.Value)
			continue
		case "release":
			h.release = st.Value
		case "namespace":
			h.namespace = st.Value
		default:
			return h, fmt.Errorf("setting %q is none of release, namespace and values", st.Key)
		}
		if seen[st.Key] {
			return h, fmt.Errorf("setting %q is given twice", st.Key)
		}
		seen[st.Key] = true
	}
	var err error
	h.namespace, err = s.namespace(h.namespace, seen["namespace"])
	return h, err
}

// namespace is the release's namespace, given own, the render's namespace
// setting, which named says was set. A render whose objects are read as
// rendered takes own, or default, as helm template does. A render whose
// objects a predict applies next is rendered for the namespace the predict
// applies in, since a chart is applied in the namespace it is rendered
// for: own, or the predict's when own is not set. Two that disagree, and
// neither, are refused: a chart that writes .Release.Namespace into an
// object would otherwise send it to a namespace the predict does not
// apply in, and errata does not guess default.
func (s Spec) namespace(own string, named bool) (string, error) {
	if s.Predict == nil && !named {
		return "default", nil
	}
	if s.Predict == nil {
		return own, nil
	}
	theirs := settingOf(s.Predict.Settings, "namespace")
	switch {
	case own != "" && theirs != "" && own != theirs:
		return "", fmt.Errorf("settings render for the namespace %s and predict applies in %s; a chart is applied in the namespace it is rendered for, so name it once", own, theirs)
	case own == "" && theirs == "":
		return "", errors.New("the chart's objects are applied in its release's namespace, and neither settings nor predict names one; set namespace, the one a reconciler applies the chart in, under predict")
	}
	return cmp.Or(own, theirs), nil
}

// settingOf is the value of the first of ss named key, or "".
func settingOf(ss []Setting, key string) string {
	for _, s := range ss {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}

// Render renders the chart or kustomization at spec's dir from files, the
// request's files, and returns one file for each source an object came
// from: its path, and the objects as YAML documents in the order the render
// produced them. A dir that holds Chart.yaml is a chart, one that holds a
// kustomization file a kustomization. The files returned hold at most
// maxBytes in paths and bytes together, the bound errata holds a render
// reply to. protocol is the request's: from 6 on an object may be marked
// by the paths a varying source writes, and below it such an object is
// marked whole, since an older errata reads no paths. A panic in Helm or
// Kustomize, which a hostile input can cause, is the render's error, so
// the plugin still replies.
func Render(spec Spec, files []wire.File, maxBytes int64, protocol int) (_ []wire.File, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: the render failed: %v", spec.Dir, r)
		}
	}()
	Offline()
	in := index(files)
	var objs []object
	switch {
	case in.has(path.Join(spec.Dir, "Chart.yaml")):
		objs, err = renderHelm(spec, in, maxBytes, protocol >= wire.Protocol6)
	case kustomizationIn(in, spec.Dir) != "":
		objs, err = renderKustomize(spec, in)
	default:
		return nil, fmt.Errorf("%s holds neither Chart.yaml nor a kustomization file among the files errata sent", spec.Dir)
	}
	if err != nil {
		return nil, err
	}
	return bySource(objs, maxBytes)
}

// object is one rendered object, the file it came from, and whether
// errata cannot vouch for its values (notLiteral), or for those at paths,
// RFC 6901 pointers into doc.
type object struct {
	source     string
	doc        map[string]any
	notLiteral bool
	paths      []string
}

// errTooLarge is the error of a render whose objects come to more than
// maxBytes.
func errTooLarge(maxBytes int64) error {
	return fmt.Errorf("the rendered objects come to more than max_bytes, %d; raise max_bytes to render this source", maxBytes)
}

// bySource groups objs by their source, in path order, each group's
// documents in render order, as YAML (writeDocs). An object that is not
// literal carries the annotation wire.NotLiteralAnnotation. Each file is
// written through a writer that refuses the byte past maxBytes, paths and
// bytes of all the files together, so a reply never grows past the bound
// it is held to.
func bySource(objs []object, maxBytes int64) ([]wire.File, error) {
	var order []string
	docs := map[string][][]byte{}
	for _, o := range objs {
		if _, ok := docs[o.source]; !ok {
			order = append(order, o.source)
		}
		d, err := yaml.Marshal(annotated(o))
		if err != nil {
			return nil, err
		}
		docs[o.source] = append(docs[o.source], d)
	}
	slices.SortFunc(order, cmp.Compare)
	out := make([]wire.File, 0, len(order))
	left := maxBytes
	for _, src := range order {
		if left -= int64(len(src)); left < 0 {
			return nil, errTooLarge(maxBytes)
		}
		var b bytes.Buffer
		if err := writeDocs(&boundedWriter{w: &b, left: &left}, docs[src]); err != nil {
			return nil, errTooLarge(maxBytes)
		}
		out = append(out, wire.File{Path: src, Data: b.Bytes()})
	}
	return out, nil
}

// annotated is o's document, with wire.NotLiteralAnnotation set to "true"
// in its metadata's annotations when o is not literal, or else
// wire.NotLiteralPathsAnnotation set to its paths as a JSON array when it
// has any. Only a render of protocol 6 gives an object paths (renderHelm).
func annotated(o object) map[string]any {
	key, value := wire.NotLiteralAnnotation, "true"
	switch {
	case o.notLiteral:
	case len(o.paths) > 0:
		raw, _ := json.Marshal(o.paths)
		key, value = wire.NotLiteralPathsAnnotation, string(raw)
	default:
		return o.doc
	}
	meta, ok := o.doc["metadata"].(map[string]any)
	if !ok {
		meta = map[string]any{}
		o.doc["metadata"] = meta
	}
	notes, ok := meta["annotations"].(map[string]any)
	if !ok {
		notes = map[string]any{}
		meta["annotations"] = notes
	}
	notes[key] = value
	return o.doc
}

// errFull is what a boundedWriter returns for the byte past its bound.
var errFull = errors.New("past the bound")

// boundedWriter writes to w until left bytes are spent, shared by every
// writer that points at left, and refuses a write past it whole.
type boundedWriter struct {
	w    io.Writer
	left *int64
}

// Write writes p when it fits in what is left.
func (b *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > *b.left {
		return 0, errFull
	}
	*b.left -= int64(len(p))
	return b.w.Write(p)
}

// writeDocs writes docs as one YAML stream, each document after a --- line
// and ending in a line end, added when the document left it out.
func writeDocs(w io.Writer, docs [][]byte) error {
	for _, d := range docs {
		if _, err := io.WriteString(w, "---\n"); err != nil {
			return err
		}
		if _, err := w.Write(d); err != nil {
			return err
		}
		if len(d) > 0 && d[len(d)-1] != '\n' {
			if _, err := io.WriteString(w, "\n"); err != nil {
				return err
			}
		}
	}
	return nil
}

// files are a request's files by path.
type files map[string][]byte

// index is fs by path.
func index(fs []wire.File) files {
	out := make(files, len(fs))
	for _, f := range fs {
		out[f.Path] = f.Data
	}
	return out
}

// has reports whether p is one of the files.
func (in files) has(p string) bool {
	_, ok := in[p]
	return ok
}

// isDir reports whether some file lies under the directory p.
func (in files) isDir(p string) bool {
	for f := range in {
		if _, ok := within(p, f); ok {
			return true
		}
	}
	return false
}

// within is p relative to dir, and whether p lies under dir. Both are
// clean paths relative to the root, so every path lies under ".", the
// root itself, which no path names with a leading "./".
func within(dir, p string) (string, bool) {
	if dir == "." {
		return p, true
	}
	return strings.CutPrefix(p, dir+"/")
}
