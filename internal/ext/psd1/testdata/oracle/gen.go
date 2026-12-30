//go:build ignore

// Command gen writes the cases the psd1 kind's oracle asks PowerShell
// about, and merges PowerShell's answers into the file the tests replay.
// From internal/ext/psd1/testdata/oracle:
//
//	go run gen.go cases <dir>                    # write <dir>/data, <dir>/man and <dir>/mods
//	cp oracle.ps1 <dir>/
//	for c in none de-DE tr-TR; do pwsh -NoProfile -File <dir>/oracle.ps1 <dir> $c; done >answers-<n>.txt
//	go run gen.go merge answers-*.txt            # write ../oracle.json
//
// The loop runs in a container of each image, with <dir> copied in. The
// images, pinned by digest, are PowerShell 7.6.11 and 7.4.6, and merge
// takes 7.6.11's answers first, so an error's wording is its:
//
//	mcr.microsoft.com/dotnet/sdk@sha256:75e4e163eab3277548a21815b44d3ac4aef3ecfd86150ab7543ba9074555dc2e
//	mcr.microsoft.com/powershell@sha256:206a748b34deec1b64553fcfa92294fc871c2df5855e9f340df172756bef201f
//
// Each runs every case under three cultures: the image's own, de-DE and
// tr-TR. merge takes every answer file and keeps one answer a case: the
// one they all give, a hashtable's pairs in any order, or a refusal where
// any refuses, since errata must not vouch for a file one of them will not
// load. Answers that differ otherwise stop the merge.
//
// The cases are the files the first probes asked about, the three files of
// ../samples, the hand written cases of probes.json (a review's, its
// fix's, and module lists that mix literal records with others), then
// seeded generated ones: a hashtable of strings of the four kinds,
// numbers, constants, variables, arrays and hashtables, spread over lines
// with comments, line continuations and semicolons, and a quarter of them
// with one character inserted, deleted or swapped. Each is asked of
// Import-PowerShellDataFile. The manifest cases are module manifests whose
// RequiredModules name stub modules oracle.ps1 installs, asked of
// Test-ModuleManifest too.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tcase is one case and what PowerShell made of it.
type tcase struct {
	Name     string          `json:"name"`
	Text     string          `json:"text"`
	Manifest bool            `json:"manifest,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
	Error    string          `json:"error,omitempty"`
	TMM      *tmm            `json:"tmm,omitempty"`
}

// tmm is what Test-ModuleManifest read of a manifest, or its error.
type tmm struct {
	Version   string   `json:"version"`
	PSVersion string   `json:"psversion"`
	Req       []req    `json:"req"`
	Tags      []string `json:"tags"`
	Pre       string   `json:"pre"`
	Err       string   `json:"err,omitempty"`
}

// req is one module of RequiredModules as Test-ModuleManifest lists it.
type req struct {
	N string `json:"n"`
	V string `json:"v"`
}

// fixed are the cases of the first probes, each named for what it asks.
var fixed = []struct{ name, text string }{
	{"KB", "@{a=1KB}"},
	{"TRUE", "@{a=$TRUE}"},
	{"arr_empty_comma", "@{a=@(@(), 'x')}"},
	{"arr_empty_nl", "@{a=@(@()\n'x')}"},
	{"arr_emptyonly", "@{a=@()}"},
	{"arr_ht", "@{a=@(@{x=1})}"},
	{"arr_ht2", "@{a=@(@(@{x=1},@{y=2}))}"},
	{"arr_mixed", "@{a=@('a','b'\n'c')}"},
	{"arr_nested", "@{a=@(@('a','b'))}"},
	{"arr_one", "@{a=@('a')}"},
	{"arr_semi", "@{a=@('a';'b')}"},
	{"arr_unary", "@{a=@(,@('a','b'))}"},
	{"bare_cmd", "@{a=foo}"},
	{"big", "@{a=9223372036854775808}"},
	{"bigger", "@{a=99999999999999999999999999999999}"},
	{"bin", "@{a=0b101}"},
	{"bom", "\ufeff@{a=1}"},
	{"bt_0", "@{a=\"`0\"}"},
	{"bt_cont", "@{a=`\n1}"},
	{"bt_e", "@{a=\"`e\"}"},
	{"bt_nl", "@{a=\"a`\nb\"}"},
	{"bt_q", "@{a=\"`q\"}"},
	{"cast", "@{a=[version]'1.0'}"},
	{"cmd_before", "Get-Date\n@{a=1}"},
	{"cmt_between", "@{a=1 # c\n b=2}"},
	{"cmt_block_ml", "<#\nx\n#>@{a=1}"},
	{"cmt_eol", "@{a=1#c\n}"},
	{"cmt_inline", "@{a=<#c#>1}"},
	{"comma_entries", "@{a=1,b=2}"},
	{"comma_nl", "@{a='a',\n'b'}"},
	{"cr_only", "@{a=1\rb=2}"},
	{"dbl1e14", "@{a=100000000000000.0}"},
	{"dbl1e15", "@{a=1000000000000000.0}"},
	{"dbl_01", "@{a=0.1}"},
	{"dbl_10", "@{a=10.0}"},
	{"dbl_51", "@{a=5.1}"},
	{"dbl_neg0", "@{a=-0.0}"},
	{"dbl_small", "@{a=0.00001}"},
	{"dbl_small2", "@{a=0.0001}"},
	{"dotreal", "@{a=.5}"},
	{"double_semi", "@{a=1;;b=2}"},
	{"dq_brace_var", "@{a=\"${a}\"}"},
	{"dq_bt_end", "@{a=\"a`\"}"},
	{"dq_bt_quote", "@{a=\"say `\"hi`\"\"}"},
	{"dq_dollar_end", "@{a=\"a$\"}"},
	{"dq_dollar_paren", "@{a=\"x$(')')y\"}"},
	{"dq_dollar_space", "@{a=\"a$ b\"}"},
	{"dq_esc", "@{a=\"say \"\"hi\"\"\"}"},
	{"dq_esc_dollar", "@{a=\"`$x\"}"},
	{"dq_true", "@{a=\"x$true\"}"},
	{"dq_var", "@{a=\"$x\"}"},
	{"dsuf", "@{a=1d}"},
	{"dsuf2", "@{a=1.50d}"},
	{"dup_case", "@{a=1; A=2}"},
	{"dup_dq", "@{a=1; \"A\"=2}"},
	{"dup_int", "@{1=1; 1=2}"},
	{"dup_quoted", "@{a=1; 'A'=2}"},
	{"dup_ws_after_bare", "@{a =1; a= 2}"},
	{"e400", "@{a=1e400}"},
	{"empty_ht", "@{}"},
	{"endash", "@{a=\u20131}"},
	{"exp", "@{a=1e3}"},
	{"ff", "@{a=\f1}"},
	{"hash_in_word", "@{a=b#c\n}"},
	{"here_after", "@{a=@'\nx\n'@; b=2}"},
	{"here_blankline", "@{a=@'\n\nx\n\n'@}"},
	{"here_crlf", "@{a=@\"\r\nab\r\ncd\r\n\"@}"},
	{"here_dq_esc", "@{a=@\"\na`tb\n\"@}"},
	{"here_dq_quotes", "@{a=@\"\nit's \"\"x\"\"\n\"@}"},
	{"here_dq_var", "@{a=@\"\n$x\n\"@}"},
	{"here_empty", "@{a=@\"\n\"@}"},
	{"here_lead_sp", "@{a=@\"\nab\n \"@}"},
	{"here_lf", "@{a=@\"\nab\n\"@}"},
	{"here_sq_quotes", "@{a=@'\nit''s \"x\"\n'@}"},
	{"here_text_after", "@{a=@\" x\nab\n\"@}"},
	{"here_trailing_sp", "@{a=@\"  \nab\n\"@}"},
	{"hex", "@{a=0x10}"},
	{"hexff", "@{a=0xFFFFFFFF}"},
	{"if_stmt", "@{a=if ($true) {1} else {2}}"},
	{"int32max", "@{a=2147483648}"},
	{"int_str_key", "@{1=1; '1'=2}"},
	{"kb", "@{a=1kb}"},
	{"kbbig", "@{a=9223372036854775807kb}"},
	{"key_colon", "@{a:b=1}"},
	{"key_dash", "@{a-b=1}"},
	{"key_digitfirst", "@{1a=1}"},
	{"key_dollar", "@{$true = 'x'}"},
	{"key_dollar_dq", "@{\"a$x\"=1}"},
	{"key_dot", "@{a.b=1}"},
	{"key_dup_eacute", "@{\u00e9=1; \u00c9=2}"},
	{"key_eacute", "@{\u00e9=1}"},
	{"key_kelvin", "@{k=1; \u212a=2}"},
	{"key_long_s", "@{s=1; \u017f=2}"},
	{"key_neg", "@{-1 = 'x'}"},
	{"key_num_then_eq", "@{1 = 'x'}"},
	{"key_real", "@{1.5 = 'x'}"},
	{"key_slash", "@{a/b = 1}"},
	{"key_us", "@{_a=1}"},
	{"l", "@{a=1l}"},
	{"lead_semi", "@{;a=1}"},
	{"mult_real", "@{a=1.5kb}"},
	{"n", "@{a=1n}"},
	{"nbsp", "@{a=\u00a01}"},
	{"neg", "@{a=-1}"},
	{"neg_space", "@{a=- 1}"},
	{"nl_after_eq", "@{a=\n1}"},
	{"nl_before_eq", "@{a\n=1}"},
	{"nothing", "# x\n"},
	{"null", "@{a=$null}"},
	{"num_trail", "@{a=1x}"},
	{"ordered", "[ordered]@{a=1}"},
	{"paren", "@{a=('x')}"},
	{"plus", "@{a=1 + 2}"},
	{"pos", "@{a=+1}"},
	{"psscriptroot", "@{a=$PSScriptRoot}"},
	{"real", "@{a=1.5}"},
	{"realdot", "@{a=1.}"},
	{"semi_after", "@{a=1};"},
	{"smart_dq", "@{a=\"x\u201d}"},
	{"smart_in_sq", "@{a='x\u2019s'}"},
	{"smart_sq", "@{a=\u2018x\u2019}"},
	{"sq_crlf", "@{a='a\r\nb'}"},
	{"sq_esc", "@{a='it''s'}"},
	{"sq_nl", "@{a='a\nb'}"},
	{"str_key_bare_value", "@{'my key'='v'}"},
	{"subexpr", "@{a=$(1)}"},
	{"true", "@{a=$true}"},
	{"two_ht", "@{a=1}\n@{b=2}"},
	{"u110000", "@{a=\"`u{110000}\"}"},
	{"u41", "@{a=\"`u{41}\"}"},
	{"uD800", "@{a=\"`u{D800}\"}"},
	{"u_7digits", "@{a=\"`u{0000041}\"}"},
	{"u_empty", "@{a=\"`u{}\"}"},
	{"u_noblock", "@{a=\"`u41\"}"},
	{"unary_comma", "@{a=,'a'}"},
	{"ver_unq", "@{a=1.2.3}"},
	{"vt", "@{a=\u000b1}"},
	{"ws_before_ht", "  \n@{a=1}"},
	{"y300", "@{a=300y}"},
	{"Kb", "@{a=1Kb}"},
	{"PB", "@{a=1PB}"},
	{"arr_false", "@{a=@($false,$null,$True)}"},
	{"arr_ht_nl", "@{a=@(\n@{x=1}\n@{y=2}\n)}"},
	{"arr_trail_comma", "@{a=@(1,2,)}"},
	{"at_space", "@ {a=1}"},
	{"b32", "@{a=0b11111111111111111111111111111111}"},
	{"b33", "@{a=0b111111111111111111111111111111111}"},
	{"b64", "@{a=0b1111111111111111111111111111111111111111111111111111111111111111}"},
	{"b65", "@{a=0b11111111111111111111111111111111111111111111111111111111111111111}"},
	{"b_empty", "@{a=0b}"},
	{"bom_ws", "\ufeff  @{a=1}"},
	{"bt_esc", "@{a=\"`a`b`f`v`r`n`t\"}"},
	{"bt_space_cont", "@{a=` \n1}"},
	{"cmt_empty", "<##>@{a=1}"},
	{"cmt_hashgt", "<# a #> #> @{a=1}"},
	{"cmt_unterm", "@{a=1} <# x"},
	{"dbl_minus", "@{a=--1}"},
	{"dq_key", "@{\"a b\"=1}"},
	{"dq_key_esc", "@{\"a`tb\"=1}"},
	{"dup_ws_bare_q", "@{ab=1; 'AB'=1}"},
	{"eq_cmt_nl", "@{a = # c\n 1}"},
	{"gbneg", "@{a=-1gb}"},
	{"h10kb", "@{a=0x10kb}"},
	{"h16f", "@{a=0xFFFFFFFFFFFFFFFF}"},
	{"h17", "@{a=0x1FFFFFFFFFFFFFFFF}"},
	{"h80", "@{a=0x80000000}"},
	{"h9digits", "@{a=0x100000000}"},
	{"hX", "@{a=0X1f}"},
	{"h_empty", "@{a=0x}"},
	{"here_after_term", "@{a=@'\nx\n'@x}"},
	{"here_cmt_hdr", "@{a=@\" # c\nx\n\"@}"},
	{"here_cr", "@{a=@\"\rab\r\"@}"},
	{"here_crlf_hdr", "@{a=@'\r\nx\r\n'@}"},
	{"here_key", "@{@'\nk\n'@=1}"},
	{"here_mid", "@{a=@\"\na\"@\n\"@}"},
	{"here_tab_term", "@{a=@'\nx\n\t'@}"},
	{"hffkb", "@{a=0xFFFFFFFFkb}"},
	{"hffl", "@{a=0xFFFFFFFFl}"},
	{"hneg", "@{a=-0x10}"},
	{"hneg80", "@{a=-0x80000000}"},
	{"i32min", "@{a=-2147483648}"},
	{"i64max", "@{a=9223372036854775807}"},
	{"i64maxkb", "@{a=9007199254740992kb}"},
	{"i64min", "@{a=-9223372036854775808}"},
	{"k_A_b", "@{A_b=1}"},
	{"k_a1", "@{a1=1}"},
	{"k_a1b", "@{a1b2=1}"},
	{"k_auml", "@{\u00e4=1}"},
	{"k_cjk", "@{\u4e2d=1}"},
	{"k_digit_in", "@{_1=1}"},
	{"k_omega", "@{\u03a9=1}"},
	{"key_data", "@{data=1}"},
	{"key_function", "@{function=1}"},
	{"key_if", "@{if=1}"},
	{"key_param", "@{param=1}"},
	{"key_true_bare", "@{true=1}"},
	{"key_with_dollar_sq", "@{'$a'=1}"},
	{"minus_var", "@{a=-$true}"},
	{"neg_str", "@{a=-'1'}"},
	{"negzero_int", "@{a=-0}"},
	{"nest_empty", "@{a=@{b=@()}}"},
	{"nest_ht_empty", "@{a=@{}}"},
	{"nested_dup", "@{a=1; b=@{A=1; a=2}}"},
	{"pb", "@{a=1pb}"},
	{"r00012", "@{a=00012}"},
	{"r10l", "@{a=1.0l}"},
	{"r15l", "@{a=1.5l}"},
	{"r1e5", "@{a=1.e5}"},
	{"r_1e21", "@{a=1e21}"},
	{"r_Eminus", "@{a=1E-3}"},
	{"r_big", "@{a=123456789012345678.5}"},
	{"r_e05", "@{a=1e-5}"},
	{"r_e_bare", "@{a=1.5e}"},
	{"r_e_only", "@{a=1e}"},
	{"r_eplus", "@{a=1e+3}"},
	{"r_lead0", "@{a=0001.5}"},
	{"r_many", "@{a=0.1234567890123456789}"},
	{"r_mult_e", "@{a=1e3kb}"},
	{"r_neg", "@{a=-1.5}"},
	{"r_neg_small", "@{a=-1.5e-7}"},
	{"r_posdot", "@{a=+.5}"},
	{"same_line", "@{a=1 b=2}"},
	{"semi_lines", "@{a=1\n;\nb=2}"},
	{"sp_sq_key", "@{ 'a' = 1 }"},
	{"sq_smart_key", "@{\u2018a\u2019=1}"},
	{"sub1", "@{a=\"x$(1)y\"}"},
	{"sub2", "@{a=\"x$('a')y\"}"},
	{"sub3", "@{a=\"x$(')')y\"}"},
	{"sub4", "@{a=\"$(\")\")\"}"},
	{"sub5", "@{a=\"x$(1\n)y\"}"},
	{"sub_empty", "@{a=\"$()\"}"},
	{"tb", "@{a=1tb}"},
	{"trail_comma", "@{a=1,}"},
	{"trail_nl_close", "@{\na=1\n\n}"},
	{"trail_semi", "@{a=1;}"},
	{"trailing_word", "@{a=1} x"},
	{"underscore", "@{a=1_000}"},
	{"val_after_semicolon_cmt", "@{a=1 <# x #> ; b=2}"},
	{"var_brace", "@{a=${x}}"},
	{"var_concat", "@{a=$PSScriptRoot\\x}"},
	{"var_env", "@{a=$env:HOME}"},
	{"var_idx", "@{a=$x[0]}"},
	{"var_member", "@{a=$PSScriptRoot.Length}"},
	{"arr_close_nl", "@{a=@(1\n)}"},
	{"arr_dsemi", "@{a=@(1;;2)}"},
	{"arr_lead_semi", "@{a=@(;1)}"},
	{"arr_nl_comma", "@{a=@('a'\n,'b')}"},
	{"arr_only_nl", "@{a=@(\n)}"},
	{"arr_sp", "@{a=@( )}"},
	{"b10kb", "@{a=0b10kb}"},
	{"b_l", "@{a=0b1l}"},
	{"big_dec", "@{a=-9223372036854775809}"},
	{"bneg", "@{a=-0b1}"},
	{"cmt_key_eq", "@{a <# c #> = 1}"},
	{"comma_cmt", "@{a='a', # c\n'b'}"},
	{"comma_space", "@{a='a' ,'b'}"},
	{"crlf_file", "@{\r\na = 1\r\nb = 'x'\r\n}\r\n"},
	{"dl_32", "@{a=2147483648l}"},
	{"dl_min", "@{a=-9223372036854775808l}"},
	{"dl_over", "@{a=9223372036854775808l}"},
	{"dollar_alone", "@{a=$}"},
	{"dq_amp", "@{a=\"$&\"}"},
	{"dq_brace_x", "@{a=\"${a b}\"}"},
	{"dq_caret", "@{a=\"$^\"}"},
	{"dq_colon", "@{a=\"a$:b\"}"},
	{"dq_d1", "@{a=\"$1\"}"},
	{"dq_dash", "@{a=\"$-\"}"},
	{"dq_dollar_at", "@{a=\"a$@b\"}"},
	{"dq_dollar_brack", "@{a=\"a$[b\"}"},
	{"dq_dollar_bt", "@{a=\"$`n\"}"},
	{"dq_dollar_dollar", "@{a=\"$$\"}"},
	{"dq_dollar_dot", "@{a=\"a$.b\"}"},
	{"dq_dollar_q2", "@{a=\"a$'b\"}"},
	{"dq_dq", "@{a=\"$\"\"\"}"},
	{"dq_question", "@{a=\"$?\"}"},
	{"dq_smart_esc", "@{a=\"say \u201c\u201chi\"}"},
	{"dq_smart_inner", "@{a=\"say \u201chi\u201d\"}"},
	{"dup_combining", "@{'\u00e9'=1; 'e\u0301'=2}"},
	{"dup_dotless", "@{'I'=1; '\u0131'=2}"},
	{"dup_fullwidth", "@{'a'=1; '\uff41'=2}"},
	{"dup_nul", "@{'a'=1; 'a\u0000'=2}"},
	{"dup_shy", "@{'ab'=1; 'a\u00adb'=2}"},
	{"dup_sigma", "@{'\u03c3'=1; '\u03c2'=2}"},
	{"dup_sz", "@{'\u00df'=1; 'ss'=2}"},
	{"dup_trailing_sp", "@{'a'=1; 'a '=2}"},
	{"dup_turkish", "@{'i'=1; '\u0130'=2}"},
	{"dup_zwsp", "@{'ab'=1; 'a\u200bb'=2}"},
	{"h0xkb", "@{a=0xkb}"},
	{"h0xl", "@{a=0xl}"},
	{"here_arr", "@{a=@(@'\nx\n'@, 'y')}"},
	{"here_arr_nl", "@{a=@(@'\nx\n'@\n'y')}"},
	{"here_smart", "@{a=@\u2018\nx\n\u2019@}"},
	{"hex_d", "@{a=0x1d}"},
	{"hex_lower_digits", "@{a=0xabcdef}"},
	{"hex_upper_suffix", "@{a=0x1FL}"},
	{"hl_min", "@{a=-0x8000000000000000}"},
	{"hpos", "@{a=+0x10}"},
	{"ht_in_arr_comma", "@{a=@{x=1},@{y=2}}"},
	{"ht_nl_comma", "@{a='a'\n,'b'}"},
	{"kbl", "@{a=1kbl}"},
	{"key_eq_nl_end", "@{a=\n}"},
	{"key_eq_only", "@{a=}"},
	{"key_only", "@{a}"},
	{"lkb", "@{a=1lkb}"},
	{"lkb_over", "@{a=9223372036854775807lkb}"},
	{"nested_arr_comma", "@{a=@(1,2),@(3)}"},
	{"r_D", "@{a=1.5D}"},
	{"r_dot_e", "@{a=.5e1}"},
	{"r_dot_only", "@{a=.}"},
	{"r_inf_mult", "@{a=1e308kb}"},
	{"r_l", "@{a=1.5e3l}"},
	{"r_mult_neg", "@{a=-.5kb}"},
	{"rcase_E", "@{a=1.5E3}"},
	{"sq_in_dq_smart", "@{a=\"it\u2019s\"}"},
	{"sq_smart_close_esc", "@{a='it\u2019\u2019s'}"},
	{"sq_smart_mixed_esc", "@{a='it\u2019's'}"},
	{"sub_bad", "@{a=\"$(1 2)\"}"},
	{"sub_nested_par", "@{a=\"$((1))\"}"},
	{"sub_simple_cmd", "@{a=\"$(Get-Date)\"}"},
	{"two_eq", "@{a==1}"},
	{"uc12", "@{a=,1,2}"},
	{"uc_arr", "@{a=@(,1,2)}"},
	{"uc_nl", "@{a=,\n1}"},
	{"uc_space", "@{a=, 1}"},
	{"ucc", "@{a=,,1}"},
	{"val_rbrace_same", "@{a=1}"},
	{"var_1", "@{a=$1}"},
	{"var_caret", "@{a=$^}"},
	{"var_colon", "@{a=$:}"},
	{"var_dd", "@{a=$$}"},
	{"var_q", "@{a=$?}"},
	{"var_scope", "@{a=$global:x}"},
	{"var_true1", "@{a=$true1}"},
	{"var_unicode", "@{a=$\u00e9}"},
	{"var_us", "@{a=$_}"},
}

