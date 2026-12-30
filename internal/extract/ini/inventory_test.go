package ini

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// ExpandHost makes exactly the hosts ansible-core 2.21.5's ini plugin
// expands each pattern of the ranges corpus to, in its order, and refuses
// the patterns it refuses. Planted breaks: each counting a range of
// letters by one whatever its step; splitHost replacing every ];
// takePort leaving a port on.
func TestExpandHostAgreesWithAnsible(t *testing.T) {
	// corpusMost is past the corpus's widest expansion, 91 hosts, and low
	// enough that a range walked past its end stops at once.
	const corpusMost = 200
	cases := extracttest.ReadCorpus(t, rangesCorpus, rangeInputs())
	var hosts, refused int
	for i, c := range cases {
		got, _, err := ExpandHost(c.Input, true, corpusMost)
		switch {
		case c.Refused != "" && err == nil:
			t.Errorf("case %d %q: ansible refuses it (%s) and ExpandHost makes %q", i, c.Input, c.Refused, got)
		case c.Refused == "" && err != nil:
			t.Errorf("case %d %q: ansible expands it to %q and ExpandHost refuses it: %v", i, c.Input, c.Expanded, err)
		case c.Refused != "":
			refused++
		case !slices.Equal(got, c.Expanded) && len(got)+len(c.Expanded) > 0:
			t.Errorf("case %d %q: ExpandHost makes %q, ansible %q", i, c.Input, got, c.Expanded)
		default:
			hosts += len(got)
		}
	}
	if hosts < extracttest.OracleCases || refused < extracttest.OracleCases/20 {
		t.Errorf("the corpus compares %d hosts and %d refusals", hosts, refused)
	}
}

// A port parse_address takes off is returned as written, and the hosts
// are the pattern without it; a port it does not take stays in the host.
// Without ini, a pattern ending in : and --- are hosts, as the yaml
// plugin reads them. Planted breaks: takePort taking a port off a name
// that is no host name; ExpandHost checking the ini plugin's refusals
// without ini.
func TestExpandHostTakesThePortAnsibleTakes(t *testing.T) {
	for host, want := range map[string]string{
		"db1:2222":        "db1 port 2222",
		"web[1:2]:22":     "web1 web2 port 22",
		"[10.0.0.1]:2200": "10.0.0.1 port 2200",
		"[fe80::1]:22":    "fe80::1 port 22",
		"fe80::1":         "fe80::1",
		"we$b:22":         "we$b:22",
		"db1":             "db1",
		"[h:1]:2":         "h port 1",
		"web[01:03:2].x":  "web01.x web03.x",
		"[a:c:2]":         "a c",
		"h[3:1:-1]":       "h3", "h[3:0:-1]": "h3 h2",
		"x[-2:-1]": "x-2 x-1",
		"x[1:0]":   "",
	} {
		got, port, err := ExpandHost(host, true, 100)
		if err != nil {
			t.Errorf("ExpandHost(%q): %v", host, err)
			continue
		}
		text := strings.Join(got, " ")
		if port != "" {
			text += " port " + port
		}
		if text != want {
			t.Errorf("ExpandHost(%q) = %q, want %q", host, text, want)
		}
	}
	for _, host := range []string{"h:", "---"} {
		if _, _, err := ExpandHost(host, true, 10); err == nil {
			t.Errorf("ExpandHost(%q) with ini: no error; the ini plugin refuses it", host)
		}
		if got, _, err := ExpandHost(host, false, 10); err != nil || !slices.Equal(got, []string{host}) {
			t.Errorf("ExpandHost(%q) without ini = %q, %v; the yaml plugin reads it as a host", host, got, err)
		}
	}
}

// A range walks at most most+1 values whatever f answers, so a wide
// range of empty ranges ends at once. Planted break: each walking on
// past most+1 values.
func TestEachWalksNoMoreThanItNeeds(t *testing.T) {
	r, err := parseRange("0:9")
	if err != nil {
		t.Fatal(err)
	}
	var walked []string
	if err := r.each(3, func(v string) error { walked = append(walked, v); return nil }); err != nil || !slices.Equal(walked, []string{"0", "1", "2", "3"}) {
		t.Errorf("each(3) walked %q, %v; want 0 to 3", walked, err)
	}
}

// A pattern of more hosts than asked for is refused, and one of exactly
// that many is not. Planted break: add allowing one host past the most.
func TestExpandHostStopsAtTheMost(t *testing.T) {
	if got, _, err := ExpandHost("h[1:5]", true, 5); err != nil || len(got) != 5 {
		t.Errorf("five hosts, most 5: %q, %v", got, err)
	}
	if got, _, err := ExpandHost("h[0:999999999999][2:1]", true, 9); err != nil || len(got) != 0 {
		t.Errorf("a wide range of empty ranges: %q, %v, want no host and no error", got, err)
	}
	if _, _, err := ExpandHost("h[1:5][1:2]", true, 9); !errors.Is(err, ErrTooManyHosts) {
		t.Errorf("ten hosts, most 9: %v, want ErrTooManyHosts", err)
	}
}

// PortValue is the port as int() reads it, literal only when written so.
// Planted break: PortValue keeping the leading zeros.
func TestPortValueIsWhatIntReads(t *testing.T) {
	for port, want := range map[string]string{"22": "22 true", "0022": "22 false", "0": "0 true", "00": "0 false", "٢٢": "٢٢ false"} {
		text, literal := PortValue(port)
		if got := text + map[bool]string{true: " true", false: " false"}[literal]; got != want {
			t.Errorf("PortValue(%q) = %s, want %s", port, got, want)
		}
	}
}

// ReadInventory states each header, host, variable and child of an
// inventory, with its group, type and line, and marks what the dialect
// marks. Planted breaks: header not calling onHeader; inventoryLine
// reading a vars section's line as a host's variable.
func TestReadInventoryStatesEachLine(t *testing.T) {
	data := "h0 a=1\n[web]\nweb1 p=80 j=\"{{ x }}\"\n[web:vars]\nv=0x10\n[app:children]\nweb\n"
	var got []string
	err := ReadInventory([]byte(data), func(l InventoryLine) error {
		got = append(got, strings.Join([]string{[]string{"header", "host", "hostvar", "groupvar", "child"}[l.Kind], l.Group, l.Tag, l.Host, l.Key, l.Value, map[bool]string{true: "computed"}[l.NotLiteral]}, "|")+"@"+string(rune('0'+l.Line)))
		return nil
	})
	want := []string{
		"host|ungrouped||h0||h0|@1", "hostvar|ungrouped||h0|a|1|@1",
		"header|web|||||@2", "host|web||web1||web1|@3", "hostvar|web||web1|p|80|@3", "hostvar|web||web1|j|{{ x }}|computed@3",
		"header|web|vars||||@4", "groupvar|web|vars||v|0x10|computed@5",
		"header|app|children||||@6", "child|app|children|||web|@7",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ReadInventory = %q, %v\nwant %q", got, err, want)
	}
	if err := ReadInventory([]byte("[web:bogus]\n"), func(InventoryLine) error { return nil }); err == nil {
		t.Error("a section of a type ansible does not know: no error")
	}
}
