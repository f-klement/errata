package firewall

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// nftModelled is the grammar of nft 1.1.3 that errata models in full: the
// commands, the members of a table's, a chain's and a set's block, the
// options of a set's element, and the statements of a rule, each with the
// rule of src/parser_bison.y that takes it and the check of src/evaluate.c,
// libnftnl or the kernel (Linux 6.12, net/netfilter/nf_tables_api.c) errata
// makes of it. Anything else the grammar takes leaves every record of the
// load not literal, with a condition that names it and its line, and is
// never refused: five rounds of review of #366 each found a construct
// errata passed over and read literal, a table's flags among them, which
// switch the whole table off. docs/reference.md lists the same entries.
var nftModelled = map[string]string{
	// base_cmd and its add_cmd, create_cmd, insert_cmd, flush_cmd,
	// delete_cmd and destroy_cmd; the kernel's nf_tables_newtable,
	// newchain, newrule, newset and newsetelem, and their delete and
	// flush.
	"command add table": "add_cmd TABLE", "command create table": "create_cmd TABLE: EEXIST",
	"command add chain": "add_cmd CHAIN", "command create chain": "create_cmd CHAIN: EEXIST",
	"command add rule": "add_cmd RULE", "command insert rule": "insert_cmd RULE",
	"command add set": "add_cmd SET", "command create set": "create_cmd SET: EEXIST",
	"command add map": "add_cmd MAP", "command create map": "create_cmd MAP: EEXIST",
	"command add element": "add_cmd ELEMENT", "command flush ruleset": "flush_cmd RULESET",
	"command flush table": "flush_cmd TABLE", "command flush chain": "flush_cmd CHAIN",
	"command flush set": "flush_cmd SET", "command flush map": "flush_cmd MAP",
	"command delete table": "delete_cmd TABLE", "command destroy table": "destroy_cmd TABLE",
	"command delete chain": "delete_cmd CHAIN", "command destroy chain": "destroy_cmd CHAIN",

	// table_block. table_options' FLAGS is no entry: dormant registers no
	// hook (nf_tables_register_hook), owner removes the table when nft
	// exits, and kernels before 6.9 refuse persist (NFT_TABLE_F_MASK).
	"table chain": "table_block CHAIN chain_identifier", "table set": "table_block SET set_identifier",
	"table map":     "table_block MAP set_identifier",
	"table comment": "table_options comment_spec: strlen at most NFTNL_UDATA_COMMENT_MAXLEN, 128",
	"table counter": "table_block COUNTER counter_block, empty or packets n bytes n",

	// chain_block. flags_spec, FLAGS OFFLOAD, is no entry: the kernel wants
	// a device that offloads (nft_chain_parse_netdev, NFT_CHAIN_HW_OFFLOAD).
	"chain type":    "hook_spec: chain_type_name_lookup, chain_hookname_lookup, prio_spec; evaluate.c chain_evaluate, std_prio_lookup; the kernel's nft_chain_parse_hook (a nat chain at NF_IP_PRI_CONNTRACK or below)",
	"chain device":  "dev_spec DEVICE string: the kernel's nft_netdev_hook_alloc looks the device up",
	"chain devices": "chain_block DEVICES = flowtable_expr: as a device",
	"chain policy":  "policy_spec: chain_policy ACCEPT or DROP, once a declaration; evaluate.c chain_evaluate refuses it on a chain with no hook",
	"chain comment": "chain_block comment_spec: at most 128 bytes",
	"chain rule":    "chain_block rule: stmt_list, then the statements below",

	// set_block and map_block, both. TIMEOUT, GC_INTERVAL, SIZE and every
	// stateful_stmt but a bare counter are no entries: a time_spec and a
	// size are checked by time_parse and the kernel's nft_set_elem_init
	// (ENFILE), which errata does not model.
	"set type":       "typeof_key_expr TYPE data_type_expr; map_block TYPE data_type_expr COLON data_type_expr",
	"set typeof":     "typeof_key_expr TYPEOF typeof_expr",
	"set flags":      "set_flag_list: set_flag CONSTANT, INTERVAL, TIMEOUT or DYNAMIC",
	"set elements":   "set_block ELEMENTS = set_block_expr; evaluate.c expr_evaluate_set_elem",
	"set auto-merge": "set_block AUTOMERGE",
	"set policy":     "set_mechanism POLICY set_policy_spec: PERFORMANCE or MEMORY",
	"set comment":    "set_block comment_spec: at most 128 bytes",
	"set counter":    "set_block stateful_stmt_list: counter_stmt alone, with no argument",

	// set_elem_option and set_elem_expr_option. TIMEOUT, EXPIRES and every
	// set_elem_stmt are no entries: evaluate.c __expr_evaluate_set_elem
	// matches an element's statements against the set's.
	"element comment": "set_elem_option comment_spec: at most 128 bytes",

	// stmt: the matches whose fields a record holds, read by match.
	"statement ip saddr": "payload_expr ip_hdr_expr SADDR", "statement ip daddr": "payload_expr ip_hdr_expr DADDR",
	"statement ip6 saddr": "payload_expr ip6_hdr_expr SADDR", "statement ip6 daddr": "payload_expr ip6_hdr_expr DADDR",
	"statement ip protocol": "ip_hdr_field PROTOCOL", "statement ip6 nexthdr": "ip6_hdr_field NEXTHDR",
	"statement meta l4proto": "meta_key_unqualified L4PROTO",
	"statement tcp sport":    "tcp_hdr_field SPORT", "statement tcp dport": "tcp_hdr_field DPORT",
	"statement udp sport": "udp_hdr_field SPORT", "statement udp dport": "udp_hdr_field DPORT",
	"statement sctp sport": "sctp_hdr_field SPORT", "statement sctp dport": "sctp_hdr_field DPORT",
	"statement dccp sport": "dccp_hdr_field SPORT", "statement dccp dport": "dccp_hdr_field DPORT",
	"statement udplite sport": "udplite_hdr_field SPORT", "statement udplite dport": "udplite_hdr_field DPORT",
	"statement th sport": "th_hdr_field SPORT", "statement th dport": "th_hdr_field DPORT",
	"statement iif": "meta_key_unqualified IIF: ifindex_type_parse", "statement oif": "meta_key_unqualified OIF: ifindex_type_parse",
	"statement iifname": "meta_key_unqualified IIFNAME: expr_evaluate_string, 1 to 15 bytes",
	"statement oifname": "meta_key_unqualified OIFNAME: expr_evaluate_string, 1 to 15 bytes",
	"statement vmap":    "map_expr VMAP: evaluate.c expr_evaluate_map",

	// stmt: the verdicts, and the statements that match nothing.
	"statement accept": "verdict_expr ACCEPT", "statement drop": "verdict_expr DROP",
	"statement continue": "verdict_expr CONTINUE", "statement return": "verdict_expr RETURN",
	"statement jump": "verdict_expr JUMP chain_expr", "statement goto": "verdict_expr GOTO chain_expr",
	"statement reject":     "reject_stmt: evaluate.c stmt_evaluate_reject, the kernel's nft_reject_validate",
	"statement counter":    "counter_stmt, counter_args PACKETS NUM BYTES NUM",
	"statement log":        "log_stmt: log_args, evaluate.c stmt_evaluate_log",
	"statement comment":    "rule comment_spec: at most 128 bytes",
	"statement notrack":    "notrack_stmt",
	"statement limit rate": "limit_stmt LIMIT RATE limit_mode limit_rate_pkts or limit_rate_bytes; the kernel's nft_limit_init",

	// stmt: match_stmt of these, compared with a value, a set or an order.
	"statement ct state": "ct_key STATE: ct_state_type", "statement ct status": "ct_key STATUS: ct_status_type",
	"statement ct direction": "ct_key DIRECTION: ct_dir_type", "statement ct mark": "ct_key MARK: mark_type",
	"statement meta mark": "meta_key_qualified MARK: mark_type", "statement ip ttl": "ip_hdr_field TTL",
	"statement ip6 hoplimit": "ip6_hdr_field HOPLIMIT", "statement tcp flags": "tcp_hdr_field FLAGS: tcp_flag_type",
	"statement icmp type": "icmp_hdr_field TYPE: icmp_type_type", "statement icmpv6 type": "icmp6_hdr_field TYPE: icmp6_type_type",
}

