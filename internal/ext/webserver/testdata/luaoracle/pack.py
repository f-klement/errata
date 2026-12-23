#!/usr/bin/env python3
"""Pack the oracle's configs and nginx's answers into the two files sample.py
reads.

usage: pack.py DIR

DIR holds corpus/ and min/, as gen.py and genmin.py wrote them, and nginx.log
and min-nginx.log, what build-and-run.sh printed on stdout for each of them.
Writes DIR/corpus.txtar with the members corpus/ and min/, and
DIR/results.txtar.gz with nginx/cNNNNN.out and min-nginx/cNNNNN.out, the
results/ of each run.
"""
import base64, gzip, io, os, sys, tarfile

def configs(dir, prefix):
    for name in sorted(os.listdir(dir)):
        text = open(os.path.join(dir, name), newline="").read()
        assert text.endswith("\n"), name
        yield prefix + "/" + name, text

def results(log, prefix):
    lines = open(log).read().split("\n")
    data = base64.b64decode(lines[lines.index("==BEGIN-RESULTS==") + 1])
    out = []
    # read as a stream, in the tarball's order: a seek back would decompress
    # it again from the start
    with tarfile.open(fileobj=io.BytesIO(data), mode="r|gz") as tar:
        for m in tar:
            if not m.isfile():
                continue
            text = tar.extractfile(m).read().decode()
            assert m.name.startswith("results/") and text.endswith("\n"), m.name
            out.append((prefix + "/" + m.name[len("results/"):], text))
    return sorted(out)

def txtar(members):
    return "".join("-- %s --\n%s" % member for member in members)

def main():
    dir = sys.argv[1]
    corpus = list(configs(os.path.join(dir, "corpus"), "corpus"))
    corpus += configs(os.path.join(dir, "min"), "min")
    out = list(results(os.path.join(dir, "nginx.log"), "nginx"))
    out += results(os.path.join(dir, "min-nginx.log"), "min-nginx")
    with open(os.path.join(dir, "corpus.txtar"), "w", newline="") as f:
        f.write(txtar(corpus))
    with gzip.open(os.path.join(dir, "results.txtar.gz"), "wt", newline="") as f:
        f.write(txtar(out))
    print(len(corpus), "configs,", len(out), "results")

main()
