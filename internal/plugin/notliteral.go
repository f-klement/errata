package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// notLiteralMember is what the not_literal member costs a reply besides
// its value.
const notLiteralMember = int64(len(`,"not_literal":`))

// checkNotLiteral refuses not_literal in a reply of a protocol before 7,
// which does not define it, or to anything but read, and an entry that
// names no file of r or a file another names too, that has no paths, or
// whose paths do not each name a node of its file's JSON document
// (provider.Spans). It returns what the member costs r, as
// checkReconcilers returns the reconcilers' cost.
func checkNotLiteral(protocol int, op string, r wire.ProviderReply) (int64, error) {
	if r.NotLiteral == nil {
		return 0, nil
	}
	if protocol < wire.Protocol7 {
		return 0, fmt.Errorf("protocol %d has no member not_literal", protocol)
	}
	if op != wire.OpRead {
		return 0, errors.New("only a read reply holds not_literal")
	}
	if err := checkMarkEntries(r); err != nil {
		return 0, err
	}
	data, err := json.Marshal(r.NotLiteral)
	return notLiteralMember + int64(len(data)), err
}

// checkMarkEntries refuses an entry of r's not_literal that names no file
// of r or a file another names too, that has no paths, or whose paths do
// not each name a node of its file's JSON document.
func checkMarkEntries(r wire.ProviderReply) error {
	files := make(map[string][]byte, len(r.Files))
	for _, f := range r.Files {
		files[f.Path] = f.Data
	}
	named := make(map[string]bool, len(r.NotLiteral))
	for i, n := range r.NotLiteral {
		data, ok := files[n.File]
		switch {
		case !ok:
			return fmt.Errorf("not_literal %d names the file %s, which the reply does not hold", i+1, strconv.Quote(n.File))
		case named[n.File]:
			return fmt.Errorf("not_literal %d names the file %s, which an earlier one names", i+1, strconv.Quote(n.File))
		case len(n.Paths) == 0:
			return fmt.Errorf("not_literal %d, of the file %s, names no path", i+1, strconv.Quote(n.File))
		}
		if _, err := provider.Spans(data, n.Paths); err != nil {
			return fmt.Errorf("not_literal %d, of the file %s: %w", i+1, strconv.Quote(n.File), err)
		}
		named[n.File] = true
	}
	return nil
}

// marksOf are the paths r's not_literal names for each file, by its path.
func marksOf(r wire.ProviderReply) map[string][]string {
	out := make(map[string][]string, len(r.NotLiteral))
	for _, n := range r.NotLiteral {
		out[n.File] = n.Paths
	}
	return out
}
