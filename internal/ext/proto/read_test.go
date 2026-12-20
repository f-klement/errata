package proto

import (
	"errors"
	"io"
	"strings"
	"testing"

	eproto "github.com/emicklei/proto"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// orders is a proto3 schema with a package, options, a message that
// reserves numbers and names, a map, a oneof and a nested message, an enum
// with an alias, and a service with an option of an imported extension.
const orders = `syntax = "proto3";

package shop.v1;

option go_package = "example.com/shop/v1;shopv1";
option java_multiple_files = true;

// Order is one order.
message Order {
  reserved 2, 9 to 11, 20 to max;
  reserved "legacy", "old_total";
  string id = 1;
  repeated Item items = 3 [deprecated = true];
  map<string, int64> counts = 4;
  oneof payment {
    string card = 5;
    string iban = 6;
  }
  message Item {
    int32 qty = 1;
  }
}

enum Status {
  option allow_alias = true;
  STATUS_UNSPECIFIED = 0;
  ACTIVE = 1;
  LIVE = 1 [deprecated = true];
  GONE = -2;
}

service Orders {
  option deprecated = false;
  rpc Get (Order) returns (Order);
  rpc Watch (Order) returns (stream Order) {
    option (google.api.http) = { get: "/v1/orders" };
  }
}
`

// A path selects by name what the file declares: its package and syntax,
// an option, a field's number, an enum value's number, a method's name, an
// option of a field, a value or a method, and what a message reserves.
// Each value is at the line of its token, with its name as its key, and a
// path without [*] sets no condition. Planted breaks: message matching any
// message; member returning the name for a field; enumValue setting the
// line of the name; add setting the condition on every path.
func TestAPathSelectsWhatTheFileDeclares(t *testing.T) {
	f := accepttest.File("api/v1/shop.proto", orders)
	for path, want := range map[string][]string{
		"package":                                           {"api/v1/shop.proto:3=shop.v1 key package"},
		"syntax":                                            {"api/v1/shop.proto:1=proto3 key syntax"},
		"edition":                                           {"no value: nothing in api/v1/shop.proto matches the path edition"},
		"option.go_package":                                 {"api/v1/shop.proto:5=example.com/shop/v1;shopv1 key go_package"},
		"option.java_multiple_files":                        {"api/v1/shop.proto:6=true key java_multiple_files"},
		"message.Order.field.id":                            {"api/v1/shop.proto:12=1 key id"},
		"message.Order.field.counts":                        {"api/v1/shop.proto:14=4 key counts"},
		"message.Order.field.iban":                          {"api/v1/shop.proto:17=6 key iban"},
		"message.Order.field.qty":                           {"no value: nothing in api/v1/shop.proto matches the path message.Order.field.qty"},
		"message.Order.message.Item.field.qty":              {"api/v1/shop.proto:20=1 key qty"},
		"message.Item.field.qty":                            {"no value: nothing in api/v1/shop.proto matches the path message.Item.field.qty"},
		"message.Order.field.items.option.deprecated":       {"api/v1/shop.proto:13=true key deprecated"},
		"message.Order.reserved.number":                     {"api/v1/shop.proto:10=2 key reserved", "api/v1/shop.proto:10=9 to 11 key reserved", "api/v1/shop.proto:10=20 to max key reserved"},
		"message.Order.reserved.name":                       {"api/v1/shop.proto:11=legacy key reserved", "api/v1/shop.proto:11=old_total key reserved"},
		"enum.Status.value.GONE":                            {"api/v1/shop.proto:29=-2 key GONE"},
		"enum.Status.value.LIVE.option.deprecated":          {"api/v1/shop.proto:28=true key deprecated"},
		"enum.Status.option.allow_alias":                    {"api/v1/shop.proto:25=true key allow_alias"},
		"service.Orders.rpc.Get":                            {"api/v1/shop.proto:34=Get key Get"},
		"service.Orders.option.deprecated":                  {"api/v1/shop.proto:33=false key deprecated"},
		"service.Orders.rpc.Watch.option.(google.api.http)": {`api/v1/shop.proto:36={ get: "/v1/orders" } (not literal) key (google.api.http)`},
	} {
		if got := shown(extractPath(t, path, f)); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", path, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
}

// [*] selects every one, in the file's order, and each value's condition
// is the path it matched, [*] written as the name. Planted breaks: the
// condition left with [*]; services matching every service whatever the
// name; enums reading values of an enum the step does not name.
func TestASplatSelectsEveryOneAndNamesIt(t *testing.T) {
	f := accepttest.File("s.proto", orders)
	same(t, extractPath(t, "message[*].field[*]", f),
		"s.proto:12=1 key id when message.Order.field.id",
		"s.proto:13=3 key items when message.Order.field.items",
		"s.proto:14=4 key counts when message.Order.field.counts",
		"s.proto:16=5 key card when message.Order.field.card",
		"s.proto:17=6 key iban when message.Order.field.iban")
	same(t, extractPath(t, "enum.Status.value[*]", f),
		"s.proto:26=0 key STATUS_UNSPECIFIED when enum.Status.value.STATUS_UNSPECIFIED",
		"s.proto:27=1 key ACTIVE when enum.Status.value.ACTIVE",
		"s.proto:28=1 key LIVE when enum.Status.value.LIVE",
		"s.proto:29=-2 key GONE when enum.Status.value.GONE")
	same(t, extractPath(t, "service[*].rpc[*]", f),
		"s.proto:34=Get key Get when service.Orders.rpc.Get",
		"s.proto:35=Watch key Watch when service.Orders.rpc.Watch")
	same(t, extractPath(t, "service.Other.rpc[*]", f), "no value: nothing in s.proto matches the path service.Other.rpc[*]")
	same(t, extractPath(t, "enum.Other.value[*]", f), "no value: nothing in s.proto matches the path enum.Other.value[*]")
	same(t, extractPath(t, "message.Order.message[*].field[*]", f), "s.proto:20=1 key qty when message.Order.message.Item.field.qty")
	same(t, extractPath(t, "option[*]", f),
		"s.proto:5=example.com/shop/v1;shopv1 key go_package when option.go_package",
		"s.proto:6=true key java_multiple_files when option.java_multiple_files")
}

// Values come file by file in the request's order, and a path that
// matches nothing in any file says so, naming how many files it read.
// Planted break: extract returning only the last file's values.
func TestValuesComeFileByFile(t *testing.T) {
	a, b := accepttest.File("a.proto", "package a;\n"), accepttest.File("b.proto", "\npackage b;\n")
	same(t, extractPath(t, "package", a, b), "a.proto:1=a key package", "b.proto:2=b key package")
	same(t, extractPath(t, "edition", a, b), "no value: nothing in the 2 files matches the path edition")
}

// An integer is its value in decimal, whether the file writes it in hex,
// in octal or in decimal, and -0 is 0; a float is as written, its sign
// included. protoc reads 010 as 8, where emicklei/proto reads 10. Planted
// breaks: intValue reading 010 as decimal; signed writing -0; number
// dropping a float's sign.
func TestNumbersAreReadAsProtocReadsThem(t *testing.T) {
	src := "syntax = \"proto2\";\nmessage M {\n  optional int32 a = 010;\n  optional int32 b = 0x1F [default = -0];\n" +
		"  optional double c = 3 [default = -1.5e3];\n  optional float d = 4 [default = inf];\n  optional int64 e = 5 [default = 0X7fffffffffffffff];\n" +
		"  optional sint32 g = 6 [default = -2147483648];\n  optional uint64 h = 7 [default = 18446744073709551615];\n}\n" +
		"enum E { Z = 0; N = -0x10; O = 017; }\n"
	f := accepttest.File("n.proto", src)
	same(t, extractPath(t, "message.M.field[*]", f),
		"n.proto:3=8 key a when message.M.field.a",
		"n.proto:4=31 key b when message.M.field.b",
		"n.proto:5=3 key c when message.M.field.c",
		"n.proto:6=4 key d when message.M.field.d",
		"n.proto:7=5 key e when message.M.field.e",
		"n.proto:8=6 key g when message.M.field.g",
		"n.proto:9=7 key h when message.M.field.h")
	same(t, extractPath(t, "message.M.field[*].option.default", f),
		"n.proto:4=0 key default when message.M.field.b.option.default",
		"n.proto:5=-1.5e3 key default when message.M.field.c.option.default",
		"n.proto:6=inf key default when message.M.field.d.option.default",
		"n.proto:7=9223372036854775807 key default when message.M.field.e.option.default",
		"n.proto:8=-2147483648 key default when message.M.field.g.option.default",
		"n.proto:9=18446744073709551615 key default when message.M.field.h.option.default")
	same(t, extractPath(t, "enum.E.value[*]", f),
		"n.proto:11=0 key Z when enum.E.value.Z",
		"n.proto:11=-16 key N when enum.E.value.N",
		"n.proto:11=15 key O when enum.E.value.O")
}

// A string is its text with its escapes read as protoc reads them, the
// strings after one another joined, in double or single quotes, blanks
// kept. A string whose bytes are not UTF-8 once read, such as "\xff", is
// returned as the file writes it and marked not literal. A head surrogate
// and a trail surrogate after it are one character, as protoc joins them.
// Planted breaks: strings returning only the first string; unquote leaving
// escapes as written; strings refusing bytes that are not UTF-8;
// codeEscape not joining a pair; codePoint writing the head alone.
func TestAStringIsReadAsProtocReadsIt(t *testing.T) {
	src := `option a = "one" 'two' "three";
option b = 'a b';
option c = "\t\x41\101\u00e9\U0001F600\?\'\"\\";
option d = "\xff\xfe";
option e = "";
option f = "\ud83d\ude00\U0000D83D\uDE00";
`
	same(t, extractPath(t, "option[*]", accepttest.File("s.proto", src)),
		"s.proto:1=onetwothree key a when option.a",
		"s.proto:2=a b key b when option.b",
		"s.proto:3=\tAAé😀?'\"\\ key c when option.c",
		`s.proto:4="\xff\xfe" (not literal) key d when option.d`,
		"s.proto:5= key e when option.e",
		"s.proto:6=😀😀 key f when option.f")
}

// A value whose meaning an imported file decides is returned as the file
// writes it and marked not literal: a custom option's, in parentheses,
// whatever its value, and a default of a type the file does not declare
// as a scalar, an enum's or a message's. An aggregate is not literal
// either. A name, such as a builtin enum option's SPEED, is literal.
// Planted breaks: addOption keeping a custom option literal; checkDefault
// keeping an enum default literal; constant marking an aggregate literal.
func TestAValueAnImportDecidesIsNotLiteral(t *testing.T) {
	src := `syntax = "proto2";
import "other.proto";
option (my.ext) = 5;
option (my.ext).size = "x";
option optimize_for = SPEED;
message M {
  optional other.Color c = 1 [default = RED];
  optional int32 n = 2 [(rules).int32 = { gt: 0 }, deprecated = true];
}
`
	f := accepttest.File("i.proto", src)
	same(t, extractPath(t, "option[*]", f),
		"i.proto:3=5 (not literal) key (my.ext) when option.(my.ext)",
		`i.proto:4="x" (not literal) key (my.ext).size when option.(my.ext).size`,
		"i.proto:5=SPEED key optimize_for when option.optimize_for")
	same(t, extractPath(t, "message.M.field[*].option[*]", f),
		"i.proto:7=RED (not literal) key default when message.M.field.c.option.default",
		"i.proto:8={ gt: 0 } (not literal) key (rules).int32 when message.M.field.n.option.(rules).int32",
		"i.proto:8=true key deprecated when message.M.field.n.option.deprecated")
}

// A group is a field named in lower case, as protoc names it, and a
// message of its name; a oneof's fields are its message's. An extend
// block adds fields to another message, which may be imported, so no path
// selects them; a group in one is refused, since protoc declares its
// message beside the extend and errata does not keep it. Planted breaks:
// group keeping the group's name for the field; oneofElement dropping the
// fields; addMessage keeping an extend; extend not refusing a group.
func TestGroupsOneofsAndExtends(t *testing.T) {
	src := `syntax = "proto2";
message M {
  optional group Result = 1 {
    optional string url = 2;
  }
  oneof kind {
    option (o) = 1;
    string a = 3;
    group Inner = 4 { optional int32 x = 1; }
  }
  extend Other { optional int32 more = 100; }
  extensions 100 to 199;
}
extend M { optional int32 ext = 150; }
`
	f := accepttest.File("g.proto", src)
	same(t, extractPath(t, "message.M.field[*]", f),
		"g.proto:3=1 key result when message.M.field.result",
		"g.proto:8=3 key a when message.M.field.a",
		"g.proto:9=4 key inner when message.M.field.inner")
	same(t, extractPath(t, "message.M.message[*].field[*]", f),
		"g.proto:4=2 key url when message.M.message.Result.field.url",
		"g.proto:9=1 key x when message.M.message.Inner.field.x")
	same(t, extractPath(t, "message[*].field.ext", f), "no value: nothing in g.proto matches the path message[*].field.ext")
	same(t, extractPath(t, "package", accepttest.File("g.proto", "syntax = \"proto2\";\nmessage M { extensions 100 to 199; }\nextend M {\n  optional group EG = 150 { optional int32 a = 1; }\n}\n")),
		"error: g.proto:4: a group in an extend, whose message protoc declares beside the extend and errata does not read")
}

// A builtin option descriptor.proto declares repeated may be set more than
// once in a list, as protoc lets it, and each setting is a value: a
// field's targets and edition_defaults, an extension range's declaration.
// A singular one set twice is refused, by TestAFileProtocRefusesIsAnError.
// Planted break: once refusing a repeated option.
func TestARepeatedOptionMayBeSetMoreThanOnce(t *testing.T) {
	src := `syntax = "proto2";
message M {
  optional int32 a = 1 [
    targets = TARGET_TYPE_FIELD,
    targets = TARGET_TYPE_FILE,
    edition_defaults = { edition: EDITION_LEGACY, value: "1" },
    edition_defaults = { edition: EDITION_2023, value: "2" }
  ];
  extensions 100 to 199 [declaration = { number: 100 }, declaration = { number: 101 }];
}
`
	same(t, extractPath(t, "message.M.field.a.option[*]", accepttest.File("r.proto", src)),
		"r.proto:4=TARGET_TYPE_FIELD key targets when message.M.field.a.option.targets",
		"r.proto:5=TARGET_TYPE_FILE key targets when message.M.field.a.option.targets",
		`r.proto:6={ edition: EDITION_LEGACY, value: "1" } (not literal) key edition_defaults when message.M.field.a.option.edition_defaults`,
		`r.proto:7={ edition: EDITION_2023, value: "2" } (not literal) key edition_defaults when message.M.field.a.option.edition_defaults`)
}

// Under editions a file states its edition, reserves names as names, not
// strings, and sets features as options, which errata returns as written
// and never resolves: a field that writes no default has no value for it,
// whatever its features. Planted breaks: names taking strings under
// editions; edition not read.
func TestEditions(t *testing.T) {
	src := `edition = "2023";
option features.field_presence = IMPLICIT;
message M {
  reserved foo, bar;
  reserved 5;
  int32 a = 1 [features.field_presence = EXPLICIT, default = 7];
  int32 b = 2;
}
`
	f := accepttest.File("e.proto", src)
	same(t, extractPath(t, "edition", f), "e.proto:1=2023 key edition")
	same(t, extractPath(t, "option.features.field_presence", f), "e.proto:2=IMPLICIT key features.field_presence")
	same(t, extractPath(t, "message.M.reserved.name", f), "e.proto:4=foo key reserved", "e.proto:4=bar key reserved")
	same(t, extractPath(t, "message.M.field[*].option[*]", f),
		"e.proto:6=EXPLICIT key features.field_presence when message.M.field.a.option.features.field_presence",
		"e.proto:6=7 key default when message.M.field.a.option.default")
	same(t, extractPath(t, "message.M.field.b.option.default", f), "no value: nothing in e.proto matches the path message.M.field.b.option.default")
}

// A file protoc refuses is an error naming the file and the line, and
// for a number or a name taken twice the line of the first: a reserved
// number or name reused, a field number twice or in the extensions, out of
// range or in protoc's own 19000 to 19999, an enum number twice without
// allow_alias, a range that ends before it starts, reserved names written
// the way the syntax does not take, a default in proto3 or of the wrong
// type, a second package, a syntax after another statement, a singular
// builtin option set twice, at the top, in a field's brackets or in a
// oneof's body, two minus
// signs and three labels. An enum with allow_alias = false takes no alias.
// A number in a reserved range is found whatever order the ranges come in,
// and inside a wide range that a narrower one after it starts in. Planted
// breaks, each its row's check removed; a oneof's options each read into
// a list of its own; checkEnum taking allow_alias =
// false as true; indexRanges not sorting; indexRanges keeping no widest.
func TestAFileProtocRefusesIsAnError(t *testing.T) {
	for src, want := range map[string]string{
		"syntax = \"proto3\";\nmessage M {\n  int32 a = 1;\n  reserved 1;\n}":                                               "f.proto:3: the field a takes the number 1, which is reserved on line 4",
		"syntax = \"proto3\";\nmessage M {\n  reserved 3 to 5;\n  int32 a = 4;\n}":                                          "f.proto:4: the field a takes the number 4, which is reserved on line 3",
		"syntax = \"proto3\";\nmessage M {\n  reserved 9 to max;\n  int32 a = 9;\n}":                                        "f.proto:4: the field a takes the number 9, which is reserved on line 3",
		"syntax = \"proto3\";\nmessage M {\n  int32 a = 1;\n  reserved \"a\";\n}":                                           "f.proto:3: the field a takes the name a, which is reserved on line 4",
		"message M {\n  reserved 1 to 100, 5;\n  int32 a = 50;\n}":                                                          "f.proto:3: the field a takes the number 50, which is reserved on line 2",
		"message M {\n  reserved 50 to 60, 1 to 10;\n  int32 a = 5;\n}":                                                     "f.proto:3: the field a takes the number 5, which is reserved on line 2",
		"enum E {\n  reserved 2;\n  A = 0;\n  B = 2;\n}":                                                                    "f.proto:4: the value B takes the number 2, which is reserved on line 2",
		"enum E {\n  reserved \"B\";\n  A = 0;\n  B = 1;\n}":                                                                "f.proto:4: the value B takes the name B, which is reserved on line 2",
		"enum E {\n  reserved -5 to -1;\n  A = 0;\n  B = -3;\n}":                                                            "f.proto:4: the value B takes the number -3, which is reserved on line 2",
		"message M {\n  int32 a = 1;\n  int32 b = 1;\n}":                                                                    "f.proto:3: the field b takes the number 1, which the field a on line 2 takes already",
		"message M {\n  int32 a = 1;\n  int32 a = 2;\n}":                                                                    "f.proto:3: a second field named a; the first is on line 2",
		"message M {\n  extensions 100 to 199;\n  int32 a = 150;\n}":                                                        "f.proto:3: the field a takes the number 150, which the message's extensions take on line 2",
		"message M { int32 a = 0; }":                                                                                        "f.proto:1: the field a's number 0 lies outside 1 to 536870911, which protoc refuses",
		"message M { int32 a = 536870912; }":                                                                                "f.proto:1: the field a's number 536870912 lies outside 1 to 536870911",
		"message M { int32 a = 19000; }":                                                                                    "f.proto:1: the field a's number 19000 lies in 19000 to 19999, which protoc keeps for itself",
		"message M { int32 a = 19999; }":                                                                                    "lies in 19000 to 19999",
		"enum E {\n  A = 0;\n  B = 0;\n}":                                                                                   "f.proto:3: the value B takes the number 0, which the value A on line 2 takes already; protoc allows that only with option allow_alias = true",
		"enum E { A = 2147483648; }":                                                                                        "f.proto:1: the number 2147483648 lies outside -2147483648 to 2147483647",
		"enum E { A = -2147483649; }":                                                                                       "f.proto:1: the number -2147483649 lies outside",
		"message M { reserved 5 to 4; }":                                                                                    "f.proto:1: the range 5 to 4 ends before it starts",
		"message M { reserved 0; }":                                                                                         "f.proto:1: the number 0 lies outside 1 to 536870911",
		"syntax = \"proto3\";\nmessage M { reserved foo; }":                                                                 "f.proto:2: reserved names, which protoc refuses in a file of this syntax or edition",
		"edition = \"2023\";\nmessage M { reserved \"foo\"; }":                                                              "f.proto:2: reserved strings, which protoc refuses in a file of this syntax or edition",
		"syntax = \"proto3\";\nmessage M { int32 a = 1 [default = 5]; }":                                                    "f.proto:2: a default in proto3, which protoc refuses",
		"message M { optional uint32 a = 1 [default = -5]; }":                                                               `f.proto:1: the default "-5" does not suit the type uint32`,
		"message M { optional int32 a = 1 [default = 2147483648]; }":                                                        `the default "2147483648" does not suit the type int32`,
		"message M { optional bool a = 1 [default = 1]; }":                                                                  `the default "1" does not suit the type bool`,
		"message M { optional string a = 1 [default = x]; }":                                                                `the default "x" does not suit the type string`,
		"message M { optional double a = 1 [default = \"x\"]; }":                                                            `the default "x" does not suit the type double`,
		"package a;\npackage b;":                                                                                            "f.proto:2: a second package statement, which protoc refuses",
		"package a;\nsyntax = \"proto3\";":                                                                                  "f.proto:2: the syntax statement comes after another; protoc takes it only as the file's first",
		"package a;\nedition = \"2023\";":                                                                                   "f.proto:2: the edition statement comes after another",
		"syntax = \"proto4\";":                                                                                              `f.proto:1: the syntax is "proto4"; protoc reads proto2 and proto3`,
		"option java_package = \"a\";\noption java_package = \"b\";":                                                        "f.proto:2: the option java_package is set twice here, which protoc refuses",
		"message M {\n  optional int32 a = 1 [deprecated = true,\n    deprecated = false];\n}":                              "f.proto:3: the option deprecated is set twice here, which protoc refuses",
		"enum E {\n  option allow_alias = false;\n  A = 0;\n  B = 0;\n}":                                                    "f.proto:4: the value B takes the number 0, which the value A on line 3 takes already",
		"message M {\n  oneof o {\n    option deprecated = true;\n    option deprecated = false;\n    int32 a = 1;\n  }\n}": "f.proto:4: the option deprecated is set twice here, which protoc refuses",
		"option a = --1;": "f.proto:1: two minus signs in a row, which protoc refuses",
		"message M { optional optional optional int32 a = 1; }": "f.proto:1: three labels in a row, which protoc refuses",
	} {
		got := shown(extractPath(t, "package", accepttest.File("f.proto", src)))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], want) {
			t.Errorf("%q: got %q, want an error with %q", src, got, want)
		}
	}
}

