package plugin

import (
	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// AcceptBuilt is d, the description of one result of a build reply in
// protocol, as check holds it, or why errata refuses it: the checks
// errata applies to the build reply of a plugin it runs. A plugin's own
// tests, which run it in their process, hold its replies to them through
// internal/plugin/accepttest, so a reply errata would refuse fails the
// plugin's unit tests and not only the end to end test of its executable.
func AcceptBuilt(d wire.Description, protocol int) (check.Description, error) {
	desc, err := description(d)
	if err != nil {
		return check.Description{}, err
	}
	if err := d.CheckSearches(protocol); err != nil {
		return check.Description{}, err
	}
	return desc, nil
}

// AcceptBuild reads out, the build reply to a request of n entries of a
// plugin whose describe reply is desc, as errata reads the build reply of
// a plugin it runs: it returns the reply's results, or why errata refuses
// the reply. A result that takes its entry writes out a spec of the fields
// desc declares, each of its declared type, and a description AcceptBuilt
// takes in desc's protocol. Its use is AcceptBuilt's.
func AcceptBuild(desc wire.DescribeReply, out []byte, n int) ([]wire.Built, error) {
	p := &Plugin{desc: desc}
	results, err := p.acceptBuild(out, n)
	if err != nil {
		return nil, err
	}
	reply := make([]wire.Built, len(results))
	for i, r := range results {
		reply[i] = r.reply
	}
	return reply, nil
}

// AcceptExtract reads out, a plugin's extract reply to a request that sent
// files under maxBytes for an entry described as d, as errata reads the
// reply of a plugin it runs: it returns the reply and its values as check
// holds them, or why errata refuses the reply. A reply that holds an error
// or no_value has no values. Its use is AcceptBuilt's.
func AcceptExtract(d check.Description, out []byte, files []wire.File, maxBytes int64) (wire.ExtractReply, []check.Value, error) {
	x := &extractor{s: &Spec{res: &result{desc: d}}, limit: maxBytes}
	return x.reply(out, files)
}