// stubs are the modules oracle.ps1 installs, each at one version, for the
// manifests' RequiredModules: the generated manifests name the first four,
// ../samples/Tools.psd1 the next four, and probes.json names 42 with a
// number, a name the kind does not vouch for. Not 1: review-mod36 asks
// about RequiredModules = 1, which names a module no stub provides.
var stubs = []struct{ name, version, guid string }{
	{"Alpha", "1.0", "11111111-1111-1111-1111-111111111111"},
	{"Beta", "2.5", "22222222-2222-2222-2222-222222222222"},
	{"Gamma", "3.1.4", "33333333-3333-3333-3333-333333333333"},
	{"Delta", "1.5", "44444444-4444-4444-4444-444444444444"},
	{"PSReadLine", "2.3.4", "55555555-5555-5555-5555-555555555555"},
	{"Pester", "5.5.0", "66666666-6666-6666-6666-666666666666"},
	{"PSScriptAnalyzer", "1.22.0", "77777777-7777-7777-7777-777777777777"},
	{"platyPS", "0.14.2", "88888888-8888-8888-8888-888888888888"},
	{"42", "1.0", "99999999-9999-9999-9999-999999999999"},
}

// seeds are the generator's seeds, one run of cases each.
var seeds = []uint64{309, 1729, 4099, 6113, 8191, 2357}

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) >= 3 && os.Args[1] == "merge":
		check(merge(os.Args[2:]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <answers>...")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// all is every case, the fixed first.
func all() []tcase {
	var out []tcase
	for _, f := range fixed {
		out = append(out, tcase{Name: "fixed-" + f.name, Text: f.text})
	}
	samples, _ := filepath.Glob(filepath.Join("..", "samples", "*.psd1"))
	for _, f := range samples {
		data, err := os.ReadFile(f)
		check(err)
		out = append(out, tcase{Name: "sample-" + strings.TrimSuffix(filepath.Base(f), ".psd1"), Text: string(data), Manifest: filepath.Base(f) == "Tools.psd1"})
	}
	probes, err := os.ReadFile("probes.json")
	check(err)
	var hand []tcase
	check(json.Unmarshal(probes, &hand))
	out = append(out, hand...)
	for _, seed := range seeds {
		g := gen{r: rand.New(rand.NewPCG(seed, seed*7919))}
		for i := range 400 {
			out = append(out, tcase{Name: "gen-" + strconv.FormatUint(seed, 10) + "-" + strconv.Itoa(i), Text: g.mutate(g.file())})
		}
		for i := range 60 {
			out = append(out, tcase{Name: "man-" + strconv.FormatUint(seed, 10) + "-" + strconv.Itoa(i), Text: g.manifest(), Manifest: true})
		}
	}
	return out
}

// writeCases writes each case's file, and the stub modules.
func writeCases(dir string) error {
	for _, sub := range []string{"data", "man"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return err
		}
	}
	for _, c := range all() {
		if err := os.WriteFile(filepath.Join(dir, "data", c.Name+".psd1"), []byte(c.Text), 0o644); err != nil {
			return err
		}
		if c.Manifest {
			if err := os.WriteFile(filepath.Join(dir, "man", c.Name+".psd1"), []byte(c.Text), 0o644); err != nil {
				return err
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "man", "Tools.psm1"), nil, 0o644); err != nil {
		return err
	}
	for _, s := range stubs {
		d := filepath.Join(dir, "mods", s.name, s.version)
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		stub := fmt.Sprintf("@{ModuleVersion = '%s'; GUID = '%s'}\n", s.version, s.guid)
		if err := os.WriteFile(filepath.Join(d, s.name+".psd1"), []byte(stub), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// answer is one line oracle.ps1 printed.
type answer struct {
	Case string          `json:"case"`
	Data json.RawMessage `json:"data"`
	Err  string          `json:"err"`
	TMM  *tmm            `json:"tmm"`
}

// merge reads the answer files and writes ../oracle.json, one case a line.
func merge(answers []string) error {
	got := map[string][]answer{}
	for _, name := range answers {
		if err := readAnswers(name, got); err != nil {
			return err
		}
	}
	var b strings.Builder
	b.WriteString("[\n")
	cases := all()
	for i, c := range cases {
		a, err := agreed(c.Name, got[c.Name])
		if err != nil {
			return err
		}
		c.Data, c.Error, c.TMM = sorted(a.Data), classify(a.Err), a.TMM
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		b.Write(line)
		if i < len(cases)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return os.WriteFile(filepath.Join("..", "oracle.json"), []byte(b.String()), 0o644)
}

// readAnswers adds each answer of the file name to got, by case.
func readAnswers(name string, got map[string][]answer) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		if !strings.HasPrefix(sc.Text(), "{") {
			continue
		}
		var a answer
		if err := json.Unmarshal(sc.Bytes(), &a); err != nil {
			return err
		}
		got[a.Case] = append(got[a.Case], a)
	}
	return sc.Err()
}

// agreed is the one answer of a case: a refusal where any answer refuses,
// the parser's before an evaluation's, and else the answer all give.
func agreed(name string, as []answer) (answer, error) {
	if len(as) == 0 {
		return answer{}, fmt.Errorf("no answer for %s", name)
	}
	refusals := slices.DeleteFunc(slices.Clone(as), func(a answer) bool { return a.Err == "" && (a.TMM == nil || a.TMM.Err == "") })
	slices.SortStableFunc(refusals, func(x, y answer) int { return strings.Compare(classify(y.Err), classify(x.Err)) })
	if len(refusals) > 0 {
		r := refusals[0]
		if r.Err != "" {
			r.TMM = nil
			for _, a := range as {
				if a.TMM != nil && a.TMM.Err != "" {
					r.TMM = a.TMM
				}
			}
		}
		return r, nil
	}
	for _, a := range as[1:] {
		if !sameValue(as[0].Data, a.Data) || !reflect.DeepEqual(as[0].TMM, a.TMM) {
			return answer{}, fmt.Errorf("%s: PowerShell's answers differ:\n%s\n%s", name, as[0].Data, a.Data)
		}
	}
	return as[0], nil
}

// sameValue reports whether two values oracle.ps1 wrote are one, a
// hashtable's pairs in any order.
func sameValue(x, y json.RawMessage) bool {
	var vx, vy any
	if json.Unmarshal(x, &vx) != nil || json.Unmarshal(y, &vy) != nil {
		return false
	}
	return reflect.DeepEqual(canonical(vx), canonical(vy))
}

// sorted is v with each hashtable's pairs sorted, so that a rerun, whose
// .NET hashes strings with another seed, writes the same file.
func sorted(v json.RawMessage) json.RawMessage {
	if v == nil {
		return nil
	}
	var x any
	check(json.Unmarshal(v, &x))
	out, err := json.Marshal(canonical(x))
	check(err)
	return out
}

// canonical is v with each hashtable's pairs sorted.
func canonical(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = canonical(x)
		}
		if m, ok := t["m"].([]any); ok {
			slices.SortFunc(m, func(x, y any) int {
				jx, _ := json.Marshal(x)
				jy, _ := json.Marshal(y)
				return strings.Compare(string(jx), string(jy))
			})
		}
	case []any:
		for i, x := range t {
			t[i] = canonical(x)
		}
	}
	return v
}

// classify is an error of Import-PowerShellDataFile as the test reads it:
// parse, for a file PowerShell's parser refuses; dynamic, for one it
// parses and will not evaluate as data; or the message.
func classify(msg string) string {
	switch {
	case msg == "":
		return ""
	case strings.Contains(msg, "could not be parsed as a PowerShell Data File"):
		return "parse"
	case strings.Contains(msg, "dynamic expressions"):
		return "dynamic"
	}
	return msg
}

// gen draws cases.
type gen struct {
	r     *rand.Rand
	depth int
}

func (g *gen) n(k int) int { return g.r.IntN(k) }

func (g *gen) pick(xs ...string) string { return xs[g.n(len(xs))] }

func (g *gen) chance(p float64) bool { return g.r.Float64() < p }

// file is a hashtable with comments and space around it.
func (g *gen) file() string {
	g.depth = 0
	return g.pick("", "", "\xef\xbb\xbf", "# head\n", "<# a\nb #>\n", "\n ") + g.table() + g.pick("", "\n", "\r\n", " # tail", ";", "\n\n")
}

// table is a hashtable of a few pairs.
func (g *gen) table() string {
	g.depth++
	defer func() { g.depth-- }()
	var b strings.Builder
	b.WriteString("@{" + g.pick("", "", "\n", " ", "\r\n", "\n  ", " <# c #>"))
	for i, n := 0, g.n(5); i < n; i++ {
		if i > 0 {
			b.WriteString(g.pick("\n", "\n", ";", "; ", "\r\n", " # c\n", "<# c #>\n", "\n\n", ";\n", "\r", ";;", "\n;\n"))
		}
		b.WriteString(g.key() + g.pick(" = ", "=", " =\n  ", " <#c#>= ", " = # c\n ", "= `\n") + g.value())
	}
	b.WriteString(g.pick("", "\n", " ", ";", "\n", "\r\n", ";\n") + "}")
	return b.String()
}

// key is a name or a string, sometimes one PowerShell or errata refuses.
func (g *gen) key() string {
	switch g.n(10) {
	case 0, 1, 2, 3:
		return g.pick("a", "b", "A", "Name", "name", "NAME", "ModuleVersion", "if", "_x", "k1", "Ab", "Tags", "PSData", "data")
	case 4, 5:
		return "'" + g.pick("a", "A", "a b", "a-b", "é", "É", "ß", "ss", "a​b", "ab", "AB", "it''s", "K", "k", "a.b", "") + "'"
	case 6:
		return `"` + g.pick("a", "B", "a`tb", "$x", "a b", "ab", "é", "é") + `"`
	case 7:
		return g.pick("@'\nk\n'@", "1", "-1", "$true", "a-b", "ä", "a.b", "1a", "(1)")
	}
	return g.pick("a", "b", "A", "B")
}

// value is one value of any kind.
func (g *gen) value() string {
	k := g.n(14)
	if g.depth > 3 && k >= 10 {
		k = g.n(10)
	}
	switch k {
	case 0, 1:
		return g.single()
	case 2, 3:
		return g.double()
	case 4:
		return g.here()
	case 5, 6:
		return g.number()
	case 7:
		return g.pick("$true", "$false", "$null", "$TRUE", "$x", "$PSScriptRoot", "$env:HOME", "$_", "$?", "$true1", "${x}", "$")
	case 8:
		return g.commaList()
	case 9:
		return "," + g.pick("", " ", "\n") + g.value()
	case 10, 11:
		return g.arrayExpr()
	}
	return g.table()
}

// text is the inside of a string, of pieces that stress its quoting.
func (g *gen) text() string {
	var b strings.Builder
	for i, n := 0, g.n(5); i < n; i++ {
		b.WriteString(g.pick("a", "b", "1.2.3", " ", "x y", "'", "''", `"`, `""`, "`", "``", "$", "$x", "$ ", "$true", "`$x", "`n", "`t", "`0", "`u{41}", "`u{1F600}", "`u{110000}", "`u41", "`q", "#", "<#", "\n", "\r\n", "’", "“", "‘", "é", "@", "}", ")", ";", ",", "${x}", "$(1)", "$-", "$:a", "\t"))
	}
	return b.String()
}

// single is a single quoted string.
func (g *gen) single() string {
	q := g.pick("'", "'", "'", "‘", "’")
	t := g.text()
	if g.chance(0.8) {
		t = strings.NewReplacer("'", "''", "’", "’’", "‘", "‘‘").Replace(t)
	}
	return q + t + g.pick("'", "'", "'", "’")
}

// double is a double quoted string.
func (g *gen) double() string {
	t := g.text()
	if g.chance(0.8) {
		t = strings.NewReplacer(`"`, g.pick(`""`, "`\""), "“", "““").Replace(t)
	}
	return g.pick(`"`, `"`, `"`, "“") + t + g.pick(`"`, `"`, "”")
}

// here is a here-string of either kind.
func (g *gen) here() string {
	q := g.pick("'", `"`, "'", `"`, "‘", "“")
	closeq := q
	switch q {
	case "‘":
		closeq = g.pick("'", "’")
	case "“":
		closeq = g.pick(`"`, "”")
	}
	nl := g.pick("\n", "\n", "\r\n", "\r")
	var lines []string
	for i, n := 0, g.n(4); i < n; i++ {
		lines = append(lines, g.pick("", g.text(), "x", " "+closeq+"@", "a"+closeq+"@", "''", `""`))
	}
	body := strings.Join(lines, nl)
	if len(lines) > 0 {
		body += nl
	}
	return "@" + q + g.pick("", "", "  ", "\t", " x") + nl + body + g.pick("", "", "", " ", "\t") + closeq + "@"
}

// number is a number of any form PowerShell reads, or one near them.
func (g *gen) number() string {
	sign := g.pick("", "", "", "-", "+")
	var m string
	switch g.n(5) {
	case 0:
		m = g.digits("0123456789", 1+g.n(21))
	case 1:
		m = g.pick("0x", "0X") + g.digits("0123456789abcdefABCDEF", g.n(18))
	case 2:
		m = "0b" + g.digits("01", g.n(67))
	case 3:
		m = g.pick(g.digits("0123456789", g.n(4)), "0", "1") + "." + g.digits("0123456789", g.n(18))
	default:
		m = g.digits("0123456789", 1+g.n(3)) + g.pick("", ".", ".5") + g.pick("e", "E") + g.pick("", "+", "-") + g.digits("0123456789", g.n(4))
	}
	return sign + m + g.pick("", "", "", "", "l", "L", "kb", "MB", "lkb", "Gb", "pb", "d", "u", "y", "n", "x", "kbl")
}

// digits is n digits drawn from set, n of them up to the size asked.
func (g *gen) digits(set string, n int) string {
	var b strings.Builder
	for range n {
		b.WriteByte(set[g.n(len(set))])
	}
	return b.String()
}

// commaList is values with commas between them.
func (g *gen) commaList() string {
	parts := []string{g.value()}
	for i, n := 0, 1+g.n(3); i < n; i++ {
		parts = append(parts, g.pick(",", ", ", " ,", ",\n", ", # c\n", ",\n\n")+g.value())
	}
	return strings.Join(parts, "")
}

// arrayExpr is @( ) of statements.
func (g *gen) arrayExpr() string {
	g.depth++
	defer func() { g.depth-- }()
	var b strings.Builder
	b.WriteString("@(" + g.pick("", "", "\n", " ", ";", "\n;"))
	for i, n := 0, g.n(4); i < n; i++ {
		if i > 0 {
			b.WriteString(g.pick("\n", ";", "; ", ";;", "\r\n", " # c\n"))
		}
		b.WriteString(g.value())
	}
	b.WriteString(g.pick("", "\n", " ", ";") + ")")
	return b.String()
}

// mutate changes one character of a quarter of the texts: inserts one,
// deletes one or swaps two.
func (g *gen) mutate(t string) string {
	if !g.chance(0.25) {
		return t
	}
	rs := []rune(t)
	i := g.n(len(rs) + 1)
	switch g.n(3) {
	case 0:
		ins := []rune(g.pick("'", `"`, "`", "$", "@", "{", "}", "(", ")", ",", ";", "\n", " ", "#", "=", "-", ".", "a", "1", "’", " ", "–", "[", "<#"))
		rs = slices.Insert(rs, i, ins...)
	case 1:
		if i < len(rs) {
			rs = slices.Delete(rs, i, i+1)
		}
	default:
		if i+1 < len(rs) {
			rs[i], rs[i+1] = rs[i+1], rs[i]
		}
	}
	out := string(rs)
	if !utf8.ValidString(out) {
		return t
	}
	return out
}

// manifest is a module manifest of the keys the kind is asked about.
func (g *gen) manifest() string {
	g.depth = 0
	var b strings.Builder
	b.WriteString("@{\n")
	b.WriteString("  " + g.pick("ModuleVersion", "moduleversion", "MODULEVERSION") + " = " + g.version("1.2.3") + "\n")
	b.WriteString("  GUID = 'b5b1f6c4-3b7e-4f0b-9b0e-1c2d3e4f5a6b'\n")
	if g.chance(0.8) {
		b.WriteString("  PowerShellVersion = " + g.version(g.pick("5.1", "7.2", "7.4.0")) + "\n")
	}
	if g.chance(0.9) {
		b.WriteString("  RequiredModules = " + g.modules() + "\n")
	}
	b.WriteString("  PrivateData = @{ PSData = @{ Tags = " + g.pick("'solo'", "@('x', 'y')", "'x', 'y'", "@()", "@('x')", "@(\"a`tb\")") + "; Prerelease = " + g.pick("'beta1'", "'rc'", "\"preview\"", "''") + " } }\n")
	b.WriteString("}\n")
	return g.mutate(b.String())
}

// version is a version written as a string of one of the forms, or
// computed.
func (g *gen) version(v string) string {
	switch g.n(10) {
	case 0:
		return `"` + v + `"`
	case 1:
		return "@'\n" + v + "\n'@"
	case 2:
		return g.pick("1.2", "$PSScriptRoot", "\"$x\"", "[version]'1.0'")
	}
	return "'" + v + "'"
}

// modules is a RequiredModules value of names and hashtables.
func (g *gen) modules() string {
	var items []string
	for i, n := 0, 1+g.n(3); i < n; i++ {
		items = append(items, g.module())
	}
	switch g.n(3) {
	case 0:
		return strings.Join(items, ", ")
	case 1:
		return "@(" + strings.Join(items, ", ") + ")"
	}
	return "@(\n    " + strings.Join(items, "\n    ") + "\n  )"
}

// module is one module specification of a stub, in one of the forms
// PowerShell takes or refuses.
func (g *gen) module() string {
	s := stubs[g.n(4)]
	name := "ModuleName = '" + s.name + "'"
	switch g.n(12) {
	case 0, 1:
		return "'" + s.name + "'"
	case 2:
		return "@{" + name + "; ModuleVersion = '" + g.pick("1.0", s.version, "0.1") + "'}"
	case 3:
		return "@{" + name + "; RequiredVersion = '" + s.version + "'}"
	case 4:
		return "@{" + name + "; MaximumVersion = '" + g.pick("9.9", s.version, "99.0") + "'}"
	case 5:
		return "@{" + name + "; ModuleVersion = '0.1'; MaximumVersion = '99.0'}"
	case 6:
		return "@{" + name + "; ModuleVersion = '0.1'; RequiredVersion = '" + s.version + "'}"
	case 7:
		return "@{" + name + "}"
	case 8:
		return "@{" + name + "; GUID = '" + g.pick(s.guid, stubs[0].guid) + "'; ModuleVersion = '0.1'}"
	case 9:
		return "@{" + g.pick("modulename", "MODULENAME") + " = '" + s.name + "'; " + g.pick("moduleversion", "Moduleversion") + " = '0.1'}"
	case 10:
		return "@{" + name + "; ModuleVersion = '0.1'; Foo = 'x'}"
	}
	return "@{" + name + "; ModuleVersion = " + g.pick("1.0", "'0.1'", "\"0.1\"", "$x") + "}"
}
