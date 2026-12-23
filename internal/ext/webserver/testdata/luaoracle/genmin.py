#!/usr/bin/env python3
"""Minimal configs for the divergence: a token read that starts with exactly
half of nginx's buffer left and passes two buffers without a token."""
import os, sys
out = sys.argv[1]; os.makedirs(out, exist_ok=True)
head = "events {}\nhttp {\nserver {\nlocation / {\n"
d = "content_by_lua_block {"
cases = []
for brace_end in (2047, 2048, 2049):
    pad = brace_end - len(head) - len(d) - 1
    pre = head + "#" + "p" * (pad - 1) + "\n" + d
    assert len(pre) == brace_end
    cases.append(("x-only-%d" % brace_end, pre + "x" * 4200 + " }\n}\n}\n}\n"))
    cases.append(("dq-%d" % brace_end, pre + '"' + "y" * 4200 + '" }\n}\n}\n}\n'))
    cases.append(("three-passes-%d" % brace_end, pre + "x" * 6300 + " }\n}\n}\n}\n"))
kinds = []
for i, (k, t) in enumerate(cases):
    open(os.path.join(out, "c%05d.conf" % i), "w").write(t)
    kinds.append("c%05d %s" % (i, k))
open(os.path.join(out, "kinds.txt"), "w").write("\n".join(kinds) + "\n")
print(len(cases))
