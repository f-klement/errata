package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The formats a firewall entry reads. A file does not say which tool loads
// it: ufw's user.rules and user6.rules are one grammar for two tools, and
// an address of either family may stand in neither, so the spec names it.
const (
	formatIPTables  = "iptables"
	formatIP6Tables = "ip6tables"
	formatNftables  = "nftables"
)

// spec is one entry of the firewall kind: the format its files are in and,
// for nftables, the directory of the repository that stands for the host's
// /etc, where nft looks for an include. etc is "" when the spec leaves it
// out: each file's own directory then stands for /etc.
type spec struct {
	format string
	etc    string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Format *string `json:"format"`
	Etc    *string `json:"etc"`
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
	if r.Format == nil {
		return spec{}, errors.New("format is required: iptables or ip6tables for a file iptables-restore or ip6tables-restore loads, such as ufw's user.rules and user6.rules, nftables for a file nft -f loads")
	}
	switch *r.Format {
	case formatIPTables, formatIP6Tables, formatNftables:
	default:
		return spec{}, fmt.Errorf("format is %s; write iptables, ip6tables or nftables", strconv.Quote(*r.Format))
	}
	s := spec{format: *r.Format}
	if r.Etc == nil {
		return s, nil
	}
	if s.format != formatNftables {
		return spec{}, errors.New("etc names where nft looks for an include, so it goes with format: nftables alone")
	}
	etc, err := checkDir(*r.Etc)
	if err != nil {
		return spec{}, err
	}
	s.etc = etc
	return s, nil
}

// checkDir refuses a directory that is not a clean path of the repository:
// empty, absolute, with a .. or a \, or written otherwise than path.Clean
// writes it. "." is the repository's top.
func checkDir(dir string) (string, error) {
	switch {
	case dir == "":
		return "", errors.New("etc is empty; write the directory that stands for /etc, such as hosts/gw/etc, or leave it out")
	case strings.HasPrefix(dir, "/") || strings.Contains(dir, `\`):
		return "", fmt.Errorf("etc %s is no path of the repository: write it relative to the top, with /", strconv.Quote(dir))
	case path.Clean(dir) != dir:
		return "", fmt.Errorf("etc %s is not written clean; write %s", strconv.Quote(dir), strconv.Quote(path.Clean(dir)))
	case dir == ".." || strings.HasPrefix(dir, "../"):
		return "", fmt.Errorf("etc %s is outside the repository", strconv.Quote(dir))
	}
	return dir, nil
}

// written is the spec as a build reply carries it: etc only when it names
// one.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Format string `json:"format"`
		Etc    string `json:"etc,omitempty"`
	}{s.format, s.etc})
	return out
}

// label is the kind as a message names it, with the format.
func (s spec) label() string {
	return "firewall, " + s.format
}

// read returns the records of files, in the order the tool loads them, or
// why a file cannot be read as the tool reads it. budget bounds the work of
// one request: no read builds more tokens than max_bytes allows.
func (s spec) read(files []wire.File, maxBytes int64) ([]record, error) {
	if s.format == formatNftables {
		return readNftables(files, s.etc, maxBytes)
	}
	family := "ip"
	if s.format == formatIP6Tables {
		family = "ip6"
	}
	var out []record
	for _, f := range files {
		recs, err := readRestore(f, family)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	return out, nil
}
