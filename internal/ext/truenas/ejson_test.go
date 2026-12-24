package truenas

import (
	"encoding/json"
	"strings"
	"testing"
)

// tagRefused is the words of the refusal of a tagged object.
const tagRefused = "a tagged object the load does not take"

// Each case is a branch of object_hook in truenas_api_client/ejson.py at
// tag TS-27.0.1 of github.com/truenas/api_client, named by its lines
// there, with a comparison's value and what the load must decide with it:
// "" where the hook takes it, else the refusal's words. The cases marked
// stricter are forms the hook takes and the load refuses. Planted breaks:
// checkTagged left out of checkComparison; a $date's bounds a millisecond
// wider; a tag in a list or an object left unchecked; an octet's leading
// zero taken; :: taken for no group; the date's $type left unread.
var ejsonCases = []struct{ src, value, want string }{
	{"ejson.py:82-89 a $date of milliseconds", `{"$date":1700000000000}`, ""},
	{"ejson.py:82-89 the first millisecond of year 1", `{"$date":-62135596800000}`, ""},
	{"ejson.py:82-89 the last millisecond of year 9999", `{"$date":253402300799999}`, ""},
	{"ejson.py:82-89 a millisecond before year 1", `{"$date":-62135596800001}`, tagRefused},
	{"ejson.py:82-89 a millisecond past year 9999", `{"$date":253402300800000}`, tagRefused},
	{"ejson.py:82-89 a $date that is a string", `{"$date":"2024"}`, "holds a $date object, " + tagRefused},
	{"ejson.py:82-89 a $date past a float", `{"$date":1e400}`, tagRefused},
	{"ejson.py:82-89 stricter: a $date with a fraction", `{"$date":1.5}`, tagRefused},
	{"ejson.py:82-89 stricter: a $date that is true", `{"$date":true}`, tagRefused},
	{"ejson.py:90-93 a $time", `{"$time":"12:30"}`, ""},
	{"ejson.py:90-93 a $time after a T, with a fraction and an offset", `{"$time":"T12:30:00.5+01:00"}`, ""},
	{"ejson.py:90-93 a $time of 25 hours", `{"$time":"25:00"}`, "holds a $time object"},
	{"ejson.py:90-93 a $time that is a number", `{"$time":1200}`, tagRefused},
	{"ejson.py:90-93 an empty $time", `{"$time":""}`, tagRefused},
	{"ejson.py:90-93 a $time past ASCII", `{"$time":"12:30é"}`, tagRefused},
	{"ejson.py:94-95 a $set of scalars", `{"$set":[1,"a",null,true,1.5]}`, ""},
	{"ejson.py:94-95 a $set holding a list", `{"$set":[[1]]}`, "holds a $set object"},
	{"ejson.py:94-95 a $set holding an object", `{"$set":[{"a":1}]}`, tagRefused},
	{"ejson.py:94-95 stricter: a $set holding a $date", `{"$set":[{"$date":0}]}`, tagRefused},
	{"ejson.py:94-95 stricter: a $set of a string", `{"$set":"ab"}`, tagRefused},
	{"ejson.py:96-97 an IPv4 interface", `{"$ipv4_interface":"192.0.2.1"}`, ""},
	{"ejson.py:96-97 an IPv4 interface with a prefix of three digits", `{"$ipv4_interface":"192.0.2.0/024"}`, ""},
	{"ejson.py:96-97 an IPv4 interface of 0", `{"$ipv4_interface":"0.0.0.0/0"}`, ""},
	{"ejson.py:96-97 an octet of 255", `{"$ipv4_interface":"255.255.255.255/32"}`, ""},
	{"ejson.py:96-97 no IPv4 address", `{"$ipv4_interface":"x"}`, "holds a $ipv4_interface object"},
	{"ejson.py:96-97 an octet with a leading zero", `{"$ipv4_interface":"01.2.3.4"}`, tagRefused},
	{"ejson.py:96-97 an octet of 256", `{"$ipv4_interface":"1.2.3.256"}`, tagRefused},
	{"ejson.py:96-97 three octets", `{"$ipv4_interface":"1.2.3"}`, tagRefused},
	{"ejson.py:96-97 a prefix of 33", `{"$ipv4_interface":"1.2.3.4/33"}`, tagRefused},
	{"ejson.py:96-97 an empty prefix", `{"$ipv4_interface":"1.2.3.4/"}`, tagRefused},
	{"ejson.py:96-97 stricter: an IPv4 interface that is a number", `{"$ipv4_interface":5}`, tagRefused},
	{"ejson.py:96-97 stricter: a netmask", `{"$ipv4_interface":"192.0.2.0/255.255.255.0"}`, tagRefused},
	{"ejson.py:96-97 stricter: a prefix of four digits", `{"$ipv4_interface":"1.2.3.4/0032"}`, tagRefused},
	{"ejson.py:98-99 an IPv6 interface", `{"$ipv6_interface":"2001:db8::1/64"}`, ""},
	{"ejson.py:98-99 the address ::", `{"$ipv6_interface":"::"}`, ""},
	{"ejson.py:98-99 :: for the last group", `{"$ipv6_interface":"1:2:3:4:5:6:7::"}`, ""},
	{"ejson.py:98-99 eight groups", `{"$ipv6_interface":"1:2:3:4:5:6:7:FFFF/128"}`, ""},
	{"ejson.py:98-99 :: for no group", `{"$ipv6_interface":"1::2:3:4:5:6:7:8"}`, "holds a $ipv6_interface object"},
	{"ejson.py:98-99 seven groups", `{"$ipv6_interface":"1:2:3:4:5:6:7"}`, tagRefused},
	{"ejson.py:98-99 nine groups", `{"$ipv6_interface":"1:2:3:4:5:6:7:8:9"}`, tagRefused},
	{"ejson.py:98-99 :::", `{"$ipv6_interface":":::"}`, tagRefused},
	{"ejson.py:98-99 :: twice", `{"$ipv6_interface":"1::2::3"}`, tagRefused},
	{"ejson.py:98-99 a group of five digits", `{"$ipv6_interface":"12345::"}`, tagRefused},
	{"ejson.py:98-99 a group past hex", `{"$ipv6_interface":"g::"}`, tagRefused},
	{"ejson.py:98-99 a lone colon first", `{"$ipv6_interface":":1:2:3:4:5:6:7"}`, tagRefused},
	{"ejson.py:98-99 a prefix of 129", `{"$ipv6_interface":"::/129"}`, tagRefused},
	{"ejson.py:98-99 stricter: a dotted IPv4 tail", `{"$ipv6_interface":"::ffff:192.0.2.1"}`, tagRefused},
	{"ejson.py:98-99 stricter: a scope", `{"$ipv6_interface":"fe80::1%eth0"}`, tagRefused},
	{"ejson.py:100-103 a date", `{"$type":"date","$value":"2024-02-29"}`, ""},
	{"ejson.py:100-103 a date of one digit fields", `{"$type":"date","$value":"1-1-1"}`, ""},
	{"ejson.py:100-103 a day the month does not have", `{"$type":"date","$value":"2023-02-29"}`, "holds a $value object"},
	{"ejson.py:100-103 a month of 13", `{"$type":"date","$value":"2024-13-01"}`, tagRefused},
	{"ejson.py:100-103 two fields", `{"$type":"date","$value":"2024-01"}`, tagRefused},
	{"ejson.py:100-103 a $value that is a number", `{"$type":"date","$value":20240101}`, tagRefused},
	{"ejson.py:100-103 stricter: a year of five digits", `{"$type":"date","$value":"02024-1-1"}`, tagRefused},
	{"ejson.py:100-103 stricter: a month of three digits", `{"$type":"date","$value":"2024-001-1"}`, tagRefused},
	{"ejson.py:100-103 another $type is an object", `{"$type":"time","$value":"x"}`, ""},
	{"ejson.py:100-103 a $type alone is an object", `{"$type":"date"}`, ""},
	{"ejson.py:80 a $date beside another key is an object", `{"$date":"x","y":1}`, ""},
	{"ejson.py:80 a tag inside such an object", `{"$date":"x","y":{"$time":"25:00"}}`, tagRefused},
	{"ejson.py:100 a tag inside another $type's value", `{"$type":"x","$value":{"$date":"x"}}`, tagRefused},
	{"ejson.py:80 a tag in a list", `["a",{"$date":"2024"}]`, tagRefused},
	{"ejson.py:80 a tag in an object", `{"a":{"b":[{"$set":[[1]]}]}}`, tagRefused},
	{"ejson.py:80 an object of keys with $ that are no tags", `{"$dates":"x","$":1}`, ""},
}

