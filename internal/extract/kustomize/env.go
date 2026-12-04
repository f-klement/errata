package kustomize

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// envFile is the values the env file r, which the file of l names, gives
// the spec's key, read once in a read. kustomize loads it through its
// default load restrictor, which refuses a file whose links lead out of
// the kustomization file's directory, and so does the read.
func (w *walk) envFile(l level, r ref) ([]check.Value, error) {
	at := fmt.Sprintf("%s:%d: the env file %s", l.file, r.line, core.Quote(r.text))
	if r.notLiteral {
		return nil, fmt.Errorf("%s is a path a template engine computes, so errata cannot tell which file it reads", at)
	}
	p := path.Join(l.dir, r.text)
	if _, err := core.CheckSource(kindKey, p, 0); err != nil || path.IsAbs(r.text) {
		return nil, fmt.Errorf("%s is outside the repository, which errata does not read", at)
	}
	real, err := w.reader.Resolved(core.Source{File: p})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", at, err)
	}
	if !below(real, l.dir) {
		return nil, fmt.Errorf("%s leads to %s, outside the kustomization file's directory %s, which kustomize's default load restrictor refuses", at, core.Quote(real), core.Quote(l.dir))
	}
	if vs, ok := w.envs[real]; ok {
		return vs, nil
	}
	data, err := w.read(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", at, err)
	}
	vs, err := envValues(p, data, w.x.spec.Key)
	w.envs[real] = vs
	return vs, err
}

// below reports whether p is under the directory dir; every path inside
// the repository is under its top, ".".
func below(p, dir string) bool {
	return dir == "." || strings.HasPrefix(p, dir+"/")
}

// envName is a name kustomize takes as an env file's key, Kubernetes's
// IsEnvVarName.
var envName = regexp.MustCompile(`^[-._a-zA-Z][-._a-zA-Z0-9]*$`)

// envValues are the values the env file file, of the bytes data, gives
// key, read as kustomize v0.21's keyValuesFromLine reads each line: a byte
// order mark off the first, the blanks at its start off, a line that is
// then empty or starts with # passed over, and the rest split at its first
// =. kustomize's line scanner ends a line at LF alone, with a CR before it
// dropped, so a line that holds a CR anywhere else is refused: kustomize
// reads it as part of one line where errata numbers it as two. A key that
// is no environment variable name, and a line that is not UTF-8, are
// refused, as kustomize refuses them. A line as long as the scanner's
// limit is refused too: keyValuesFromLines never asks the scanner for its
// error, so kustomize drops that line and every one after it, and errata
// would rather refuse than read less. v0.21 gives a line of the key with
// no = the empty value, and keeps the quotes around a value; earlier
// releases took the first from the environment kustomize runs in and the
// second without its quotes, and errata cannot tell which release builds,
// so neither value is literal.
func envValues(file string, data []byte, key string) ([]check.Value, error) {
	var out []check.Value
	n := 0
	for line := range bytes.Lines(data) {
		n++
		v, ok, err := envLine(bytes.TrimSuffix(line, []byte("\n")), n, key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if ok {
			v.At = check.Location{File: file, Line: n}
			out = append(out, v)
		}
	}
	return out, nil
}

// envLine is the value line n of an env file, its LF taken off, gives key,
// and whether it gives one.
func envLine(line []byte, n int, key string) (check.Value, bool, error) {
	line, err := readable(line, n)
	if err != nil {
		return check.Value{}, false, err
	}
	if n == 1 {
		line = bytes.TrimPrefix(line, []byte("\uFEFF"))
	}
	s := strings.TrimLeftFunc(string(line), unicode.IsSpace)
	if s == "" || s[0] == '#' {
		return check.Value{}, false, nil
	}
	k, v, eq := strings.Cut(s, "=")
	if !envName.MatchString(k) {
		return check.Value{}, false, core.LineError(n, "%s is no environment variable name, which kustomize refuses", core.Quote(k))
	}
	if k != key {
		return check.Value{}, false, nil
	}
	return check.Value{Text: v, Key: k, HasKey: true, NotLiteral: !eq || unquote(v) != v}, true, nil
}

// readable is line n of an env file, its LF taken off, with its CR off as
// kustomize's line scanner drops it, or the refusal of a line kustomize
// refuses, drops or reads otherwise than errata: one as long as the
// scanner's limit, which counts the CR, one that is not UTF-8, and one that
// holds a CR before its end.
func readable(line []byte, n int) ([]byte, error) {
	if len(line) >= bufio.MaxScanTokenSize {
		return nil, core.LineError(n, "the line is %d bytes long, as long as kustomize's line scanner reads, so kustomize drops it and every line after it", len(line))
	}
	line = bytes.TrimSuffix(line, []byte("\r"))
	switch {
	case !utf8.Valid(line):
		return nil, core.LineError(n, "the line is not UTF-8, which kustomize refuses")
	case bytes.IndexByte(line, '\r') >= 0:
		return nil, core.LineError(n, "the line holds a carriage return before its end, which kustomize reads as part of the line and errata as a line end")
	}
	return line, nil
}
