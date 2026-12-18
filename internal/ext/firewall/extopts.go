package firewall

import (
	"strconv"
	"strings"
)

// extensionData is the long options of each extension iptables 1.8.11
// ships, by family and name: the getopt_long table xtables_options_xfrm or
// xtables_merge_options builds from the highest revision's option table,
// as testdata/oracle/extopts.py writes it from iptables-1.8.11/extensions.
// A line led by a tab goes on with the options of the line before it.
//
// Each option is its name; how it takes its argument (nothing: none, "=":
// one, "?": one only after =, "==": one and the word after it, "+": none
// and a word after it that is no option); "#" and its id; then "m" when it
// may be given twice, "i" when it may be inverted, "M" when it must be
// given, and "x" and "r" with the ids, as hexadecimal bits, it excludes and
// it also requires (xtables_option_parse and xtables_options_fcheck). An
// option of an extension of the older API has no "M", "x" or "r", as its
// parse checks those itself.
//
// ECN names its option ecn-ip-ect, which misspell reads as a typo.
//
//nolint:misspell // iptables' own spelling
const extensionData = `
ip AUDIT type=#0M
ip6 AUDIT type=#0M
ip CHECKSUM checksum-fill#0M
ip6 CHECKSUM checksum-fill#0M
ip CLASSIFY set-class=#0M
ip6 CLASSIFY set-class=#0M
ip CLUSTERIP new#0 hashmode=#1 clustermac=#2 total-nodes=#3 local-node=#4 hash-init=#5
ip CONNMARK set-xmark=#8x13f set-mark=#0x13f and-mark=#3x13f or-mark=#4x13f xor-mark=#5x13f
	save-mark#1x13f restore-mark#2x13f left-shift-mark=#6 right-shift-mark=#7 ctmask=#9x800
	nfmask=#10x800 mask=#11x600
ip6 CONNMARK set-xmark=#8x13f set-mark=#0x13f and-mark=#3x13f or-mark=#4x13f xor-mark=#5x13f
	save-mark#1x13f restore-mark#2x13f left-shift-mark=#6 right-shift-mark=#7 ctmask=#9x800
	nfmask=#10x800 mask=#11x600
ip CONNSECMARK save#0x2 restore#1x1
ip6 CONNSECMARK save#0x2 restore#1x1
ip CT notrack#0 helper=#1 timeout=#2 ctevents=#3 expevents=#4 zone-orig=#6 zone-reply=#7 zone=#5
ip6 CT notrack#0 helper=#1 timeout=#2 ctevents=#3 expevents=#4 zone-orig=#6 zone-reply=#7
	zone=#5
ip DNAT to-destination=#0M random#3 persistent#5
ip6 DNAT to-destination=#0M random#3 persistent#5
ip6 DNPT src-pfx=#1M dst-pfx=#2M
ip DSCP set-dscp=#0x2 set-dscp-class=#1x1
ip6 DSCP set-dscp=#0x2 set-dscp-class=#1x1
ip ECN ecn-tcp-remove#0x6 ecn-tcp-cwr=#1x1 ecn-tcp-ece=#2x1 ecn-ip-ect=#3
ip6 HL hl-set=#0x7 hl-dec=#2x7 hl-inc=#1x7
ip HMARK hmark-tuple=#13 hmark-src-prefix=#0 hmark-dst-prefix=#1 hmark-sport-mask=#6
	hmark-dport-mask=#7 hmark-spi-mask=#3 hmark-sport=#4 hmark-dport=#5 hmark-spi=#2
	hmark-proto-mask=#8 hmark-rnd=#9 hmark-mod=#10M hmark-offset=#11
ip6 HMARK hmark-tuple=#13 hmark-src-prefix=#0 hmark-dst-prefix=#1 hmark-sport-mask=#6
	hmark-dport-mask=#7 hmark-spi-mask=#3 hmark-sport=#4 hmark-dport=#5 hmark-spi=#2
	hmark-proto-mask=#8 hmark-rnd=#9 hmark-mod=#10M hmark-offset=#11
ip IDLETIMER timeout=#0M label=#1M alarm#2
ip6 IDLETIMER timeout=#0M label=#1M alarm#2
ip LED led-trigger-id=#0M led-delay=#1 led-always-blink#2
ip6 LED led-trigger-id=#0M led-delay=#1 led-always-blink#2
ip LOG log-level=#6 log-prefix=#7 log-tcp-sequence#0 log-tcp-options#1 log-ip-options#2
	log-uid#3 log-macdecode#5
ip6 LOG log-level=#6 log-prefix=#7 log-tcp-sequence#0 log-tcp-options#1 log-ip-options#2
	log-uid#3 log-macdecode#5
ip MARK set-xmark=#4x1f set-mark=#0x1f and-mark=#1x1f or-mark=#2x1f xor-mark=#3x1f
ip6 MARK set-xmark=#4x1f set-mark=#0x1f and-mark=#1x1f or-mark=#2x1f xor-mark=#3x1f
ip MASQUERADE to-ports=#2 random#3 random-fully#4
ip6 MASQUERADE to-ports=#2 random#3 random-fully#4
ip NETMAP to=#0M
ip6 NETMAP to=#0M
ip NFLOG nflog-group=#0 nflog-prefix=#1 nflog-range=#2x8 nflog-size=#3x4 nflog-threshold=#4
ip6 NFLOG nflog-group=#0 nflog-prefix=#1 nflog-range=#2x8 nflog-size=#3x4 nflog-threshold=#4
ip NFQUEUE queue-num=#0x2 queue-balance=#1x1 queue-bypass#2 queue-cpu-fanout#3r2
ip6 NFQUEUE queue-num=#0x2 queue-balance=#1x1 queue-bypass#2 queue-cpu-fanout#3r2
ip NOTRACK
ip6 NOTRACK
ip RATEEST rateest-name=#0M rateest-interval=#1M rateest-ewmalog=#2M
ip6 RATEEST rateest-name=#0M rateest-interval=#1M rateest-ewmalog=#2M
ip REDIRECT to-ports=#2 random#3
ip6 REDIRECT to-ports=#2 random#3
ip REJECT reject-with=#0
ip6 REJECT reject-with=#0
ip SECMARK selctx=#0M
ip6 SECMARK selctx=#0M
ip SET add-set==#0mi del-set==#1mi exist#2mi timeout=#3mi map-set==#4mi map-mark#5mi
	map-prio#6mi map-queue#7mi
ip6 SET add-set==#0mi del-set==#1mi exist#2mi timeout=#3mi map-set==#4mi map-mark#5mi
	map-prio#6mi map-queue#7mi
ip SNAT to-source=#1M random#3 random-fully#4 persistent#5
ip6 SNAT to-source=#1M random#3 random-fully#4 persistent#5
ip6 SNPT src-pfx=#1M dst-pfx=#2M
ip SYNPROXY sack-perm#0 timestamp#1 wscale=#2 mss=#3 ecn#4
ip6 SYNPROXY sack-perm#0 timestamp#1 wscale=#2 mss=#3 ecn#4
ip TCPMSS set-mss=#0 clamp-mss-to-pmtu#1
ip6 TCPMSS set-mss=#0 clamp-mss-to-pmtu#1
ip TCPOPTSTRIP strip-options=#0
ip6 TCPOPTSTRIP strip-options=#0
ip TEE gateway=#0M oif=#1
ip6 TEE gateway=#0M oif=#1
ip TOS set-tos=#0xf and-tos=#1xf or-tos=#2xf xor-tos=#3xf
ip6 TOS set-tos=#0xf and-tos=#1xf or-tos=#2xf xor-tos=#3xf
ip TPROXY on-port=#0M on-ip=#1 tproxy-mark=#2
ip6 TPROXY on-port=#0M on-ip=#1 tproxy-mark=#2
ip TRACE
ip6 TRACE
ip TTL ttl-set=#0x7 ttl-dec=#2x7 ttl-inc=#1x7
ip ULOG ulog-nlgroup=#0 ulog-prefix=#1 ulog-cprange=#2 ulog-qthreshold=#3
ip addrtype src-type=#0i dst-type=#1i limit-iface-in#2x8 limit-iface-out#3x4
ip6 addrtype src-type=#0i dst-type=#1i limit-iface-in#2x8 limit-iface-out#3x4
ip ah ahspi=#0i
ip6 ah ahspi=#0i ahlen=#1i ahres#2
ip bpf bytecode=#0 object-pinned=#1
ip6 bpf bytecode=#0 object-pinned=#1
ip cgroup path=#1i cgroup=#0i
ip6 cgroup path=#1i cgroup=#0i
ip cluster cluster-total-nodes=#0M cluster-local-node=#1ix4 cluster-local-nodemask=#2ix2
	cluster-hash-seed=#3M
ip6 cluster cluster-total-nodes=#0M cluster-local-node=#1ix4 cluster-local-nodemask=#2ix2
	cluster-hash-seed=#3M
ip comment comment=#0M
ip6 comment comment=#0M
ip connbytes connbytes=#0iM connbytes-dir=#1M connbytes-mode=#2M
ip6 connbytes connbytes=#0iM connbytes-dir=#1M connbytes-mode=#2M
ip connlabel label=#0iM set#1
ip6 connlabel label=#0iM set#1
ip connlimit connlimit-upto=#0ix2 connlimit-above=#1ix1 connlimit-mask=#2 connlimit-saddr#3x10
	connlimit-daddr#4x8
ip6 connlimit connlimit-upto=#0ix2 connlimit-above=#1ix1 connlimit-mask=#2 connlimit-saddr#3x10
	connlimit-daddr#4x8
ip connmark mark=#0iM
ip6 connmark mark=#0iM
ip conntrack ctstate=#0i ctproto=#1i ctorigsrc=#2i ctorigdst=#3i ctreplsrc=#4i ctrepldst=#5i
	ctstatus=#10i ctexpire=#11i ctorigsrcport=#6i ctorigdstport=#7i ctreplsrcport=#8i
	ctrepldstport=#9i ctdir=#12
ip6 conntrack ctstate=#0i ctproto=#1i ctorigsrc=#2i ctorigdst=#3i ctreplsrc=#4i ctrepldst=#5i
	ctstatus=#10i ctexpire=#11i ctorigsrcport=#6i ctorigdstport=#7i ctreplsrcport=#8i
	ctrepldstport=#9i ctdir=#12
ip cpu cpu=#0iM
ip6 cpu cpu=#0iM
ip dccp source-port=#0i sport=#0i destination-port=#1i dport=#1i dccp-types=#2i dccp-option=#3i
ip6 dccp source-port=#0i sport=#0i destination-port=#1i dport=#1i dccp-types=#2i dccp-option=#3i
ip devgroup src-group=#0i dst-group=#1i
ip6 devgroup src-group=#0i dst-group=#1i
ip dscp dscp=#0ix2 dscp-class=#1ix1
ip6 dscp dscp=#0ix2 dscp-class=#1ix1
ip6 dst dst-len=#0i dst-opts=#1
ip ecn ecn-tcp-cwr#0i ecn-tcp-ece#1i ecn-ip-ect=#2i
ip6 ecn ecn-tcp-cwr#0i ecn-tcp-ece#1i ecn-ip-ect=#2i
ip esp espspi=#0i
ip6 esp espspi=#0i
ip6 eui64
ip6 frag fragid=#0i fraglen=#1i fragres#2 fragfirst#3 fragmore#4x20 fraglast#5x10
ip hashlimit hashlimit-upto=#0ix2 hashlimit-above=#1ix1 hashlimit=#0ix2 hashlimit-srcmask=#4
	hashlimit-dstmask=#5 hashlimit-burst=#7 hashlimit-htable-size=#8 hashlimit-htable-max=#9
	hashlimit-htable-gcinterval=#10 hashlimit-htable-expire=#11 hashlimit-mode=#3
	hashlimit-name=#6M hashlimit-rate-match#12 hashlimit-rate-interval=#13
ip6 hashlimit hashlimit-upto=#0ix2 hashlimit-above=#1ix1 hashlimit=#0ix2 hashlimit-srcmask=#4
	hashlimit-dstmask=#5 hashlimit-burst=#7 hashlimit-htable-size=#8 hashlimit-htable-max=#9
	hashlimit-htable-gcinterval=#10 hashlimit-htable-expire=#11 hashlimit-mode=#3
	hashlimit-name=#6M hashlimit-rate-match#12 hashlimit-rate-interval=#13
ip6 hbh hbh-len=#0i hbh-opts=#1
ip helper helper=#0iM
ip6 helper helper=#0iM
ip6 hl hl-lt=#1x7 hl-gt=#2x7 hl-eq=#0ix7 hl=#0x7
ip icmp icmp-type=#0iM
ip6 icmp6 icmpv6-type=#0iM
ip ipcomp ipcompspi=#0i compres#1
ip6 ipcomp ipcompspi=#0i compres#1
ip iprange src-range=#0i dst-range=#1i
ip6 iprange src-range=#0i dst-range=#1i
ip6 ipv6header header=#0iM soft#1
ip ipvs ipvs#0i vproto=#1i vaddr=#2i vport=#3i vdir=#4 vmethod=#5i vportctl=#6i
ip6 ipvs ipvs#0i vproto=#1i vaddr=#2i vport=#3i vdir=#4 vmethod=#5i vportctl=#6i
ip length length=#0iM
ip6 length length=#0iM
ip limit limit=#0 limit-burst=#1
ip6 limit limit=#0 limit-burst=#1
ip mac mac-source=#0iM
ip6 mac mac-source=#0iM
ip mark mark=#0iM
ip6 mark mark=#0iM
ip6 mh mh-type=#0i
ip multiport source-ports=#0ix7 sports=#0ix7 destination-ports=#1ix7 dports=#1ix7 ports=#2ix7
ip6 multiport source-ports=#0ix7 sports=#0ix7 destination-ports=#1ix7 dports=#1ix7 ports=#2ix7
ip nfacct nfacct-name=#0M
ip6 nfacct nfacct-name=#0M
ip osf genre=#0iM ttl=#1 log=#2
ip owner uid-owner=#0i gid-owner=#1i socket-exists#2i suppl-groups#6
ip6 owner uid-owner=#0i gid-owner=#1i socket-exists#2i suppl-groups#6
ip physdev physdev-in=#0i physdev-out=#1i physdev-is-in#2i physdev-is-out#3i
	physdev-is-bridged#4i
ip6 physdev physdev-in=#0i physdev-out=#1i physdev-is-in#2i physdev-is-out#3i
	physdev-is-bridged#4i
ip pkttype pkt-type=#0iM
ip6 pkttype pkt-type=#0iM
ip policy dir=#0 pol=#1 strict#2 reqid=#3mi spi=#4mi tunnel-src=#7mi tunnel-dst=#8mi proto=#5mi
	mode=#6mi next#9mr4
ip6 policy dir=#0 pol=#1 strict#2 reqid=#3mi spi=#4mi tunnel-src=#7mi tunnel-dst=#8mi proto=#5mi
	mode=#6mi next#9mr4
ip quota quota=#0iM
ip6 quota quota=#0iM
ip rateest rateest1=#0mi rateest=#0mi rateest2=#1mi rateest-bps1+#2mi rateest-pps1+#3mi
	rateest-bps2+#4mi rateest-pps2+#5mi rateest-bps+#4mi rateest-pps+#5mi rateest-delta#6mi
	rateest-lt#7mi rateest-gt#8mi rateest-eq#9mi
ip6 rateest rateest1=#0mi rateest=#0mi rateest2=#1mi rateest-bps1+#2mi rateest-pps1+#3mi
	rateest-bps2+#4mi rateest-pps2+#5mi rateest-bps+#4mi rateest-pps+#5mi rateest-delta#6mi
	rateest-lt#7mi rateest-gt#8mi rateest-eq#9mi
ip realm realm=#0iM
ip recent set#0ixf rcheck#1ixf update#2ixf remove#3ixf seconds=#4 reap#5r10 hitcount=#6 rttl#7x9
	name=#8 rsource#9 rdest#10 mask=#11
ip6 recent set#0ixf rcheck#1ixf update#2ixf remove#3ixf seconds=#4 reap#5r10 hitcount=#6
	rttl#7x9 name=#8 rsource#9 rdest#10 mask=#11
ip rpfilter loose#0 validmark#1 accept-local#2 invert#3
ip6 rpfilter loose#0 validmark#1 accept-local#2 invert#3
ip6 rt rt-type=#0i rt-segsleft=#1i rt-len=#2i rt-0-res#3 rt-0-addrs=#4 rt-0-not-strict#5
ip sctp source-port=#0i sport=#0i destination-port=#1i dport=#1i chunk-types==#2i
ip6 sctp source-port=#0i sport=#0i destination-port=#1i dport=#1i chunk-types==#2i
ip set match-set==#0mi set==#1mi return-nomatch#2mi update-counters#3mi packets-eq=#4mi
	packets-lt=#5mi packets-gt=#6mi bytes-eq=#7mi bytes-lt=#8mi bytes-gt=#9mi
	update-subcounters#10mi
ip6 set match-set==#0mi set==#1mi return-nomatch#2mi update-counters#3mi packets-eq=#4mi
	packets-lt=#5mi packets-gt=#6mi bytes-eq=#7mi bytes-lt=#8mi bytes-gt=#9mi
	update-subcounters#10mi
ip socket transparent#0 nowildcard#1 restore-skmark#2
ip6 socket transparent#0 nowildcard#1 restore-skmark#2
ip6 srh srh-next-hdr=#0i srh-hdr-len-eq=#1i srh-hdr-len-gt=#2i srh-hdr-len-lt=#3i
	srh-segs-left-eq=#4i srh-segs-left-gt=#5i srh-segs-left-lt=#6i srh-last-entry-eq=#7i
	srh-last-entry-gt=#8i srh-last-entry-lt=#9i srh-tag=#10i srh-psid=#11i srh-nsid=#12i
	srh-lsid=#13i
ip standard
ip6 standard
ip state state=#0iM
ip6 state state=#0iM
ip statistic mode=#0M probability=#1ixc every=#2ix2r8 packet=#3x2r4
ip6 statistic mode=#0M probability=#1ixc every=#2ix2r8 packet=#3x2r4
ip string from=#0 to=#1 algo=#2M string=#4ix20 hex-string=#5ix10 icase#3
ip6 string from=#0 to=#1 algo=#2M string=#4ix20 hex-string=#5ix10 icase#3
ip tcp source-port=#0i sport=#0i destination-port=#1i dport=#1i syn#2i tcp-flags==#3i
	tcp-option=#4i
ip6 tcp source-port=#0i sport=#0i destination-port=#1i dport=#1i syn#2i tcp-flags==#3i
	tcp-option=#4i
ip tcpmss mss=#0iM
ip6 tcpmss mss=#0iM
ip time datestart=#0 datestop=#1 timestart=#2 timestop=#3 contiguous#4 weekdays=#6i
	monthdays=#5i localtz#7x100 utc#8x280 kerneltz#9x100
ip6 time datestart=#0 datestop=#1 timestart=#2 timestop=#3 contiguous#4 weekdays=#6i
	monthdays=#5i localtz#7x100 utc#8x280 kerneltz#9x100
ip tos tos=#1iM
ip6 tos tos=#1iM
ip ttl ttl-lt=#1x7 ttl-gt=#2x7 ttl-eq=#0ix7 ttl=#0x7
ip u32 u32=#0iM
ip6 u32 u32=#0iM
ip udp source-port=#0i sport=#0i destination-port=#1i dport=#1i
ip6 udp source-port=#0i sport=#0i destination-port=#1i dport=#1i
`

