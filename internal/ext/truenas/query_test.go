package truenas

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/ext/truenas/truenastest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// readList is the read list as the refusal of a method off it names it.
const readList = "container.device.query, container.query, cronjob.query, initshutdownscript.query, sharing.nfs.query, system.advanced.config, system.version, tunable.query"

// queryObject is the object of a read of method from host under pin, with
// more, the members filters and options as JSON, after the four keys.
func queryObject(host, method, pin, more string) string {
	o := object(host, method, pin)
	if more == "" {
		return o
	}
	return strings.TrimSuffix(o, "}") + "," + more + "}"
}

// The methods this release adds, each with a result as the middleware
// writes it, the object's filters and options, and the params the
// middleware must receive.
var added = []struct {
	method, result, more, params string
}{
	{"tunable.query", `[{"id":1,"type":"SYSCTL","var":"vm.overcommit_memory","value":"1","enabled":true}]`,
		`"filters":[["var","=","vm.overcommit_memory"]]`, `[[["var","=","vm.overcommit_memory"]],{}]`},
	{"initshutdownscript.query", `[{"id":1,"type":"COMMAND","command":"modprobe br_netfilter","when":"PREINIT","enabled":true}]`,
		`"filters":[["when","=","PREINIT"],["enabled","=",true]],"options":{"select":["command"]}`, `[[["when","=","PREINIT"],["enabled","=",true]],{"select":["command"]}]`},
	{"cronjob.query", `[{"id":1,"command":"/root/fan_control.sh","user":"root","enabled":true,"schedule":{"minute":"*","hour":"*","dom":"*","month":"*","dow":"*"}}]`,
		`"filters":[["OR",[["command","$","fan_control.sh"],[["description","C^","fan"],["enabled","=",true]]]]]`, `[[["OR",[["command","$","fan_control.sh"],[["description","C^","fan"],["enabled","=",true]]]]],{}]`},
	{"sharing.nfs.query", `[{"id":1,"path":"/mnt/tank/media","hosts":["192.0.2.11","192.0.2.12"],"networks":[],"enabled":true}]`,
		``, `[[],{}]`},
	{"system.advanced.config", `{"syslogservers":[{"host":"192.0.2.40:514","transport":"UDP","tls_certificate":null}],"syslog_audit":false}`,
		``, `[]`},
	{"container.query", `[{"id":1,"name":"node","autostart":true,"status":{"state":"RUNNING","pid":1,"domain_state":"running"},"devices":[]}]`,
		`"filters":[["name","=","node"]],"options":{"get":false,"limit":1,"order_by":["name"]}`, `[[["name","=","node"]],{"get":false,"limit":1,"order_by":["name"]}]`},
	{"container.device.query", `[{"id":3,"container":1,"attributes":{"dtype":"NIC","nic_attach":"br0","mac":null,"type":"VIRTIO"}}]`,
		`"filters":[["attributes.dtype","in",["NIC","FILESYSTEM"]]]`, `[[["attributes.dtype","in",["NIC","FILESYSTEM"]]],{}]`},
}