// A statement errata and emicklei/proto read differently makes the file
// an error, naming its line: a field without its ;, which emicklei/proto
// takes, or one whose = errata finds nowhere emicklei/proto read, as an rpc
// in an rpc's body, which emicklei/proto drops and protoc refuses, or a
// statement emicklei/proto places on another token than its first, as a
// field with a comment after its label, which errata refuses rather than
// guess where the statement starts. So does an enum value, an extensions
// statement with options, or a statement option without its ;, each of
// which emicklei/proto takes. Planted breaks: closes passing a field with
// no ;; unread passing every =; enumValue, extensions and ends each
// taking a statement without its ;.
func TestAStatementReadDifferentlyIsAnError(t *testing.T) {
	const want = "emicklei/proto and errata read the statement here differently, so errata reads nothing of the file"
	for src, line := range map[string]string{
		"message M {\n  int32 a = 1\n}":                                                         "2",
		"message M {\n  int32 a = 1 int32 b = 2;\n}":                                            "2",
		"message M {\n  reserved 1 2;\n}":                                                       "2",
		"service S {\n  rpc A(M) returns (M) { rpc B(M) returns (M); }\n}":                      "2",
		"syntax = \"proto2\";\nmessage M {\n  optional /* c */ int32 a = 1;\n}":                 "3",
		"enum E {\n  A = 0 [deprecated = true] B = 1;\n}":                                       "2",
		"message M {\n  extensions 5 to 9 [verification = UNVERIFIED] optional int32 a = 1;\n}": "2",
		"option java_package = \"a\"\noption go_package = \"b\";":                               "1",
	} {
		got := shown(extractPath(t, "package", accepttest.File("f.proto", src)))
		if len(got) != 1 || got[0] != "error: f.proto:"+line+": "+want {
			t.Errorf("%q: got %q, want the error at line %s", src, got, line)
		}
	}
}

