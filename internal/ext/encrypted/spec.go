package encrypted

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The reads an entry chooses between, by its read field.
const (
	readKeys         = "keys"         // the key paths of a SOPS file, the keys of a SealedSecret's encryptedData
	readValues       = "values"       // the values a path selects in a SOPS file or a SealedSecret
	readRecipients   = "recipients"   // the master keys a SOPS file is encrypted for
	readLastModified = "lastmodified" // a SOPS file's sops.lastmodified
	readScope        = "scope"        // a SealedSecret's sealing scope
	readSecretKeys   = "secret_keys"  // name/key of each key a Secret, a SealedSecret or a SOPS Secret makes
	readSecretRefs   = "secret_refs"  // name/key of each key a workload reads from a Secret
)

// reads are the values read takes, in the order a refusal lists them.
var reads = []string{readKeys, readValues, readRecipients, readLastModified, readScope, readSecretKeys, readSecretRefs}

// keyTypes are the types of master key a SOPS file names, as its metadata
// writes them, in the order a refusal lists them.
var keyTypes = []string{"kms", "gcp_kms", "hckms", "azure_kv", "hc_vault", "age", "pgp"}

// spec is one entry of the encrypted kind.
type spec struct {
	read     string
	pathText string
	path     core.Path
	name     string
	hasName  bool
	keyType  string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Read *string `json:"read"`
	Path *string `json:"path"`
	Name *string `json:"name"`
	Type *string `json:"type"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Read == nil {
		return spec{}, errors.New("read is required: one of " + strings.Join(reads, ", "))
	}
	s := spec{read: *r.Read}
	if !slices.Contains(reads, s.read) {
		return spec{}, fmt.Errorf("read is %s, which is none of %s", strconv.Quote(s.read), strings.Join(reads, ", "))
	}
	if err := s.takePath(r.Path); err != nil {
		return spec{}, err
	}
	if err := s.takeName(r.Name); err != nil {
		return spec{}, err
	}
	return s, s.takeType(r.Type)
}

// takePath reads path, which read: values requires and no other read
// takes.
func (s *spec) takePath(p *string) error {
	if s.read != readValues {
		if p != nil {
			return fmt.Errorf("path is for read: values, and this entry reads %s", s.read)
		}
		return nil
	}
	if p == nil {
		return errors.New("read: values needs path, the value to read, such as data.password; read: keys lists the paths a file holds")
	}
	var err error
	s.pathText = *p
	s.path, err = core.CheckPath(Name, *p)
	return err
}

// takeName reads name, which keeps the objects of one Secret's name: it
// is refused with recipients and lastmodified, which read a SOPS file's
// metadata and no object.
func (s *spec) takeName(n *string) error {
	if n == nil {
		return nil
	}
	if s.read == readRecipients || s.read == readLastModified {
		return fmt.Errorf("name keeps the SealedSecrets, Secrets or references of one name, and read: %s reads a SOPS file's metadata, which has none", s.read)
	}
	if *n == "" {
		return errors.New("name is empty; a Secret's name is never empty")
	}
	s.name, s.hasName = *n, true
	return nil
}

// takeType reads type, which keeps one type of master key: only read:
// recipients takes it.
func (s *spec) takeType(t *string) error {
	if t == nil {
		return nil
	}
	if s.read != readRecipients {
		return fmt.Errorf("type keeps one type of master key, for read: recipients, and this entry reads %s", s.read)
	}
	if !slices.Contains(keyTypes, *t) {
		return fmt.Errorf("type is %s, which is none of %s", strconv.Quote(*t), strings.Join(keyTypes, ", "))
	}
	s.keyType = *t
	return nil
}

// written is the spec as a build reply carries it: each field the entry
// sets.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Read string  `json:"read"`
		Path string  `json:"path,omitempty"`
		Name *string `json:"name,omitempty"`
		Type string  `json:"type,omitempty"`
	}{s.read, s.pathText, s.namePtr(), s.keyType})
	return out
}

// namePtr is the spec's name, nil when it sets none.
func (s spec) namePtr() *string {
	if !s.hasName {
		return nil
	}
	return &s.name
}

// keeps reports whether the spec keeps an object or a reference of a
// Secret named name: every one when it names none.
func (s spec) keeps(name string) bool { return !s.hasName || name == s.name }

// nothing is the no value message of an extract that found no source of
// what the spec reads in files files.
func (s spec) nothing(files int) string {
	of := ""
	if s.hasName {
		of = " named " + core.Quote(s.name)
	}
	what := map[string]string{
		readKeys:         "is a SOPS file or holds a SealedSecret" + of,
		readValues:       "is a SOPS file or holds a SealedSecret" + of,
		readRecipients:   "is a SOPS file",
		readLastModified: "is a SOPS file",
		readScope:        "holds a SealedSecret" + of,
		readSecretKeys:   "holds a Secret or a SealedSecret" + of,
		readSecretRefs:   "holds a workload that reads a key of a Secret" + of,
	}[s.read]
	return fmt.Sprintf("none of the %d files %s", files, what)
}