// Each method this release adds, over the fake middleware: the read calls
// the method by its name alone and sends the object's filters and options
// as its params, as data, and replies its result as <method>.json; a
// result a byte past max_bytes is an error; and the middleware's failure
// of the method, which echoes the key whole as it is and as JSON escapes
// it, reaches the reply with the key taken out. Planted breaks: a filter
// built into the method's name; the params left out; the bound's check
// left out; the method's error replied unredacted.
func TestEachAddedMethodSendsItsFiltersAsData(t *testing.T) {
	for _, c := range added {
		t.Run(c.method, func(t *testing.T) {
			k := key + `"q`
			m := truenastest.Start(t, user, k, map[string]string{c.method: c.result})
			spec := queryObject(m.Host, c.method, m.Pin, c.more)
			r := readWith(t, spec, k)
			if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != c.method+".json" || string(r.Files[0].Data) != c.result {
				t.Fatalf("read = %+v", r)
			}
			if got := m.Calls(); !slices.Equal(got, []string{"auth.login_ex", c.method}) {
				t.Errorf("the fake was called with %q, want the login and then %s by its name alone", got, c.method)
			}
			if got := m.Params(); len(got) != 2 || got[1] != c.params {
				t.Errorf("the params of %s = %q, want %s", c.method, got, c.params)
			}
			req := wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(spec), Files: []wire.File{}, MaxBytes: int64(len(c.result)+len(c.method+".json")) - 1}
			if r := read(t.Context(), req, k); r.Error == nil || !strings.Contains(*r.Error, "is "+strconv.Itoa(len(c.result))+" bytes, more than the read's max_bytes") {
				t.Errorf("a result a byte past max_bytes: %+v", r)
			}
			escaped, _ := json.Marshal(k)
			m.Fail(c.method, "no such row for "+k+" nor "+string(escaped))
			r = readWith(t, spec, k)
			if r.Error == nil || !strings.Contains(*r.Error, "failed "+c.method+": no such row for <ERRATA_TRUENAS_API_KEY> nor \"<ERRATA_TRUENAS_API_KEY>\"") {
				t.Errorf("a failure that echoes the key: %+v", r)
			}
			if r.Error != nil && keyRun(*r.Error, k) != "" {
				t.Errorf("the error holds the key: %s", *r.Error)
			}
		})
	}
}

// nested is a filter of n ORs, each around the next.
func nested(n int) string {
	f := `["var","=","a"]`
	for range n {
		f = `["OR",[` + f + `]]`
	}
	return f
}

// Every method of the list loads, and the filters and options of a query
// load in each form the middleware takes, offset and limit at 0 among
// them. Planted break: a method of the list left out of it.
func TestEveryListedMethodAndFilterFormLoads(t *testing.T) {
	if got := strings.Join(Methods, ", "); got != readList {
		t.Errorf("the read list is %s, want %s", got, readList)
	}
	for _, method := range Methods {
		if _, err := ParseSpec(json.RawMessage(object("nas1", method, pin))); err != nil {
			t.Errorf("%s: %v", method, err)
		}
	}
	for _, more := range []string{
		`"filters":[]`,
		`"filters":[["var","=","vm.swappiness"],["value",">=",10]]`,
		`"filters":[["var","C^","VM."],["value","nin",["0","1"]],["comment","!$","x"],["var","rnin","y"]]`,
		`"filters":[["OR",[["var","=","a"],[["var","=","b"],["enabled","=",true]]]]]`,
		`"filters":[["x","~","^a"],["x","!=",null],["x",">",1],["x","<",1],["x","<=",1],["x","in",[]],["x","rin","a"],["x","^","a"],["x","!^","a"],["x","$","a"]]`,
		`"options":{}`,
		`"options":{"offset":0,"limit":0}`,
		`"options":{"select":["var",["value","v"]],"order_by":["-var"],"count":true,"get":true,"offset":0,"limit":1}`,
		`"options":{"offset":2,"limit":10000}`,
	} {
		if _, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, more))); err != nil {
			t.Errorf("%s: %v", more, err)
		}
	}
}

