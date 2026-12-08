package encrypted

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/extract/core"
)

// What the kind reads of a SOPS file follows sops 3.13.3 (stores/,
// stores/stores.go, sops.go and aes/cipher.go): a file sops would refuse to
// load or decrypt is refused, naming the line, since its rule cannot be
// vouched for either way.

// encrypted matches a value as sops writes an encrypted one, aes/cipher.go's
// encre: like it, it has no anchor at the end.
var encrypted = regexp.MustCompile(`^ENC\[AES256_GCM,data:(.+),iv:(.+),tag:(.+),type:(.+)\]`)

// metadata is what the kind reads of a SOPS file's sops section: when it
// was last changed, the master keys it is encrypted for, and the rule that
// says which values sops encrypts.
type metadata struct {
	lastModified *core.Node
	recipients   []recipient
	rule         cryptRule
}

// recipient is one master key: its type as the metadata writes it, the
// text sops names it by, the line of the field that names it (its arn,
// recipient or fp, or its entry's when that is missing), and the key group
// it belongs to, "" for the keys at the top of the metadata.
type recipient struct {
	typ, text, group string
	line             int
	notLiteral       bool
}

// cryptRule is the one rule of a file's metadata that says which values
// sops encrypts, by the key it is written as, such as encrypted_regex, and
// its text. A regex that does not compile matches nothing, as sops's
// regexp.Match returns false with the error it drops.
type cryptRule struct {
	kind, text string
	re         *regexp.Regexp
}

// cryptKinds are the metadata keys of the rules, as stores/stores.go names
// them; a file sets one at most.
var cryptKinds = []string{"unencrypted_suffix", "encrypted_suffix", "unencrypted_regex", "encrypted_regex", "unencrypted_comment_regex", "encrypted_comment_regex"}

// readMetadata reads meta, the sops mapping of file, and refuses what
// sops refuses when it loads it: a lastmodified that is no RFC 3339 time,
// more than one rule, a master key with a creation time that is none, and
// no master key at all.
func readMetadata(file string, meta *core.Node) (metadata, error) {
	var md metadata
	if meta.Shape != core.Mapping {
		return md, fmt.Errorf("%s:%d: the sops entry is %s, not a mapping, so sops refuses the file", file, meta.Line, shapeOf(meta))
	}
	var err error
	if md.lastModified, err = metaLastModified(file, meta); err != nil {
		return md, err
	}
	if md.rule, err = readRule(file, meta); err != nil {
		return md, err
	}
	md.recipients, err = metaRecipients(file, meta)
	return md, err
}

// metaLastModified is the scalar of meta's lastmodified, which sops parses
// as an RFC 3339 time and refuses the file without.
func metaLastModified(file string, meta *core.Node) (*core.Node, error) {
	n := meta.Field["lastmodified"]
	if n == nil {
		return nil, fmt.Errorf("%s:%d: the sops metadata has no lastmodified, so sops refuses the file", file, meta.Line)
	}
	text, err := metaText(file, "lastmodified", n)
	if err != nil {
		return nil, err
	}
	if _, err := parseTime(text); err != nil && !n.NotLiteral {
		return nil, fmt.Errorf("%s:%d: lastmodified is %s, which is no RFC 3339 time, so sops refuses the file", file, n.Line, core.Quote(text))
	}
	return n, nil
}

// parseTime parses text as the RFC 3339 time sops writes. It reads the
// time in UTC: time.Parse looks up a numeric offset such as +02:00 in the
// machine's zone, which reads $TZ and opens /etc/localtime, and the plugin
// opens no file. A forbidigo rule in .golangci.yml refuses time.Parse here.
func parseTime(text string) (time.Time, error) {
	return time.ParseInLocation(time.RFC3339, text, time.UTC)
}

// metaText is the text of n, the scalar of a metadata field named what,
// "" for null. A number, a bool, a mapping or a sequence is refused:
// sops's decoder turns a number into text its own way, and refuses a
// mapping or a sequence.
func metaText(file, what string, n *core.Node) (string, error) {
	switch {
	case n.Shape != core.Scalar:
		return "", fmt.Errorf("%s:%d: the sops metadata's %s is %s, not text, so sops refuses the file", file, n.Line, what, shapeOf(n))
	case n.Type == core.TypeNull:
		return "", nil
	case n.Type != core.TypeString:
		return "", fmt.Errorf("%s:%d: the sops metadata's %s is %s, not text; quote it as sops writes it", file, n.Line, what, n.Text)
	}
	return n.Text, nil
}

