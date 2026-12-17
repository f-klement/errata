package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Online is what the plugin does that reaches a cluster: Read, and Predict.
// Package cluster provides them, and the command hands them to Main, so
// this package, which renders, links nothing that reaches the network
// beyond what Helm and Kustomize link (ADR 0025). Env are the variables
// they need, which describe names. An operation left nil is not provided.
type Online struct {
	Env     []string
	Read    Operation
	Predict Operation
}

// Operation answers one read or predict request, already decoded and in
// protocol 2 or 4, with its reply: files, an error or a gap. A read
// reply names the reconcilers of its objects in protocol 4 alone.
type Operation func(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply

// Main runs the plugin: it reads one request from stdin, writes the reply
// to stdout, and returns the process's exit status. A request it cannot
// answer is reported on stderr with status 2. online are the operations
// that reach a cluster. A render whose heap passes heapLimit is answered
// with an error at once, and the process's exit, which the caller makes
// with the status Main returns, ends the render.
func Main(stdin io.Reader, stdout, stderr io.Writer, online Online) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = respondBounded(request, online, heapLimit(request)); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-kubernetes:", err)
		return 2
	}
	return 0
}

// The bound on a render's heap: heapBase bytes beyond the heap at the
// start, and heapFactor times the request's max_bytes. Helm writes a
// template's output into a buffer of its own and Kustomize builds its
// objects in memory, so neither can be stopped at the byte past max_bytes;
// the heap is the bound that holds while they run. heapPoll is how often
// it is read.
const (
	heapBase   = 64 << 20
	heapFactor = 8
	heapPoll   = 5 * time.Millisecond
)

// heapLimit is the bound on the heap of a render of request, from the
// heap now (heapBound).
func heapLimit(request []byte) uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return heapBound(m.HeapAlloc, request)
}

// heapBound is the bound on the heap of a render of request when the heap
// stands at heap: heap, plus heapBase, plus heapFactor times the
// request's max_bytes, 0 for a request that holds none or a negative one.
func heapBound(heap uint64, request []byte) uint64 {
	var head struct {
		MaxBytes int64 `json:"max_bytes"`
	}
	_ = json.Unmarshal(request, &head)
	return heap + heapBase + heapFactor*uint64(max(head.MaxBytes, 0))
}

// respondBounded is respondWithin for a render, and Respond for any other
// request. The bound is on what Helm and Kustomize hold in memory; a read
// or a predict holds what the cluster sends, which max_bytes bounds as it
// arrives, so the render's bound would refuse a large answer it can give.
func respondBounded(request []byte, online Online, limit uint64) ([]byte, error) {
	if !bounded(request) {
		return Respond(context.Background(), request, online)
	}
	return respondWithin(request, online, limit)
}

// bounded reports whether request is held to the heap bound: a render, or
// a request whose op cannot be read, which Respond refuses.
func bounded(request []byte) bool {
	var head struct {
		Op string `json:"op"`
	}
	return json.Unmarshal(request, &head) != nil || head.Op == wire.OpRender
}

// respondWithin is Respond, or a reply with an error once the process's
// heap passes limit. Respond runs on a goroutine of its own, which is left
// running then: only the process's exit stops Helm or Kustomize.
func respondWithin(request []byte, online Online, limit uint64) ([]byte, error) {
	reply, _, err := respondWatched(request, online, limit)
	return reply, err
}

// respondWatched is respondWithin, with a channel closed once Respond has
// returned, so a test waits for a render it left running before the next
// test renders.
func respondWatched(request []byte, online Online, limit uint64) ([]byte, <-chan struct{}, error) {
	type result struct {
		reply []byte
		err   error
	}
	done := make(chan result, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		reply, err := Respond(context.Background(), request, online)
		done <- result{reply, err}
	}()
	tick := time.NewTicker(heapPoll)
	defer tick.Stop()
	var m runtime.MemStats
	for {
		select {
		case r := <-done:
			return r.reply, finished, r.err
		case <-tick.C:
			if runtime.ReadMemStats(&m); m.HeapAlloc > limit {
				msg := fmt.Sprintf("the render's heap passed %d bytes, the bound of %d MiB and %d times max_bytes; raise max_bytes to render this source", limit, heapBase>>20, heapFactor)
				reply, err := json.Marshal(wire.ProviderReply{Error: &msg})
				return reply, finished, err
			}
		}
	}
}