// Filters and options of another shape do not load, each naming what is
// wrong where, and neither does either key on a method that is no query.
// Planted breaks: checkQuery left out of ParseSpec; the operator's check
// left out; extend taken as an option.
func TestFiltersOfAnotherShapeAreRefusedAtLoad(t *testing.T) {
	for more, want := range map[string]string{
		`"filters":["var","=","a"]`:                                       "filters[0] is no filter",
		`"filters":{"var":"a"}`:                                           "filters is no list of filters",
		`"filters":[["var","==","a"]]`:                                    `filters[0] compares with ==, which is none of`,
		`"filters":[["var","C","a"]]`:                                     `filters[0] compares with C,`,
		`"filters":[["var","=","a","b"]]`:                                 "filters[0] is no filter",
		`"filters":[["","=","a"]]`:                                        "filters[0] names no field",
		`"filters":[[1,"=","a"]]`:                                         "filters[0] names no field",
		`"filters":[["var",5,"a"]]`:                                       "filters[0] compares with 5",
		`"filters":[["AND",[["var","=","a"]]]]`:                           "filters[0] is no filter",
		`"filters":[["OR",[]]]`:                                           "filters[0] writes OR without a list of filters",
		`"filters":[["OR","a"]]`:                                          "filters[0] writes OR without a list of filters",
		`"filters":[["OR",[["var","=","a"],["x"]]]]`:                      "filters[0][1][1] is no filter",
		`"filters":[["OR",[[["var","=","a"],["y","?","b"]]]]]`:            "filters[0][1][0][1] compares with ?",
		`"filters":null`:                                                  "filters is no list of filters",
		`"options":[]`:                                                    "options are no mapping",
		`"options":{"extend":"user.delete"}`:                              `option "extend" is none of count, get, limit, offset, order_by, select`,
		`"options":{"extra":{}}`:                                          `option "extra" is none of`,
		`"options":{"limit":10001}`:                                       "option limit is 10001, above 10000, which the middleware refuses",
		`"options":{"limit":1.5}`:                                         "option limit is not of its form",
		`"options":{"offset":-1}`:                                         "option offset is -1, below 0, which the load does not take",
		`"options":{"count":"yes"}`:                                       "option count is not of its form: true or false",
		`"options":{"get":1}`:                                             "option get is not of its form",
		`"options":{"order_by":"var"}`:                                    "option order_by is not of its form",
		`"options":{"order_by":[""]}`:                                     "option order_by names an empty field",
		`"options":{"select":["var",["a"]]}`:                              "option select is not of its form",
		`"options":{"select":[1]}`:                                        "option select is not of its form",
		`"options":{"select":"var"}`:                                      "option select is not of its form",
		`"options":{"select":[["a",""]]}`:                                 "option select names an empty field",
		`"filters":[["var","=","a"]],"options":{"limit":"5"}`:             "option limit is not of its form",
		`"filters":["a=b"]`:                                               "filters[0] is no filter but a string",
		`"filters":[["OR",{"a=b":1}]]`:                                    "filters[0] writes OR without a list of filters after it: its operand is an object",
		`"filters":[["t.$date","=","2024-01-01\u00e912:00"]]`:             "a timestamp with a NUL or a character past ASCII, which the load does not take",
		`"filters":[["t.$date","=","2024-01-01T00:00:00.123456\u0000x"]]`: "a timestamp with a NUL or a character past ASCII",
		`"options":{"force_sql_filters":true}`:                            `option "force_sql_filters" is none of`,
		`"options":{"limit":-1}`:                                          "option limit is -1, below 0, which the load does not take",
		`"options":{"offset":9007199254740993}`:                           "option offset is 9007199254740993, above 9007199254740992, which the load does not take",
		`"options":{"offset":99999999999999999999}`:                       "option offset is 99999999999999999999, above",
		`"filters":[["var","=","a"]],"options":{"b":1,"a":1}`:             `option "a" is none of`,
		`"filters":[["var","=","a"]],"options":{"count":true,"x":1}`:      `option "x" is none of`,
	} {
		_, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, more)))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error naming %q", more, err, want)
		}
	}
	for _, method := range []string{"system.version", "system.advanced.config"} {
		for _, more := range []string{`"filters":[]`, `"options":{}`} {
			_, err := ParseSpec(json.RawMessage(queryObject("nas1", method, pin, more)))
			if want := "method " + method + " takes no filters or options; only the *.query methods of the list do"; err == nil || err.Error() != want {
				t.Errorf("%s with %s: %v, want %q", method, more, err, want)
			}
		}
	}
}

// A method that is no query is sent no params, and a query with neither
// filters nor options is sent [] and {}.
func TestParamsAreTheQuerysFiltersAndOptions(t *testing.T) {
	for spec, want := range map[string]string{
		object("nas1", "system.version", pin):                                 `[]`,
		object("nas1", "cronjob.query", pin):                                  `[[],{}]`,
		queryObject("nas1", "cronjob.query", pin, `"options":{"count":true}`): `[[],{"count":true}]`,
	} {
		s, err := ParseSpec(json.RawMessage(spec))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := json.Marshal(s.params()); err != nil || string(got) != want {
			t.Errorf("params of %s = %s, %v; want %s", spec, got, err, want)
		}
	}
}

