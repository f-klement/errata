#!/usr/bin/env python3
"""Generate nginx configs holding *_by_lua_block bodies; write them to a dir."""
import os, random, sys

out = sys.argv[1]
os.makedirs(out, exist_ok=True)
configs = []

HEAD = "events {}\nhttp {\n"

def conf(body, pad=0, second=True, tail_lua=" ngx.say(1) "):
    padding = ""
    if pad:
        # short comment lines, then one adjustable line, so the main lexer
        # never meets a long token
        full, rest = divmod(pad, 64)
        padding = ("#" + "p" * 62 + "\n") * full
        if rest:
            padding += "#" + "q" * (rest - 1) + "\n" if rest >= 2 else "\n"
    s = HEAD + padding + "server {\nlisten 127.0.0.1:8080;\nlocation /a {\ncontent_by_lua_block {" + body + "}\n}\n"
    if second:
        s += "location /z {\ncontent_by_lua_block {" + tail_lua + "}\n}\n"
    s += "}\n}\n"
    return s

def add(kind, text):
    configs.append((kind, text))

# A: hand cases
hand = [
    ' ngx.say("}") ', " ngx.say('}') ", ' ngx.say("\\"}") ', ' x = "\\\\" y = "}" ',
    " ngx.say('\\'}', \"'\") ", "\n -- }\n", "\n --[[\n } ]]\n", "\n --[==[\n ]] } ]==]\n",
    " local s = [[\n}\n]] ", " local s = [=[ ]] } ]=] ", " local s = [[]] .. '}' ",
    " local t = { a = { } } ", ' local s = "--[[" ', "\n ---[[ }\n", " local s = '[[' ",
    # unclosed and odd forms
    ' "abc ', " 'abc ", ' "a\\\n}" ', " 'a\\\n}' ", ' "a\nb" } ', " 'a\nb' } ",
    " [[ ", " [=[ ]] ", " [==[ ]=] ]==] ", " [===[ } ]===] ", " [===[ } ]==] ]===] ",
    " --[[ ", " --[=[ ]] ", " --[==[ } ]==] ", " --[===[\n}\n]===] ",
    " --[=x } \n", " --[ } \n", " --[=[ } \n", " [= } ", " [ [ } ", " ] ] } ", " ]] } ", " ]=] } ",
    " -- \"\n", " -- '\n", " - - } ", " -} ", " --}\n", " --", " --\n",
    " \"\\\" ", " '\\' ", ' "\\\\" ', " '\\\\' ", ' "\\x" } ', ' "\\{" ',
    " { ", " } } ", " {{}} ", " {}{}{} ", "", " ", "\n", "\n\n\n",
    " [[ { ]] ", " --[[ { ]] ", " ' { ' ", ' " { " ', " -- {\n",
    " a = [==[\n]=]\n]==] b = '}' ", " [[]] [[]] ", " [=[]=] } ", " --[[]] } ",
    " ---[==[ } \n", " --[==[ ]==] -- }\n", " x --[==\n[ } \n",
    ' "--" ', " '--' ", ' "]]" ', " '[=[' ", ' "\\"" ', " '\\'' ",
    " [[\\]] ", " [=[\\]=] ", " \"\\\n\" ", " --[[\\]] ",
    " #{ ", " ;} ", " ${ ", " \\{ ",
]
for i, b in enumerate(hand):
    add("hand", conf(b))
    add("hand-pad", conf(b, pad=4096 - 140 + (i % 50)))

# B: random fragment sequences
frags = ["{", "}", '"', "'", "\\", "[", "]", "=", "-", "--", "\n", "x", " ", "[[", "]]",
         "--[[", "[=[", "]=]", "[==[", "]==]", "[===[", "]===]", '"}"', "'{'", "--[==[",
         "\\\"", "\\'", "\\\\", "-- }\n", "#", ";", "$"]
rnd = random.Random(400)
for i in range(2000):
    n = rnd.randint(1, 14)
    body = "".join(rnd.choice(frags) for _ in range(n))
    if rnd.random() < 0.5:
        body += " " * rnd.randint(0, 2) + "}" * rnd.randint(0, 2)
    pad = 0
    r = rnd.random()
    if r < 0.3:
        pad = rnd.randint(1, 5000)
    elif r < 0.5:
        pad = rnd.choice([2048, 4096, 6144]) + rnd.randint(-120, 30)
    add("random", conf(body, pad=pad))