// nftSyntax are the errors of nft's scanner and parser errata refuses a
// file for besides the checks of nftModelled: nft reports each for every
// input of its shape, wherever it stands.
var nftSyntax = map[string]string{ //nolint:gosec // G101 reads "syntax token" as a credential; these are nft error classes
	"syntax token":   "scanner.l: a byte no token takes, a string with no closing quote, a \\ before no line end, a comment that ends the file with no line end, a @ or $ with no name, a NUL or a CR",
	"syntax brace":   "parser_bison.y: a { or [ with no closing, and a } or ] that closes nothing",
	"syntax define":  "parser_bison.y DEFINE, REDEFINE and UNDEFINE: the name, the =, a value define_rhs takes, a define named twice, and a $name no scope defines (symbol_lookup)",
	"syntax include": "scanner.l INCLUDE: a path in quotes, nested at most MAX_INCLUDE_DEPTH deep",
	"syntax flags":   "parser_bison.y table_flags (parse_table_flag: dormant, owner, persist) and flags_spec (offload alone)",
}

// readLimits are the refusals of what errata cannot hold at all, apart
// from nft: a request past max_bytes, one whose every file another
// includes, and text that is no UTF-8, which a record cannot hold.
var readLimits = map[string]string{
	"limit max_bytes": "the request's max_bytes, which bounds a read's tokens",
	"limit main":      "a file no other includes, which nft -f loads",
	"limit text":      "a record holds UTF-8 text",
	"limit line":      "a NUL, where iptables-restore ends a line and errata reads on, and a CR, which errata ends a line at and iptables-restore reads inside one: the two would cut the file's lines apart",
}

