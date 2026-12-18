"""Writes the long options of each iptables 1.8.11 extension, by family.

    python3 -I extopts.py <iptables-1.8.11/extensions>

For each extension registered for IPv4 or IPv6 (or both), the highest
revision's option table, as the getopt_long table xtables_options_xfrm or
xtables_merge_options builds from it, one line per family and extension:

    <family> <name> <option> <option> ...

Each option is its name, how it takes its argument (nothing: none, "=":
one, "?": only after =, "==": one and the word after it, "+": none and a
word after it that is no option), "#" and its id, then its flags: "m"
when it may be given twice, "i" when it may be inverted, "M" when it must
be given, and "x" and "r" with the ids, in hex bits, it excludes and it
also requires (xtables_option_parse and xtables_options_fcheck).
"""

import os
import re
import sys

# Options whose parse takes the word after their argument (argv[optind]).
TWO = {("tcp", "tcp-flags"), ("sctp", "chunk-types"), ("set", "match-set"), ("set", "set"),
       ("SET", "add-set"), ("SET", "del-set"), ("SET", "map-set")}
OPTWORD = {("rateest", n) for n in ("rateest-bps1", "rateest-pps1", "rateest-bps2",
                                    "rateest-pps2", "rateest-bps", "rateest-pps")}
# Old style parses that refuse a second of each option themselves.
ONCE = {"libxt_tcp.c", "libxt_sctp.c"}

ARRAY = re.compile(r"static\s+(?:const\s+)?struct\s+(xt_option_entry|option)\s+(\w+)\[\]\s*=\s*\{(.*?)\n\};", re.S)
ENTRY = re.compile(r"\{([^{}]*?\.name\s*=\s*\"[^\"]+\"[^{}]*?)\}", re.S)
OLDPOS = re.compile(r"\{\s*\"([^\"]+)\"\s*,\s*(\w+)\s*,\s*\w+\s*,\s*([^}]+?)\s*\}")
ENUM = re.compile(r"enum\s*\w*\s*\{(.*?)\}", re.S)
FAMILIES = {"NFPROTO_IPV4": ["ip"], "NFPROTO_IPV6": ["ip6"], "NFPROTO_UNSPEC": ["ip", "ip6"],
            "PF_INET": ["ip"], "PF_INET6": ["ip6"], "PF_UNSPEC": ["ip", "ip6"],
            "AF_INET": ["ip"], "AF_INET6": ["ip6"], "AF_UNSPEC": ["ip", "ip6"]}
HASARG = {"true": 1, "1": 1, "required_argument": 1, "false": 0, "0": 0, "no_argument": 0,
          "optional_argument": 2, "2": 2}


def field(text, name):
    m = re.search(r"\." + name + r"\s*=\s*([^,}]+)", text)
    return m.group(1).strip() if m else None


def symbols(src):
    """The values of the file's enum members and #defines of numbers."""
    env = {}

    def value(expr):
        expr = " ".join(re.sub(r"/\*.*?\*/", "", expr).split())
        return int(eval(expr, {"__builtins__": {}}, env))  # noqa: S307 (the file's own constants)

    for body in ENUM.findall(src):
        n = -1
        for member in re.sub(r"/\*.*?\*/|//[^\n]*", "", body, flags=re.S).split(","):
            member = member.strip()
            if not member:
                continue
            name, _, expr = member.partition("=")
            try:
                n = value(expr) if expr else n + 1
            except Exception:
                break
            env[name.strip()] = n
    for name, expr in re.findall(r"#define\s+(\w+)\s+\(?([0-9A-Z_ |<()x]+)\)?\s*\n", src):
        try:
            env[name] = value(expr)
        except Exception:
            pass
    return env, value


def mask(expr, value):
    if not expr:
        return 0
    try:
        return value(expr)
    except Exception:
        sys.exit("cannot read the mask %r in %s" % (expr, FILE))


def x6_option(e, value):
    flags = field(e, "flags") or ""
    letters = ""
    if "XTOPT_MULTI" in flags:
        letters += "m"
    if "XTOPT_INVERT" in flags:
        letters += "i"
    if "XTOPT_MAND" in flags:
        letters += "M"
    ident = value(field(e, "id"))
    arg = 0 if (field(e, "type") or "XTTYPE_NONE") == "XTTYPE_NONE" else 1
    return arg, ident, letters, mask(field(e, "excl"), value), mask(field(e, "also"), value)


def arrays(src):
    env, value = symbols(src)
    out = {}
    for kind, name, body in ARRAY.findall(src):
        opts, vals = [], {}
        entries = [(field(e, "name").strip('"'), e) for e in ENTRY.findall(body)]
        if kind == "option" and not entries:
            entries = [(n, (h, v)) for n, h, v in OLDPOS.findall(body)]
        for n, e in entries:
            if kind == "xt_option_entry":
                opts.append((n,) + x6_option(e, value))
                continue
            h, v = (field(e, "has_arg") or "0", field(e, "val")) if isinstance(e, str) else e
            ident = vals.setdefault(v.strip(), len(vals))
            letters = "i" if FILE in ONCE else "mi"
            opts.append((n, HASARG[h.strip()], ident, letters, 0, 0))
        out[name] = opts
    return out


def registrations(src):
    for m in re.finditer(r"\{([^{}]*?\.family\s*=[^{}]*?)\}", src, re.S):
        b = m.group(1)
        name = field(b, "name")
        if name is None:
            continue
        if not name.startswith('"'):
            d = re.search(r"#define\s+" + name + r"\s+(\"[^\"]+\")", src)
            if d is None:
                continue
            name = d.group(1)
        yield (name.strip('"'), field(b, "family"), int(field(b, "revision") or "0"),
               field(b, "x6_options") or field(b, "extra_opts"))


def word(ext, o):
    n, arg, ident, letters, excl, also = o
    mark = {0: "", 1: "=", 2: "?"}[arg]
    if (ext, n) in TWO:
        mark = "=="
    if (ext, n) in OPTWORD:
        mark = "+"
    w = "%s%s#%d%s" % (n, mark, ident, letters)
    if excl:
        w += "x%x" % excl
    if also:
        w += "r%x" % also
    return w


FILE = ""


def main():
    global FILE
    root = sys.argv[1]
    best = {}
    for f in sorted(os.listdir(root)):
        if not f.endswith(".c") or not re.match(r"lib(xt|ipt|ip6t)_", f):
            continue
        FILE = f
        src = open(os.path.join(root, f), encoding="utf-8", errors="replace").read()
        arr = arrays(src)
        for name, fam, rev, opts in registrations(src):
            for fa in FAMILIES.get(fam, []):
                if (fa, name) not in best or best[(fa, name)][0] <= rev:
                    best[(fa, name)] = (rev, arr.get(opts, []) if opts else [])
    for fa, n in sorted(best, key=lambda k: (k[1], k[0])):
        print("%s %s %s" % (fa, n, " ".join(word(n, o) for o in best[(fa, n)][1])))


if __name__ == "__main__":
    main()