// The load decides each tagged object of ejsonCases as object_hook does,
// or refuses it as a stricter rule, as the value of a comparison, in an
// OR's branch too, and a selected or ordered name that holds U+FFFD,
// written as itself or as a lone surrogate, which pydantic refuses.
func TestTaggedObjectsAreDecidedAsTheMiddlewaresDecoder(t *testing.T) {
	for _, c := range ejsonCases {
		for _, f := range []string{`[["var","=",` + c.value + `]]`, `[["OR",[["a","=",1],[["var","in",` + c.value + `]]]]]`} {
			_, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, `"filters":`+f)))
			switch {
			case c.want == "" && err != nil:
				t.Errorf("%s: %s: %v, want it to load", c.src, f, err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("%s: %s: %v, want an error naming %q", c.src, f, err, c.want)
			}
		}
	}
	for _, more := range []string{`"options":{"select":["a\ud800"]}`, `"options":{"order_by":["\udfff"]}`, `"options":{"select":["a�"]}`} {
		_, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, more)))
		if want := "names a field that holds U+FFFD, which the load does not take"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error naming %q", more, err, want)
		}
	}
	if _, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, `"options":{"select":["😀"]}`))); err != nil {
		t.Errorf("a name of a surrogate pair: %v, want it to load", err)
	}
}
