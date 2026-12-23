#!/usr/bin/env python3
"""Write testdata/lua-oracle.txtar: a sample of the lua-nginx-module oracle's
configs with what nginx made of each.

usage: sample.py OUT CORPUS.txtar RESULTS.txtar.gz [PER]

CORPUS.txtar holds corpus/ and min/, each with cNNNNN.conf and kinds.txt
(gen.py, genmin.py). RESULTS.txtar.gz holds nginx/cNNNNN.out and
min-nginx/cNNNNN.out, what the instrumented nginx -t printed
(build-and-run.sh). A kind named in ALL, and the configs in CUT, are kept; of
the rest, the PER (default 2) configs of each family and outcome that compress
shortest. Configs where nginx stopped on a rule errata does not check, and CRLF
ones, are left out.
"""
import gzip, hashlib, zlib, os, re, sys, collections

NAME = re.compile(r"^-- ((?:corpus|min|nginx|min-nginx)/[\w.]+) --$", re.M)

def members(text):
    out, parts = {}, NAME.split(text)
    for i in range(1, len(parts), 2):
        out[parts[i]] = parts[i + 1][1:]
    return out

ALL = {"x-only-2047", "dq-2047", "three-passes-2047", "x-only-2048", "dq-2048",
       "three-passes-2048", "x-only-2049", "dq-2049", "three-passes-2049"}
CUT = {"c12649", "c12653", "c12657", "c12661"}  # the configs the module truncated
PER = 2
ERR = re.compile(r"\[(?:emerg|error)\] (?:\d+#\d+: )?(.*?) in /work/corpus/c\d+\.conf:(\d+)$", re.S | re.M)
SYNTAX = re.compile(r"^(unexpected |too long |Lua code block missing )")
MARK = re.compile(r"^-- .* --$", re.M)

def encode(text):
    """A unit of 1 to 64 bytes repeated to 24 bytes or more becomes
    @{count:size:unit}, size the length of the unit as written, which is
    itself encoded."""
    out, i = [], 0
    while i < len(text):
        best = None
        for size in range(1, 65):
            if i + 2 * size > len(text) or text[i + size] != text[i]:
                continue
            unit = text[i:i + size]
            if text[i + size:i + 2 * size] != unit:
                continue
            n = 2
            while text[i + n * size:i + (n + 1) * size] == unit:
                n += 1
            gain = n * size - size - len("@{%d:%d:}" % (n, size))
            if n * size >= 24 and gain > 0 and (best is None or gain > best[0]):
                best = (gain, unit, n)
        if best:
            _, unit, n = best
            inner = encode(unit)
            out.append("@{%d:%d:%s}" % (n, len(inner), inner))
            i += n * len(unit)
        else:
            out.append(text[i])
            i += 1
    return "".join(out)

def decode(text):
    out, i = [], 0
    while i < len(text):
        if text.startswith("@{", i):
            j = text.index(":", i)
            k = text.index(":", j + 1)
            n, size = int(text[i + 2:j]), int(text[j + 1:k])
            out.append(decode(text[k + 1:k + 1 + size]) * n)
            assert text[k + 1 + size] == "}"
            i = k + 2 + size
        else:
            out.append(text[i])
            i += 1
    return "".join(out)

def nginx(text):
    blocks, skipped, err = [], 0, None
    for line in text.splitlines():
        if line.startswith("ORACLE-SKIP "):
            skipped += int(line.split()[2])
        elif line.startswith("ORACLE-BLOCK "):
            _, ln, sk, hx = (line.split(" ") + [""])[:4]
            blocks.append((int(ln), int(sk), bytes.fromhex(hx)))
        elif ("[emerg]" in line or "[error]" in line) and err is None:
            m = ERR.search(text, text.index(line))
            err = (int(m.group(2)), m.group(1), skipped)
    ok = text.rstrip().endswith("EXIT 0")
    return ok, blocks, err

def outcome(ok, blocks, err, text):
    if ok:
        cut = "nomatch-skip" if "ORACLE-SKIP" in text else "plain"
        return "ok-" + cut
    if "ORACLE-TOOLONG nomatch" in text:
        return "toolong-nomatch"
    return err[1].split(",")[0][:40]

def main():
    out, corpus_path, results_path = sys.argv[1:4]
    per = int(sys.argv[4]) if len(sys.argv) > 4 else PER
    corpus = members(open(corpus_path, newline="").read())
    results = members(gzip.open(results_path, "rt", newline="").read())
    picked, groups = [], collections.defaultdict(list)
    for dir, ngx in (("corpus", "nginx"), ("min", "min-nginx")):
        kinds = dict(l.split(None, 1) for l in corpus[dir + "/kinds.txt"].splitlines())
        for name, kind in sorted(kinds.items()):
            conf = corpus["%s/%s.conf" % (dir, name)]
            res = results["%s/%s.out" % (ngx, name)]
            ok, blocks, err = nginx(res)
            if kind == "crlf" or (not ok and not SYNTAX.match(err[1])):
                continue
            assert conf.endswith("\n") and "@{" not in conf, name
            case = (kind, name, conf, ok, blocks, err)
            if kind in ALL or (dir == "corpus" and name in CUT):
                picked.append(case)
            else:
                groups[(kind, outcome(ok, blocks, err, res))].append(case)
    for key in sorted(groups):
        picked += sorted(groups[key], key=lambda c: (len(zlib.compress(c[2].encode())), c[1]))[:per]
    lines = ["lua-nginx-module v0.10.31 answers for errata's Lua block reader: see nginxlua_oracle_test.go.\n"]
    seen = set()
    for kind, name, conf, ok, blocks, err in picked:
        enc = encode(conf)
        assert decode(enc) == conf and not MARK.search(enc), name
        name = ("min" + name[1:]) if kind in ALL else name
        assert name not in seen
        seen.add(name)
        want = ["kind " + kind]
        prev = 0
        for ln, sk, data in blocks:
            want.append("block %d %d %d %s" % (ln + prev, ln, len(data), hashlib.sha256(data).hexdigest()[:16]))
            prev = sk
        if ok:
            want.append("ok")
        else:
            nl, msg, nsk = err
            want.append("error %d %d %d %s" % (nl, nsk, prev, msg))
        lines.append("-- %s.conf --\n%s" % (name, enc))
        lines.append("-- %s.want --\n%s\n" % (name, "\n".join(want)))
    open(out, "w").write("".join(lines))
    print(len(picked), "cases,", os.path.getsize(out), "bytes")

main()