// keyedRefusal is a check of a read that fails, with the key of what it
// checks: a construct of nftModelled, an error of nftSyntax or readLimits,
// or "" for a construct errata does not model, which what names (unread,
// and unreadText in a restore file). settle is the one place an nftables
// read refuses a file, and only for a key refusable holds: a check of a
// construct errata models, or an error nft's scanner or parser reports for
// every input of its shape. Six rounds of review of #366 each found a
// refusal outside the allowlist until settle held them to it.
type keyedRefusal struct {
	key  string
	what string
	at   tok
	err  error
}

func (e *keyedRefusal) Error() string { return e.err.Error() }

func (e *keyedRefusal) Unwrap() error { return e.err }

// refusable reports whether a refusal of key refuses the file.
func refusable(key string) bool {
	_, modelled := nftModelled[key]
	_, syntax := nftSyntax[key]
	_, limit := readLimits[key]
	return modelled || syntax || limit
}

// refuse is a refusal at t of a check of key, a construct of nftModelled.
func refuse(key string, t tok, format string, args ...any) error {
	return &keyedRefusal{key: key, at: t, err: fail(t, format, args...)}
}

// syntaxError is a refusal at t of nft's scanner or parser, key one of
// nftSyntax.
func syntaxError(key string, t tok, format string, args ...any) error {
	return refuse(key, t, format, args...)
}

// unread is a construct at t that errata does not model, what naming it:
// settle leaves the read not literal for it, and never refuses it.
func unread(t tok, what string) error {
	return &keyedRefusal{what: what, at: t, err: fail(t, "%s, which errata does not model", what)}
}

// asRefusal is err as a refusal: one that is a refusal already keeps its key,
// and any other is the check of the construct being read, key, at at.
func asRefusal(err error, key string, at tok) *keyedRefusal {
	var ref *keyedRefusal
	if errors.As(err, &ref) {
		return ref
	}
	return &keyedRefusal{key: key, at: at, err: err}
}

// settle is the one place an nft read refuses: err refuses the file when
// its key, or key, that of the construct at at it failed in, is
// refusable. Any other failure leaves the read not literal, with a
// condition that names the construct and its line, and settle returns nil.
func (r *nftRead) settle(err error, key string, at tok) error {
	if err == nil {
		return nil
	}
	ref := asRefusal(err, key, at)
	if refusable(ref.key) {
		return ref
	}
	if r.unchecked == "" {
		r.unchecked = fmt.Sprintf("errata does not model %s at %s:%d, so nft decides whether the file loads", ref.construct(), ref.at.file, ref.at.line)
	}
	return nil
}

// construct names what a refusal checks, as a condition writes it.
func (e *keyedRefusal) construct() string {
	switch {
	case e.what != "":
		return e.what
	case e.key != "":
		return "the " + e.key
	}
	return strconv.Quote(e.err.Error())
}

// consult notes that the read reached the construct key, for the test
// that each production of the grammar's cases reaches its key.
func (r *nftRead) consult(key string) {
	if r.keys != nil {
		r.keys[key]++
	}
}

// modelled reports whether errata models construct, a key of nftModelled,
// and notes the read unchecked at t when it does not.
func (r *nftRead) modelled(t tok, construct string) bool {
	r.consult(construct)
	if _, ok := nftModelled[construct]; ok {
		return true
	}
	r.leaveUnchecked(t, "the "+construct)
	return false
}

// commentMax is the longest comment nft takes, in bytes
// (NFTNL_UDATA_COMMENT_MAXLEN, comment_spec).
const commentMax = 128

// checkComment refuses a comment past commentMax bytes, as comment_spec
// does, t being the comment's string.
func checkComment(t tok) error {
	if len(t.text) > commentMax {
		return fail(t, "a comment of %d bytes, which nft refuses: it takes %d at most", len(t.text), commentMax)
	}
	return nil
}

// checkCommentValue checks v, the token after comment at at, present
// false when none follows: comment_spec takes one string, in quotes or a
// word its scanner reads as a string, of at most commentMax bytes. nft
// refuses no string, a number and a define written after comment; a
// keyword, which its scanner reads as no string, errata does not model.
func checkCommentValue(at, v tok, present bool) error {
	switch {
	case !present:
		return fail(at, "comment with no string after it, which nft refuses")
	case v.defined && !at.defined:
		return fail(v, "a define after comment, which nft refuses: comment takes a string")
	case v.kind == tString:
		return checkComment(v)
	case v.kind == tWord:
		return commentWord(v)
	}
	return fail(v, "%s after comment, which nft refuses: comment takes a string", shown(v))
}

// commentWord checks a bare word v after comment: a number nft refuses,
// a name it takes as a string, a keyword errata does not read.
func commentWord(v tok) error {
	switch {
	case digitLed(v):
		return fail(v, "the number %s after comment, which nft refuses: comment takes a string", v.text)
	case nameStart(v.text) && !slices.Contains(keywords, v.text):
		return checkComment(v)
	}
	return unread(v, "comment "+shown(v))
}