// Respond reads one request and returns the reply to write. The plugin
// speaks protocols 2 and 4 and provides render, and each operation of online that
// is set (docs/plugin-protocol.md). An error is a request the plugin
// cannot answer, such as one that breaks the protocol or asks for an
// operation it does not provide; a chart or kustomization it cannot
// render is a reply with an error, which makes the rule unknown. A render
// request never reaches online: renderReply is not handed it.
func Respond(ctx context.Context, request []byte, online Online) ([]byte, error) {
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(request, &head); err != nil {
		return nil, fmt.Errorf("the request is no JSON object: %w", err)
	}
	switch head.Op {
	case wire.OpDescribe:
		return describe(request, online)
	case wire.OpRender:
		return renderReply(request)
	}
	if op := online.of(head.Op); op != nil {
		return onlineReply(ctx, request, op)
	}
	return nil, fmt.Errorf("the request's op is %s, none of %s", strconv.Quote(head.Op), strings.Join(append([]string{wire.OpDescribe}, online.operations()...), ", "))
}

// of is the operation of o that op names, nil when o does not provide it.
func (o Online) of(op string) Operation {
	switch op {
	case wire.OpRead:
		return o.Read
	case wire.OpPredict:
		return o.Predict
	}
	return nil
}

// operations are the operations the plugin provides with o: render, and
// each of o's that is set.
func (o Online) operations() []string {
	ops := []string{wire.OpRender}
	for _, op := range []string{wire.OpRead, wire.OpPredict} {
		if o.of(op) != nil {
			ops = append(ops, op)
		}
	}
	return ops
}

// speaks are the versions of the protocol the plugin speaks, lowest
// first: 2; 4, whose read reply adds the reconciler of each object; and 6,
// whose render reply may mark an object by the paths a varying source
// writes (ADR 0041).
var speaks = []int{wire.Protocol2, wire.Protocol4, wire.Protocol6}

// describe replies to a describe request: the newest version of speaks
// that errata offers, with the operations the plugin provides, and the
// variables online's need when it provides one; else the versions the
// plugin speaks. An errata that does not offer 4 reads no reconciler, so
// the plugin sends none (ADR 0034).
func describe(request []byte, online Online) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	chosen := 0
	for _, v := range speaks {
		if slices.Contains(req.Protocols, v) {
			chosen = v
		}
	}
	if chosen == 0 {
		return json.Marshal(wire.Version{Protocols: speaks, Name: Name, Version: Version})
	}
	reply := wire.DescribeReply{Protocol: chosen, Name: Name, Version: Version, Operations: online.operations()}
	if len(reply.Operations) > 1 {
		reply.Env = online.Env
	}
	return json.Marshal(reply)
}

// onlineReply replies to a read or predict request with what op answers.
func onlineReply(ctx context.Context, request []byte, op Operation) ([]byte, error) {
	req, err := providerRequest(request)
	if err != nil {
		return nil, err
	}
	return json.Marshal(op(ctx, req))
}

// renderReply replies to a render request with the files Render returns, or
// with the error it failed with.
func renderReply(request []byte) ([]byte, error) {
	req, err := providerRequest(request)
	if err != nil {
		return nil, err
	}
	spec, err := ParseSpec(req.Spec)
	var files []wire.File
	if err == nil {
		files, err = Render(spec, req.Files, req.MaxBytes, req.Protocol)
	}
	if err != nil {
		msg := err.Error()
		return json.Marshal(wire.ProviderReply{Error: &msg})
	}
	return json.Marshal(wire.ProviderReply{Files: files})
}

// providerRequest decodes a render, read or predict request, and refuses
// one in a protocol the plugin does not speak.
func providerRequest(request []byte) (wire.ProviderRequest, error) {
	var req wire.ProviderRequest
	if err := wire.Decode(request, &req); err != nil {
		return req, err
	}
	if !slices.Contains(speaks, req.Protocol) {
		return req, fmt.Errorf("the request is written in protocol %d, and errata-ext-kubernetes speaks 2, 4 and 6", req.Protocol)
	}
	return req, nil
}