# C: buffer sweeps. The body starts at len(prefix); sweep the padding so a
# token in the body lands on each side of the half and the end of the buffer.
def probes():
    yield "long-str-after-stretch", lambda k: " " + "x" * k + " [==[ } ]==] "
    yield "long-cmt-after-stretch", lambda k: " " + "x" * k + " --[[ } ]] "
    yield "dq-after-stretch", lambda k: " " + "x" * k + ' "}" '
    yield "sq-after-stretch", lambda k: " " + "x" * k + " '}' "
    yield "line-cmt-after-stretch", lambda k: " " + "x" * k + " -- }\n "
    yield "brace-after-stretch", lambda k: " " + "x" * k + " { } "
    yield "long-str-2500", lambda k: " " + "x" * k + "[[" + "y" * 2500 + "]] "
    yield "long-cmt-2500", lambda k: " " + "x" * k + "--[=[" + "y" * 2500 + "]=] "
    yield "lines-no-token", lambda k: " {" + ("x" * 9 + "\n") * (k // 10) + "x" * (k % 10) + " } "
    yield "lines-no-token-tail", lambda k: " -- a\n" + ("x" * 9 + "\n") * (k // 10) + "x" * (k % 10) + "\n"

base = len(conf("", pad=0).split("content_by_lua_block {")[0]) + len("content_by_lua_block {")
for name, mk in probes():
    for k in [10, 1000, 1990, 2030, 2040, 2045, 2046, 2047, 2048, 2049, 2050, 2060, 2100,
              3000, 4000, 4050, 4080, 4090, 4093, 4094, 4095, 4096, 4097, 4100, 5000, 6200, 8300]:
        for pad in [0, 1, 2, 3, 7, 64, 1000, 2000, 2040, 2047, 2048, 3900, 4000, 4050, 4090, 4095, 4096]:
            add("sweep-" + name, conf(mk(k), pad=pad))

# D: fine boundary sweep: a token at every offset across both edges
for name, tok in [("lb", "[[}]]"), ("lc", "--[[}]]"), ("dq", '"}"'), ("lcm", "--}\n"), ("br", "{}"),
                  ("lb3", "[===[}]===]")]:
    for target in list(range(2030, 2070)) + list(range(4070, 4110)) + list(range(6130, 6160)) + list(range(8180, 8200)):
        k = target - base - 1
        if k < 0:
            continue
        add("edge-" + name, conf(" " + "x" * k + tok + " ", pad=0))

# E: a whole buffer with no token after a token (the seat's line counting departure),
# then a later error, so the line nginx reports is visible
for k in [2050, 3000, 4000, 4094, 4095, 4096, 4097, 6000, 9000]:
    stretch = ("x" * 19 + "\n") * (k // 20) + "x" * (k % 20)
    add("notoken", conf(" -- a\n" + stretch + "\n ", pad=0))
    add("notoken-eof", HEAD + "server {\nlocation /a {\ncontent_by_lua_block { -- a\n" + stretch + "\n")
    add("notoken-later-err", conf(" -- a\n" + stretch + " ", pad=0, tail_lua=" [[ "))
    add("notoken-later-eof", conf(" -- a\n" + stretch + " ", pad=0, tail_lua=" { "))
    add("notoken-later-main-err", conf(" -- a\n" + stretch + " ", pad=0) + "}\n")
    for lead in ['"', "'", "[[", "--[[", "--", "[=", "-"]:
        add("notoken-straddle", conf(" -- a\n" + lead + stretch + " ", pad=0))
        add("notoken-straddle-close", conf(" -- a\n" + lead + stretch + lead.replace("[", "]").replace("--", "") + "}\n ", pad=0))

# F: random bodies placed across the buffer's half and end
rnd = random.Random(4001)
for i in range(4000):
    n = rnd.randint(1, 40)
    body = "".join(rnd.choice(frags) for _ in range(n))
    if rnd.random() < 0.6:
        body += " " + "}" * rnd.randint(0, 2)
    lead = rnd.choice([2048, 4096, 6144, 8192]) - base - rnd.randint(0, 60)
    filler = rnd.choice(["x", " ", "\n", "x\n", "-- c\n", "a=1 "])
    stretch = (filler * (lead // len(filler) + 1))[:max(lead, 0)]
    add("random-edge", conf(" " + stretch + body, pad=0))

# H: the refill rule at a token read's start. The read starts where the last
# token ended, so a line comment ends at file offset X, and a long bracket (or
# string) of length L follows at once: whether it must close within the
# buffer depends on how much of the buffer is left at X.
for X in list(range(2036, 2062)) + list(range(4084, 4100)) + list(range(6136, 6152)):
    for L in [100, 2000, 2040, 2046, 2047, 2048, 2049, 2050, 2056, 2100, 3000, 4000, 4090, 4094, 4095, 4096, 4097]:
        for opener, closer in [("[[", "]]"), ("--[=[", "]=]"), ('"', '"'), ("[===[", "]===]")]:
            fill = X - base - len("--\n")
            if fill < 0:
                continue
            inner = L - len(opener) - len(closer)
            if inner < 0:
                continue
            body = "--" + "c" * fill + "\n" + opener + "y" * inner + closer + " "
            add("half-" + opener, conf(body, pad=0))

# G: CRLF and tabs
for b in [" -- }\r\n x = 1\r\n", " [[\r\n}\r\n]] ", "\t'}'\t", " --[[\r\n}]] \r\n"]:
    add("crlf", conf(b))
    add("crlf", conf(b, pad=4050))

for i, (kind, text) in enumerate(configs):
    with open(os.path.join(out, "c%05d.conf" % i), "w") as f:
        f.write(text)
with open(os.path.join(out, "kinds.txt"), "w") as f:
    for i, (kind, _) in enumerate(configs):
        f.write("c%05d %s\n" % (i, kind))
print(len(configs))
