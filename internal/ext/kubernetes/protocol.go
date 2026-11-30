package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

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
// protocol 2, with its reply: files, an error or a gap.
type Operation func(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply

// Main runs the plugin: it reads one request from stdin, writes the reply
// to stdout, and returns the process's exit status. A request it cannot
// answer is reported on stderr with status 2. online are the operations
// that reach a cluster.
func Main(stdin io.Reader, stdout, stderr io.Writer, online Online) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = Respond(context.Background(), request, online); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-kubernetes:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. The plugin
// speaks protocol 2 and provides render, and each operation of online that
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

// describe replies to a describe request: protocol 2 with the operations
// the plugin provides, and the variables online's need when it provides
// one, when errata offers 2; else the versions the plugin speaks.
func describe(request []byte, online Online) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if !slices.Contains(req.Protocols, wire.Protocol2) {
		return json.Marshal(wire.Version{Protocols: []int{wire.Protocol2}, Name: Name, Version: Version})
	}
	reply := wire.DescribeReply{Protocol: wire.Protocol2, Name: Name, Version: Version, Operations: online.operations()}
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
		files, err = Render(spec, req.Files, req.MaxBytes)
	}
	if err != nil {
		msg := err.Error()
		return json.Marshal(wire.ProviderReply{Error: &msg})
	}
	return json.Marshal(wire.ProviderReply{Files: files})
}

// providerRequest decodes a render, read or predict request, and refuses
// one in another protocol than 2.
func providerRequest(request []byte) (wire.ProviderRequest, error) {
	var req wire.ProviderRequest
	if err := wire.Decode(request, &req); err != nil {
		return req, err
	}
	if req.Protocol != wire.Protocol2 {
		return req, fmt.Errorf("the request is written in protocol %d, and errata-ext-kubernetes speaks %d", req.Protocol, wire.Protocol2)
	}
	return req, nil
}