// A file that does not parse is an error at the line errata counts for
// the place emicklei/proto names, where a lone CR ends a line too, and
// with emicklei/proto's message, which names emicklei/proto, since protoc
// may take the file. Planted breaks: parseError taking
// emicklei/proto's line as errata's; offset counting bytes for columns.
func TestAFileThatDoesNotParseIsAnError(t *testing.T) {
	same(t, extractPath(t, "package", accepttest.File("f.proto", "// a\r// b\nmessage M {\n  int32 a = ;\n}")),
		`error: f.proto:4: emicklei/proto does not parse it: found ";" but expected [field sequence number]`)
	same(t, extractPath(t, "package", accepttest.File("f.proto", "option a = \"é\"; message M { int32 a = ; }")),
		`error: f.proto:1: emicklei/proto does not parse it: found ";" but expected [field sequence number]`)
}

// A panic in emicklei/proto is an error about the file, not a crash of
// the plugin, and so is an error of its that names no place. Planted
// breaks: parseTree without its recover; parseError indexing a message
// with no place.
func TestAParserThatPanicsOrNamesNoPlaceIsAnError(t *testing.T) {
	was := parseWith
	t.Cleanup(func() { parseWith = was })
	parseWith = func(io.Reader) (*eproto.Proto, error) { panic("index out of range") }
	same(t, extractPath(t, "package", accepttest.File("f.proto", "package a;")), "error: f.proto:1: emicklei/proto stops reading the file: index out of range")
	parseWith = func(io.Reader) (*eproto.Proto, error) { return nil, errors.New("broken") }
	same(t, extractPath(t, "package", accepttest.File("f.proto", "package a;")), "error: f.proto:1: emicklei/proto does not parse it: broken")
}

// A file's values stop at room, what the request's earlier files left of
// wire.MaxValues, with an error naming the line of the first past it.
// Planted break: add appending past room.
func TestValuesPastTheLimitAreAnError(t *testing.T) {
	s, err := parseSpec([]byte(`{"path": "enum.E.value[*]"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.read(accepttest.File("f.proto", "enum E {\n  A = 0;\n  B = 1;\n}"), 1, 32<<20)
	if err == nil || err.Error() != "f.proto:3: the files hold more than 100000 values, the limit; narrow the path or the files" {
		t.Fatalf("got %v", err)
	}
}
