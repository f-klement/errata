package ansible

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// yamlOrgTags are the tags of YAML's own domain a PyYAML SafeLoader
// constructs, in yaml.v3's short form, which a verbatim
// !<tag:yaml.org,2002:str> and a %TAG handle for the domain take too.
// ansible-galaxy loads a requirements file with that loader, and refuses
// a file with any other tag (measured on ansible-core 2.21.5).
var yamlOrgTags = map[string]bool{
	"!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true, "!!binary": true,
	"!!timestamp": true, "!!set": true, "!!omap": true, "!!pairs": true, "!!seq": true, "!!map": true,
}

// loaderTags are the tags Ansible's DataLoader constructs: YAML's own,
// and Ansible's !unsafe, !vault and !vault-encrypted. The loader stops on
// a file with any other tag, such as !foo, !!python/str or
// !ansible.builtin.unsafe, with "Could not determine a constructor for the
// tag" (measured on ansible-core 2.21.5).
var loaderTags = map[string]bool{"!unsafe": true, "!vault": true, "!vault-encrypted": true}

// inventoryTag reports whether Ansible's DataLoader takes tag.
func inventoryTag(tag string) bool { return yamlOrgTags[tag] || loaderTags[tag] }

// galaxyTag reports whether ansible-galaxy's safe loader takes tag.
func galaxyTag(tag string) bool { return yamlOrgTags[tag] }

// tagError is the refusal of a file with a tag its loader cannot
// construct. The loader refuses the whole file, so errata reads none of
// it, and an inventory so refused is no file for the ini plugin either:
// Ansible's ini plugin then fails on the same text.
type tagError struct {
	line int
	tag  string
	who  string
}

func (e *tagError) Error() string {
	return fmt.Sprintf("line %d: the tag %s, which %s has no constructor for, so it refuses the whole file", e.line, e.tag, e.who)
}

// foreignTag is the first tag in data, a YAML file errata's reader has
// read, that takes refuses, as a tagError naming who, or nil. The yaml
// reader notes no key's tag, so foreignTag reads the file's yaml.v3 nodes
// again and walks every node and every key, in the file's order. A file
// with no ! writes no tag and is not read again. yaml.v3 marks a node
// TaggedStyle for any tag the file wrote but the non-specific !, which
// both loaders take as no tag. !!merge is refused too, even on a key <<,
// where PyYAML may take it: errata has not measured that.
func foreignTag(data []byte, takes func(string) bool, who string) error {
	if bytes.IndexByte(data, '!') < 0 {
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		}
		if err := docTag(&doc, takes, who); err != nil {
			return err
		}
	}
}

// docTag is foreignTag of doc, one document of the file.
func docTag(doc *yaml.Node, takes func(string) bool, who string) error {
	stack := []*yaml.Node{doc}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Style&yaml.TaggedStyle != 0 && !takes(n.ShortTag()) {
			return &tagError{line: n.Line, tag: n.ShortTag(), who: who}
		}
		for i := len(n.Content) - 1; i >= 0; i-- {
			stack = append(stack, n.Content[i])
		}
	}
	return nil
}
