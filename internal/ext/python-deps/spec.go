package pythondeps

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core/pep508"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the python-deps kind: the package's name as the
// entry writes it, and as PEP 503 folds it, which every name a file holds is
// compared in.
type spec struct {
	name, want string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Name *string `json:"name"`
}

// maxName is the longest name that loads, in bytes, as the dependency
// kind's.
const maxName = 1024

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. A name
// is the letters, digits, ., _ and - that PyPI's and conda's names are
// written in.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Name == nil {
		return spec{}, errors.New("name is required: the package's name, such as numpy")
	}
	n := *r.Name
	switch {
	case n == "":
		return spec{}, errors.New("name is empty; write the package's name, such as numpy")
	case len(n) > maxName:
		return spec{}, fmt.Errorf("name is %d bytes long, over the limit of %d", len(n), maxName)
	}
	for i := range len(n) {
		if c := n[i]; !isNameByte(c) {
			return spec{}, fmt.Errorf("name is %s; a package's name holds letters, digits, ., _ and - alone", strconv.Quote(n))
		}
	}
	return spec{name: n, want: pep508.Normalize(n)}, nil
}

// isNameByte reports whether c may stand in a package's name.
func isNameByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '_' || c == '-'
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Name string `json:"name"`
	}{s.name})
	return out
}

// is reports whether written names the package, as PEP 503 folds names.
func (s spec) is(written string) bool { return pep508.Normalize(written) == s.want }