// readRule is the rule meta sets, or unencrypted_suffix _unencrypted when
// it sets none, as sops reads a file without one.
func readRule(file string, meta *core.Node) (cryptRule, error) {
	var set []cryptRule
	for _, k := range cryptKinds {
		n := meta.Field[k]
		if n == nil {
			continue
		}
		text, err := metaText(file, k, n)
		if err != nil {
			return cryptRule{}, err
		}
		if text != "" {
			set = append(set, cryptRule{kind: k, text: text})
		}
	}
	switch len(set) {
	case 0:
		return cryptRule{kind: "unencrypted_suffix", text: "_unencrypted"}, nil
	case 1:
		r := set[0]
		if strings.HasSuffix(r.kind, "_regex") {
			r.re, _ = regexp.Compile(r.text)
		}
		return r, nil
	}
	return cryptRule{}, fmt.Errorf("%s:%d: the sops metadata sets both %s and %s, and sops refuses a file with more than one of %s", file, meta.Line, set[0].kind, set[1].kind, strings.Join(cryptKinds, ", "))
}

// byComment reports whether the rule chooses by the comments above a
// value, which the kind does not read: whether sops encrypts a value is
// then unknown to it.
func (c cryptRule) byComment() bool { return strings.HasSuffix(c.kind, "_comment_regex") }

// encrypts reports whether sops encrypts a value at the keys path, the
// keys of the mappings from the document down to it, as sops.go's
// shouldBeEncrypted decides for a rule that is not by comment.
func (c cryptRule) encrypts(path []string) bool {
	switch c.kind {
	case "unencrypted_suffix":
		return !slices.ContainsFunc(path, func(k string) bool { return strings.HasSuffix(k, c.text) })
	case "encrypted_suffix":
		return slices.ContainsFunc(path, func(k string) bool { return strings.HasSuffix(k, c.text) })
	case "unencrypted_regex":
		return !c.matches(path)
	}
	return c.matches(path)
}

// matches reports whether the rule's regex matches a key of path; one
// that did not compile matches none.
func (c cryptRule) matches(path []string) bool {
	return c.re != nil && slices.ContainsFunc(path, c.re.MatchString)
}

// The fields that name each type of master key, and how sops writes the
// key's name from them (its ToString). A type with a creation time has it
// parsed as RFC 3339 when sops loads the file.
var keyFields = map[string]struct {
	fields  []string
	join    func(f []string) string
	created bool
}{
	"kms":      {fields: []string{"arn"}, created: true},
	"gcp_kms":  {fields: []string{"resource_id"}, created: true},
	"hckms":    {fields: []string{"key_id"}, created: true},
	"azure_kv": {fields: []string{"vault_url", "name", "version"}, join: func(f []string) string { return f[0] + "/keys/" + f[1] + "/" + f[2] }, created: true},
	"hc_vault": {fields: []string{"vault_address", "engine_path", "key_name"}, join: func(f []string) string { return f[0] + "/v1/" + f[1] + "/keys/" + f[2] }, created: true},
	"age":      {fields: []string{"recipient"}},
	"pgp":      {fields: []string{"fp"}, created: true},
}

// metaRecipients is the master keys of meta, as sops chooses them: the
// lists at its top when one holds a key, and else each group of
// key_groups. A file with neither a key at the top nor a group is refused,
// as sops refuses it; a group that holds no key, such as key_groups: [{}],
// is one sops loads.
func metaRecipients(file string, meta *core.Node) ([]recipient, error) {
	top, err := groupKeys(file, meta, "")
	if err != nil || len(top) > 0 {
		return top, err
	}
	groups := meta.Field["key_groups"]
	if groups == nil || groups.Type == core.TypeNull || groups.Shape == core.Sequence && len(groups.Items) == 0 {
		return nil, fmt.Errorf("%s:%d: the sops metadata names no master key, so sops refuses the file", file, meta.Line)
	}
	return keyGroups(file, groups)
}

// keyGroups is the master keys of each group of groups, the metadata's
// key_groups, with the group as each key's.
func keyGroups(file string, groups *core.Node) ([]recipient, error) {
	if groups.Shape != core.Sequence {
		return nil, fmt.Errorf("%s:%d: the sops metadata's key_groups is %s, not a list, so sops refuses the file", file, groups.Line, shapeOf(groups))
	}
	var out []recipient
	for i, g := range groups.Items {
		if g.Shape != core.Mapping {
			return nil, fmt.Errorf("%s:%d: a key group of the sops metadata is %s, not a mapping, so sops refuses the file", file, g.Line, shapeOf(g))
		}
		keys, err := groupKeys(file, g, fmt.Sprintf("key_groups[%d]", i))
		if err != nil {
			return nil, err
		}
		out = append(out, keys...)
	}
	return out, nil
}