// The ways an option takes its argument, as getopt_long and the
// extension's parse take it.
const (
	argNone     = iota // none
	argOne             // one: after = or the next word, whatever it is
	argOptional        // one only after =
	argTwo             // one, and the next word, which may be no option
	argWord            // none, and the next word if it is no option
)

// extOpt is one long option: an extension's, or do_parse's own with its
// short letter as id.
type extOpt struct {
	name                string
	arg, id             int
	multi, invert, mand bool
	excl, also          uint64
}

// getoptArg is how getopt_long takes the option's argument: 0 none, 1
// required, 2 optional, as has_arg says.
func (o extOpt) getoptArg() int {
	switch o.arg {
	case argOne, argTwo:
		return 1
	case argOptional:
		return 2
	}
	return 0
}

// extOptions are extensionData's options, by "family name".
var extOptions = parseExtOptions(extensionData)

// parseExtOptions reads extensionData.
func parseExtOptions(data string) map[string][]extOpt {
	out := map[string][]extOpt{}
	key := ""
	for _, line := range strings.Split(data, "\n") {
		words := strings.Fields(line)
		switch {
		case len(words) == 0:
			continue
		case !strings.HasPrefix(line, "\t"):
			key, words = words[0]+" "+words[1], words[2:]
			out[key] = []extOpt{}
		}
		for _, w := range words {
			out[key] = append(out[key], parseExtOpt(w))
		}
	}
	return out
}

