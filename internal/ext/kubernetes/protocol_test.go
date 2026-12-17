package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// respond is the reply to request, failing the test on an error.
func respond(t *testing.T, request string) string {
	t.Helper()
	reply, err := Respond(t.Context(), []byte(request), Online{})
	if err != nil {
		t.Fatalf("Respond(%s): %v", request, err)
	}
	return string(reply)
}

// Describe chooses the newest of protocols 2 and 4 that errata offers,
// with render alone: 4 from an errata that offers it, 2 from one that
// offers up to 3, which reads no reconciler; 6 when errata offers it,
// whose render marks paths; and lists 2, 4 and 6 when errata offers none.
// Planted breaks: Protocol (1) in place of Protocol2; operations naming
// extract; 2 chosen when 4 is offered; 4 chosen when it is not; 6 left
// out of speaks.
func TestDescribeChoosesProtocol2(t *testing.T) {
	for offered, want := range map[string]string{
		`[1,2]`:         `{"protocol":2,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`,
		`[1,2,3]`:       `{"protocol":2,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`,
		`[1,2,3,4]`:     `{"protocol":4,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`,
		`[1,2,3,4,5]`:   `{"protocol":4,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`,
		`[1,2,3,4,5,6]`: `{"protocol":6,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`,
		`[1]`:           `{"protocols":[2,4,6],"name":"kubernetes","version":"0.0.0-dev"}`,
		`[1,3]`:         `{"protocols":[2,4,6],"name":"kubernetes","version":"0.0.0-dev"}`,
	} {
		if got := respond(t, `{"op":"describe","protocols":`+offered+`}`); got != want {
			t.Errorf("describe offering %s = %s, want %s", offered, got, want)
		}
	}
}

