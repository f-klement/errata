package rule

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/common/types"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The templates/configmap.yaml of a chart, and its data's one value, as
// helm template rendered them with Helm 4.3.0. The chart's Deployment wrote
// these annotations, each Helm's sha256sum of the text:
//
//	checksum/config: {{ include (print $.Template.BasePath "/configmap.yaml") . | sha256sum }}
//	checksum/data: {{ (index (include (print $.Template.BasePath "/configmap.yaml") . | fromYaml) "data" "larder.conf") | sha256sum }}
const (
	renderedConfigMap = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: larder-config\ndata:\n  larder.conf: |\n    listen = 8080\n    cache = redis://cache:6379\n"
	configMapData     = "listen = 8080\ncache = redis://cache:6379\n"
	helmConfigSum     = "2beaa128e5cf5893fc52c59e5f5906fa87b45fcc86a44bc0b85e542ec664dee3"
	helmDataSum       = "bac26f2bd5deca8d5c2e0601438d946a6e9efea581d9a68c468b0a95c6fe74d4"
)

// sha256 of a rendered ConfigMap, and of its data, is what Helm's sha256sum
// wrote into the Deployment's annotations: lower-case hex of the bytes.
// Planted break: the string hashed without its last byte.
func TestSha256AgreesWithHelm(t *testing.T) {
	if ok, err := eval(t, "sha256(v[0]) == '"+helmConfigSum+"' && sha256(v[1]) == '"+helmDataSum+"'", renderedConfigMap, configMapData); err != nil || !ok {
		t.Errorf("the rendered ConfigMap and its data: %v, %v", ok, err)
	}
	if ok, err := eval(t, "sha256(v[0]) == 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'", ""); err != nil || !ok {
		t.Errorf("the empty string: %v, %v", ok, err)
	}
}

// sha256 costs 1 and a tenth for each byte it hashes: ten values of 2000
// bytes cost 2010, past a limit of 2000, and two short ones do not.
// Planted break: digestCosts left out of the cost options.
func TestSha256CountsTowardTheCostLimit(t *testing.T) {
	a, err := compile("v.all(x, sha256(x) != '')", []string{"v"}, limits{cost: 2000, timeout: time.Second, grace: stopGrace})
	if err != nil {
		t.Fatal(err)
	}
	long := make([]string, 10)
	for i := range long {
		long[i] = strings.Repeat("x", 2000)
	}
	if _, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": long}, nil, nil)); err == nil || err.Error() != "the evaluation exceeded the cost limit of 2000" {
		t.Errorf("ten values of 2000 bytes under a limit of 2000: %v", err)
	}
	if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": {"a", "b"}}, nil, nil)); err != nil || !ok {
		t.Errorf("two short values: %v, %v", ok, err)
	}
}

// A string whose hash would cost more than CostLimit is refused before it
// is hashed, naming the price, and the evaluation stops on the cost limit;
// one at the limit is hashed. Planted break: the price check removed from
// digest, which hashed the long string.
func TestSha256RefusesBeforeHashing(t *testing.T) {
	over := strings.Repeat("x", 10*int(CostLimit))
	if got := digest(types.String(over)); !isErr(got, "sha256: the call would cost 1000001, more than the cost limit of 1000000") {
		t.Errorf("a string of %d bytes: %v", len(over), got)
	}
	if got := digest(types.String(over[10:])); got.Type() != types.StringType {
		t.Errorf("a string of %d bytes: %v", len(over)-10, got)
	}
	if _, err := eval(t, "sha256(v[0]) != ''", over); err == nil || err.Error() != "the evaluation exceeded the cost limit of 1000000" {
		t.Errorf("the evaluation over %d bytes: %v", len(over), err)
	}
}

// At CostLimit sha256 ends within EvalTimeout, by the CPU time of the
// fastest of three tries: a hash of the longest string its price admits.
func TestSha256AtTheCostLimitEndsInTime(t *testing.T) {
	slowOnly(t)
	s := types.String(strings.Repeat("x", 10*int(CostLimit)-10))
	extracttest.WithinTime(t, EvalTimeout, func() { _ = digest(s) }, nil)
}

// saturating is a + b*c up to math.MaxUint64, and math.MaxUint64 past it:
// a product of one less than the top is exact. Planted break: the
// overflow check taking the top itself as an overflow.
func TestSaturatingStopsAtTheTop(t *testing.T) {
	for _, c := range []struct{ a, b, c, want uint64 }{
		{1, 2, 3, 7},
		{5, math.MaxUint64, 0, 5},
		{2, math.MaxUint64/2 - 1, 2, math.MaxUint64 - 1},
		{2, math.MaxUint64 / 2, 2, math.MaxUint64},
		{1, math.MaxUint64, 2, math.MaxUint64},
	} {
		if got := saturating(c.a, c.b, c.c); got != c.want {
			t.Errorf("saturating(%d, %d, %d) = %d, want %d", c.a, c.b, c.c, got, c.want)
		}
	}
}
