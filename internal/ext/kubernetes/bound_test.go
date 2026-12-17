package kubernetes

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A chart whose output passes max_bytes is refused for its size before
// its documents are parsed: output that is not YAML is refused as too
// large, not as broken. Planted break: outputBound returning nil.
func TestOutputPastMaxBytesIsRefusedBeforeItIsParsed(t *testing.T) {
	m := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": "{{ repeat 4096 \"{\" }}\n"}
	_, err := Render(Spec{Dir: "c"}, tree(m), 1024, wire.Protocol4)
	if err == nil || !strings.Contains(err.Error(), "more than max_bytes, 1024") {
		t.Errorf("output past max_bytes: %v", err)
	}
	_, err = Render(Spec{Dir: "c"}, tree(m), 1<<20, wire.Protocol4)
	if err == nil || strings.Contains(err.Error(), "max_bytes") {
		t.Errorf("the same output within max_bytes: %v, want a parse error", err)
	}
}

// renderRequest is a protocol 2 render request of files at max_bytes.
func renderRequest(t *testing.T, m map[string]string, maxBytes int64) []byte {
	t.Helper()
	b, err := json.Marshal(wire.ProviderRequest{Protocol: 2, Op: "render", Spec: json.RawMessage(`{"dir":"c"}`), Files: tree(m), MaxBytes: maxBytes})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A render whose heap passes its limit is the render's error, in a reply
// errata reads. Planted break: respondWatched never reading the heap.
func TestARenderPastItsHeapIsAnError(t *testing.T) {
	m := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": "{{ range until 2000 }}apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n---\n{{ end }}"}
	reply, finished, err := respondWatched(renderRequest(t, m, 1<<20), Online{}, 0)
	<-finished
	if err != nil || !strings.Contains(string(reply), `"error":"the render's heap passed 0 bytes`) {
		t.Errorf("respondWithin at a limit of 0 = %s, %v", reply, err)
	}
}

// The heap bound holds a render alone: a read or a predict that answers
// after a poll of the heap past a limit of 0 still gives its reply.
// Planted breaks: respondBounded calling respondWithin for every op;
// bounded answering false for a render.
func TestOnlyARenderIsHeldToTheHeapBound(t *testing.T) {
	gap := "no cluster"
	slow := func(context.Context, wire.ProviderRequest) wire.ProviderReply {
		time.Sleep(20 * heapPoll)
		return wire.ProviderReply{Gap: &gap}
	}
	online := Online{Read: slow, Predict: slow}
	for _, op := range []string{"read", "predict"} {
		reply, err := respondBounded([]byte(`{"protocol":2,"op":"`+op+`","spec":{"kind":"Deployment"},"files":[],"max_bytes":7}`), online, 0)
		if err != nil || string(reply) != `{"gap":"no cluster"}` {
			t.Errorf("%s at a heap limit of 0 = %s, %v; want the operation's reply", op, reply, err)
		}
	}
	for request, want := range map[string]bool{
		`{"protocol":2,"op":"render","spec":{"dir":"c"},"files":[],"max_bytes":7}`: true,
		`{"protocol":2,"op":"read","spec":{},"files":[],"max_bytes":7}`:            false,
		`{"protocol":2,"op":"predict","spec":{},"files":[],"max_bytes":7}`:         false,
		`{"op":"describe","protocols":[2]}`:                                        false,
		`not json`:                                                                 true,
	} {
		if got := bounded([]byte(request)); got != want {
			t.Errorf("bounded(%s) = %v, want %v", request, got, want)
		}
	}
}

// grownBy is how far the heap grew past where it stood while
// respondWatched answered request at its heap limit, sampled each
// millisecond, and the reply, once the render it left running has ended.
func grownBy(t *testing.T, request []byte) (uint64, string) {
	t.Helper()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	stop := make(chan struct{})
	go func() {
		var s runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				if runtime.ReadMemStats(&s); s.HeapAlloc > peak.Load() {
					peak.Store(s.HeapAlloc)
				}
			}
		}
	}()
	reply, finished, err := respondWatched(request, Online{}, heapLimit(request))
	close(stop)
	<-finished
	if err != nil {
		t.Fatal(err)
	}
	return peak.Load() - min(peak.Load(), before.HeapAlloc), string(reply)
}

// 64 MiB of output, written in 64 KiB pieces, at a max_bytes of 1 MiB, is
// refused, by the heap's bound while Helm renders it or, when the
// collector kept the heap below that, by outputBound after: the heap grows
// by less than twice its bound of heapBase and heapFactor times
// max_bytes, where the same render unbounded grows it by some 200 MiB. The
// heap is sampled, so the test takes the least growth of three tries.
// Planted break: respondWatched never reading the heap.
func TestA64MiBRenderStopsNearItsBound(t *testing.T) {
	if underMutation {
		t.Skip("the render runs on to its end, past the heap cap of a mutation run; TestARenderPastItsHeapIsAnError covers the bound there")
	}
	const maxBytes = 1 << 20
	m := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": "{{ range until 1024 }}{{ repeat 65536 \"a\" }}{{ end }}\n"}
	request := renderRequest(t, m, maxBytes)
	least := uint64(1 << 62)
	for range 3 {
		grown, reply := grownBy(t, request)
		if !strings.Contains(reply, "the render's heap passed") && !strings.Contains(reply, "more than max_bytes") {
			t.Fatalf("the 64 MiB render replied %.200s", reply)
		}
		least = min(least, grown)
	}
	if bound := uint64(2 * (heapBase + heapFactor*maxBytes)); least > bound {
		t.Errorf("the heap grew by %d MiB, past %d MiB", least>>20, bound>>20)
	}
}

// The heap bound is the heap at the start, heapBase and heapFactor times
// max_bytes, and a request with no max_bytes, or a negative one, adds
// nothing for it. The mutation run skips the 64 MiB test, so this one
// holds the sum there. Planted break: the heap subtracted, not added.
func TestTheHeapBoundIsTheHeapAndTheRequestsShare(t *testing.T) {
	const heap = 3 << 30
	for request, want := range map[string]uint64{
		`{"max_bytes": 1048576}`: heap + heapBase + heapFactor<<20,
		`{"max_bytes": 1}`:       heap + heapBase + heapFactor,
		`{"max_bytes": -5}`:      heap + heapBase,
		`{}`:                     heap + heapBase,
		`not json`:               heap + heapBase,
	} {
		if got := heapBound(heap, []byte(request)); got != want {
			t.Errorf("heapBound(%d, %s) = %d, want %d", uint64(heap), request, got, want)
		}
	}
}