// groupKeys is the master keys of the mapping g, in the order g writes
// their types, each in its list's order.
func groupKeys(file string, g *core.Node, group string) ([]recipient, error) {
	var out []recipient
	for i, k := range g.Keys {
		if _, ok := keyFields[k]; !ok {
			continue
		}
		list := g.Vals[i]
		if list.Shape == core.Scalar && list.Type == core.TypeNull {
			continue
		}
		if list.Shape != core.Sequence {
			return nil, fmt.Errorf("%s:%d: the sops metadata's %s is %s, not a list, so sops refuses the file", file, list.Line, k, shapeOf(list))
		}
		for _, item := range list.Items {
			r, err := readKey(file, k, item)
			if err != nil {
				return nil, err
			}
			r.group = group
			out = append(out, r)
		}
	}
	return out, nil
}

// readKey is the master key of type typ that item writes.
func readKey(file, typ string, item *core.Node) (recipient, error) {
	if item.Shape != core.Mapping {
		return recipient{}, fmt.Errorf("%s:%d: a %s key of the sops metadata is %s, not a mapping, so sops refuses the file", file, item.Line, typ, shapeOf(item))
	}
	kf := keyFields[typ]
	r := recipient{typ: typ, line: item.Line, notLiteral: item.NotLiteral}
	texts := make([]string, len(kf.fields))
	for i, f := range kf.fields {
		n := item.Field[f]
		if n == nil {
			continue
		}
		var err error
		if texts[i], err = metaText(file, typ+" "+f, n); err != nil {
			return recipient{}, err
		}
		r.notLiteral = r.notLiteral || n.NotLiteral
		if i == 0 {
			r.line = n.Line
		}
	}
	r.text = texts[0]
	if kf.join != nil {
		r.text = kf.join(texts)
	}
	if kf.created {
		return r, checkCreated(file, typ, item)
	}
	return r, nil
}

// checkCreated refuses a key whose created_at sops cannot parse as an
// RFC 3339 time, which makes it refuse the file.
func checkCreated(file, typ string, item *core.Node) error {
	n := item.Field["created_at"]
	text := ""
	if n != nil {
		var err error
		if text, err = metaText(file, typ+" created_at", n); err != nil || n.NotLiteral {
			return err
		}
	}
	if _, err := parseTime(text); err != nil {
		line := item.Line
		if n != nil {
			line = n.Line
		}
		return fmt.Errorf("%s:%d: the %s key's created_at is %s, which is no RFC 3339 time, so sops refuses the file", file, line, typ, core.Quote(text))
	}
	return nil
}

// errNotEncrypted is the refusal of a value sops would decrypt and cannot.
var errNotEncrypted = errors.New("sops cannot decrypt the file")

// mark marks not literal each value of doc that sops holds encrypted,
// written as sops writes one, and each value the rule may have encrypted
// when the rule chooses by comment. A value the rule has sops encrypt that
// is written plain makes sops refuse to decrypt the file, so it is refused
// here, naming its line: but for null and the empty string, which sops
// decrypts to themselves. path is the keys from the document down to n.
func (md metadata) mark(file string, n *core.Node, path []string) error {
	switch n.Shape {
	case core.Mapping:
		for i, k := range n.Keys {
			if err := md.mark(file, n.Vals[i], append(path, k)); err != nil {
				return err
			}
		}
		return nil
	case core.Sequence:
		for _, it := range n.Items {
			if err := md.mark(file, it, path); err != nil {
				return err
			}
		}
		return nil
	case core.Scalar:
	}
	return md.markValue(file, n, path)
}

// sopsText is the text an encrypted value of a SOPS file is read as, in
// place of its ciphertext, which would otherwise reach errata's output: a
// rule's message, SARIF and the CI log, read by people who may not read
// the repository.
const sopsText = "ENC[AES256_GCM]"

// markValue is mark of one scalar value. A value under a tag errata does
// not know is not literal, but sops reads the tag's text, and refuses to
// decrypt it under the rule as it refuses any plain value.
func (md metadata) markValue(file string, n *core.Node, path []string) error {
	switch {
	case n.Type == core.TypeString && encrypted.MatchString(n.Text):
		n.Text, n.NotLiteral = sopsText, true
	case md.rule.byComment():
		n.NotLiteral = true
	case n.Type == core.TypeNull || n.Type == core.TypeString && n.Text == "":
	case md.rule.encrypts(path):
		return fmt.Errorf("%s:%d: %w: the value at %s is written plain, and the file's %s %s has sops encrypt it", file, n.Line, errNotEncrypted, core.Quote(strings.Join(path, ":")), md.rule.kind, core.Quote(md.rule.text))
	}
	return nil
}