// parseExtOpt reads one option of extensionData.
func parseExtOpt(w string) extOpt {
	spec, flags, _ := strings.Cut(w, "#")
	var o extOpt
	o.name, o.arg = argOf(spec)
	n := strings.IndexFunc(flags, func(r rune) bool { return r < '0' || r > '9' })
	if n < 0 {
		n = len(flags)
	}
	o.id, _ = strconv.Atoi(flags[:n])
	rest, alsoHex, _ := strings.Cut(flags[n:], "r")
	rest, exclHex, _ := strings.Cut(rest, "x")
	o.excl, _ = strconv.ParseUint(exclHex, 16, 64)
	o.also, _ = strconv.ParseUint(alsoHex, 16, 64)
	o.multi, o.invert, o.mand = strings.Contains(rest, "m"), strings.Contains(rest, "i"), strings.Contains(rest, "M")
	return o
}

// argOf splits an option's name from the mark of how it takes its
// argument.
func argOf(spec string) (string, int) {
	for _, m := range []struct {
		mark string
		arg  int
	}{{"==", argTwo}, {"=", argOne}, {"?", argOptional}, {"+", argWord}} {
		if name, ok := strings.CutSuffix(spec, m.mark); ok {
			return name, m.arg
		}
	}
	return spec, argNone
}