// A render request replies with the files Render returns, and a chart it
// cannot render, or a spec it does not read, with an error, which errata
// reads as a reply. Planted break: a render error returned as Respond's
// error, which errata reads as a broken plugin.
func TestARenderRequestRepliesWithFilesOrAnError(t *testing.T) {
	req := func(spec string, files map[string]string) string {
		b, err := json.Marshal(wire.ProviderRequest{Protocol: 2, Op: "render", Spec: json.RawMessage(spec), Files: tree(files), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	chart := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n"}
	var r wire.ProviderReply
	if err := wire.Decode([]byte(respond(t, req(`{"dir":"c","settings":[{"key":"release","value":"x"}]}`, chart))), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Files) != 1 || r.Files[0].Path != "c/templates/a.yaml" || !bytes.Contains(r.Files[0].Data, []byte("kind: ConfigMap")) {
		t.Errorf("reply files = %+v", r.Files)
	}
	for spec, want := range map[string]string{
		`{"dir":"c","settings":[{"key":"colour","value":"x"}]}`: `"error":`,
		`{"dir":"nowhere"}`:     "holds neither Chart.yaml nor a kustomization file",
		`{"dir":"c","extra":1}`: `"error":`,
		`{"dir":"../c"}`:        `"error":`,
	} {
		if got := respond(t, req(spec, chart)); !strings.HasPrefix(got, `{"error":`) || !strings.Contains(got, want) {
			t.Errorf("spec %s: reply %s, want an error containing %s", spec, got, want)
		}
	}
}

// A request that breaks the protocol is Respond's error: an op the plugin
// does not provide, a render in protocol 1 or 3, and what is not JSON.
// Planted break: the protocol check removed.
func TestARequestThatBreaksTheProtocolIsAnError(t *testing.T) {
	for request, want := range map[string]string{
		`{"op":"extract","protocol":2}`:                                            `the request's op is "extract", none of describe, render`,
		`{"protocol":1,"op":"render","spec":{"dir":"c"},"files":[],"max_bytes":1}`: "written in protocol 1, and errata-ext-kubernetes speaks 2, 4 and 6",
		`{"protocol":3,"op":"render","spec":{"dir":"c"},"files":[],"max_bytes":1}`: "written in protocol 3, and errata-ext-kubernetes speaks 2, 4 and 6",
		`[`:                            "the request is no JSON object",
		`{"op":"render","protocol":2}`: "",
	} {
		_, err := Respond(t.Context(), []byte(request), Online{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Respond(%s) = %v, want an error containing %q", request, err, want)
		}
	}
}

// Main writes the reply and exits 0, or names the plugin on stderr and
// exits 2.
func TestMainExitsByTheReply(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"describe","protocols":[2]}`), &out, &errs, Online{}); code != 0 || !strings.Contains(out.String(), `"operations":["render"]`) || errs.Len() != 0 {
		t.Errorf("describe: exit %d, out %q, err %q", code, out.String(), errs.String())
	}
	out.Reset()
	if code := Main(strings.NewReader(`{"op":"x"}`), &out, &errs, Online{}); code != 2 || out.Len() != 0 || !strings.HasPrefix(errs.String(), "errata-ext-kubernetes: ") {
		t.Errorf("a bad op: exit %d, out %q, err %q", code, out.String(), errs.String())
	}
}

// The operations the command hands over are described, with the variables
// they need, and each request of one goes to it decoded, and a render
// request never does. An operation not handed over is not provided.
// Planted breaks: describe leaving env out; a render request sent to Read;
// operations naming predict while Predict is nil; env named with render
// alone.
func TestOnlineOperationsAreDescribedAndServed(t *testing.T) {
	var got []wire.ProviderRequest
	gap := "no cluster"
	online := Online{Env: []string{"KUBECONFIG", "HOME"}, Read: func(_ context.Context, req wire.ProviderRequest) wire.ProviderReply {
		got = append(got, req)
		return wire.ProviderReply{Gap: &gap}
	}}
	reply, err := Respond(t.Context(), []byte(`{"op":"describe","protocols":[1,2]}`), online)
	if want := `{"protocol":2,"name":"kubernetes","version":"0.0.0-dev","operations":["render","read"],"env":["KUBECONFIG","HOME"]}`; err != nil || string(reply) != want {
		t.Errorf("describe = %s, %v; want %s", reply, err, want)
	}
	reply, err = Respond(t.Context(), []byte(`{"protocol":2,"op":"read","spec":{"kind":"Deployment"},"files":[],"max_bytes":7}`), online)
	if err != nil || string(reply) != `{"gap":"no cluster"}` || len(got) != 1 || got[0].MaxBytes != 7 || string(got[0].Spec) != `{"kind":"Deployment"}` {
		t.Errorf("read = %s, %v; Read got %+v", reply, err, got)
	}
	render := `{"protocol":2,"op":"render","spec":{"dir":"c"},"files":[],"max_bytes":7}`
	if reply, err = Respond(t.Context(), []byte(render), online); err != nil || !strings.HasPrefix(string(reply), `{"error":`) || len(got) != 1 {
		t.Errorf("render = %s, %v; Read got %d requests, want the one read", reply, err, len(got))
	}
	if _, err := Respond(t.Context(), []byte(`{"protocol":2,"op":"predict","spec":{},"files":[],"max_bytes":7}`), online); err == nil || !strings.Contains(err.Error(), "none of describe, render, read") {
		t.Errorf("predict with no Predict: %v", err)
	}
	if _, err := Respond(t.Context(), []byte(`{"protocol":1,"op":"read","spec":{},"files":[],"max_bytes":7}`), online); err == nil || !strings.Contains(err.Error(), "protocol 1") {
		t.Errorf("read in protocol 1: %v", err)
	}
	// Variables with no operation that reaches a cluster are not named:
	// render gets none.
	reply, err = Respond(t.Context(), []byte(`{"op":"describe","protocols":[2]}`), Online{Env: []string{"KUBECONFIG"}})
	if want := `{"protocol":2,"name":"kubernetes","version":"0.0.0-dev","operations":["render"]}`; err != nil || string(reply) != want {
		t.Errorf("describe of render alone = %s, %v; want %s", reply, err, want)
	}
}