// Each case is a branch of the middleware's validators at tag TS-27.0.1
// (src/middlewared/middlewared/api/base/validators/ in
// github.com/truenas/middleware), named by its file and lines there, with
// an object the branch decides and what the load must decide with it:
// "" where the middleware takes the object, else the refusal's words.
// Planted breaks: the depth's bound at 8; C~ taken; get taken with a
// limit above 1, and with an offset; a .$date taken with any operator;
// the other operand of filters.py:60 picked the wrong way round; the
// timestamp left unchecked; the bound on a name's characters left out,
// and counted in bytes.
var middlewareCases = []struct{ src, more, want string }{
	{"filters.py:6,20 three ORs nest", `"filters":[` + nested(3) + `]`, ""},
	{"filters.py:6,20 a fourth OR nests too deep", `"filters":[` + nested(4) + `]`, "filters[0][1][0][1][0][1][0] nests OR deeper than 3"},
	{"filters.py:23 filters are a list", `"filters":{"var":"a"}`, "filters is no list of filters"},
	{"filters.py:24-27 a pair is an OR", `"filters":[["AND",[["var","=","a"]]]]`, "filters[0] is no filter"},
	{"filters.py:29-30 an OR has a branch", `"filters":[["OR",[]]]`, "filters[0] writes OR without a list of filters"},
	{"filters.py:33-34 a branch that opens with a list is a list of filters", `"filters":[["OR",[[["var","=","a"],["x","=",1]]]]]`, ""},
	{"filters.py:33-34 each of its filters is checked", `"filters":[["OR",[[["var","=","a"],["y","?","b"]]]]]`, "filters[0][1][0][1] compares with ?"},
	{"filters.py:35-36 any other branch is one filter", `"filters":[["OR",[["var","=","a"]]]]`, ""},
	{"filters.py:35-36 that filter is checked", `"filters":[["OR",[["var","=","a"],["x"]]]]`, "filters[0][1][1] is no filter"},
	{"filters.py:40-41 a filter of four members", `"filters":[["var","=","a","b"]]`, "filters[0] is no filter"},
	{"filters.py:40-41 a filter of one member", `"filters":[["var"]]`, "filters[0] is no filter"},
	{"filters.py:44-45 C before an operator", `"filters":[["var","C=","a"],["var","C!$","a"]]`, ""},
	{"filters.py:46-47 C before ~", `"filters":[["var","C~","a"]]`, "filters[0] compares with C~, which the middleware refuses"},
	{"filters.py:49-50 an operator off opmap", `"filters":[["var","==","a"]]`, "filters[0] compares with ==, which is none of"},
	{"filters.py:49-50 C alone", `"filters":[["var","C","a"]]`, "filters[0] compares with C,"},
	{"filters.py:49-50 C twice", `"filters":[["var","CC=","a"]]`, "filters[0] compares with CC=,"},
	{"filter_ops.py:59-75 each operator of opmap", `"filters":[["x","=",1],["x","!=",1],["x",">",1],["x",">=",1],["x","<",1],["x","<=",1],["x","~","a"],["x","in",[]],["x","nin",[]],["x","rin","a"],["x","rnin","a"],["x","^","a"],["x","!^","a"],["x","$","a"],["x","!$","a"]]`, ""},
	{"filters.py:53-55 no .$date, no timestamp", `"filters":[["created","~","1"],["x.$dates","in",["a"]],["x","^",5]]`, ""},
	{"filters.py:57-58 a .$date with each operator it takes", `"filters":[["t.$date","=","2024-01-01"],["t.$date","!=","2024-01-01"],["t.$date",">","2024-01-01"],["t.$date",">=","2024-01-01"],["t.$date","<","2024-01-01"],["t.$date","<=","1999-12-31T23:59:59"]]`, ""},
	{"filters.py:44-45,57-58 C comes off before the .$date's check", `"filters":[["t.$date","C<","2024-01-01"]]`, ""},
	{"filters.py:57-58 a .$date with ~", `"filters":[["created.$date","~","2024-01-01"]]`, "filters[0] compares created.$date with ~, and a .$date takes only"},
	{"filters.py:57-58 a .$date with in", `"filters":[["created.$date","in",["2024-01-01"]]]`, "filters[0] compares created.$date with in"},
	{"filters.py:60 a .$date value compares the field", `"filters":[["2024-01-01T00:00:00","<","created.$date"]]`, ""},
	{"filters.py:60 a .$date value with a field that is no timestamp", `"filters":[["var","=","x.$date"]]`, "filters[0] compares x.$date with var, which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a timestamp of seven characters", `"filters":[["t.$date","=","2024W01"]]`, ""},
	{"filters.py:62-65 a timestamp of six", `"filters":[["t.$date","=","202401"]]`, "filters[0] compares t.$date with 202401, which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a timestamp with no year", `"filters":[["t.$date","=","x024-01-01"]]`, "which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a timestamp whose year ends in a letter", `"filters":[["t.$date","=","202x-01-01"]]`, "which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a timestamp that is no string", `"filters":[["t.$date","=",20240101]]`, "which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a day the month does not have", `"filters":[["t.$date","=","2024-02-30"]]`, "which is no ISO 8601 timestamp"},
	{"filters.py:62-65 a time zone of 24 hours", `"filters":[["t.$date","=","2024-01-01T12:00+24:00"]]`, "which is no ISO 8601 timestamp"},
	{"model.py:219 a selected name of 1024 characters", `"options":{"select":["` + strings.Repeat("é", maxName) + `"]}`, ""},
	{"model.py:219 a selected name of 1025 characters", `"options":{"select":["` + strings.Repeat("x", maxName+1) + `"]}`, "option select names a field of more than 1024 characters, which the middleware refuses"},
	{"model.py:219 an ordered name of 1025 characters", `"options":{"order_by":["` + strings.Repeat("x", maxName+1) + `"]}`, "option order_by names a field of more than 1024 characters"},
	{"model.py:219 a select pair's names are not bounded", `"options":{"select":[["` + strings.Repeat("x", maxName+1) + `","v"]]}`, ""},
	{"no options: the object leaves them out (pydantic always passes a dict, so options.py:52-53 is not reached)", ``, ""},
	{"options.py:55-58 get with a limit of 1", `"options":{"get":true,"limit":1}`, ""},
	{"options.py:55-58 get with a limit of 2", `"options":{"get":true,"limit":2}`, "option get takes a limit of 0 or 1"},
	{"options.py:55-58 a limit of 2 without get", `"options":{"get":false,"limit":2}`, ""},
	{"options.py:60-63 get with an offset of 0", `"options":{"get":true,"offset":0}`, ""},
	{"options.py:60-63 get with an offset of 1", `"options":{"get":true,"offset":1}`, "option get takes no offset above 0"},
	{"options.py:60-63 an offset of 1 without get", `"options":{"get":false,"offset":1}`, ""},
	{"options.py:3,65-66 a limit of 10000", `"options":{"limit":10000}`, ""},
	{"options.py:3,65-66 a limit of 10001", `"options":{"limit":10001}`, "option limit is 10001, above 10000, which the middleware refuses"},
	{"options.py:11-12 a selector that is a name", `"options":{"select":["var"]}`, ""},
	{"options.py:14-20 a selector list of two names", `"options":{"select":[["var","v"]]}`, ""},
	{"options.py:14-20 a selector list of one", `"options":{"select":[["var"]]}`, "option select is not of its form"},
	{"options.py:22-28 a selector list with a number", `"options":{"select":[["var",1]]}`, "option select is not of its form"},
	{"options.py:32-36 a selector of another type", `"options":{"select":[1]}`, "option select is not of its form"},
	{"options.py:41-43 order_by of names", `"options":{"order_by":["-var"]}`, ""},
	{"options.py:45-47 order_by with a number", `"options":{"order_by":[1]}`, "option order_by is not of its form"},
}

// The load decides each case of middlewareCases as the middleware's
// validators do.
func TestTheLoadDecidesAsTheMiddlewaresValidators(t *testing.T) {
	for _, c := range middlewareCases {
		_, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, c.more)))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %s: %v, want it to load", c.src, c.more, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %s: %v, want an error naming %q", c.src, c.more, err, c.want)
		}
	}
}
