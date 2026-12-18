"""Records what nft and iptables-restore make of each oracle case.

Run from internal/ext/firewall, as an unprivileged user on a Linux host with
nft, iptables-restore and ip6tables-restore and user namespaces:

    python3 -I testdata/oracle/run.py

Each case is loaded into a network namespace of its own (unshare -rn), so the
host's firewall is never read or changed. A case that loads is listed back:
nft -j list ruleset for an nftables case, with what nft -f itself prints
(reset rules, describe) dropped, iptables-save or ip6tables-save for
a restore case, its comment lines dropped since they hold the time. A restore
case is first passed to iptables-restore --test, whose verdict is recorded
too. A tree case is several files under etc, each led by "#---- file " and
its path: they are written to a directory whose etc is bind-mounted over
/etc in a mount namespace of its own (unshare -rnm), with the host's
protocols, services and the files the loader and resolver read copied into
it, and nft -f /etc/nftables.conf is run from an empty working directory.
The results go to nft-results.jsonl, restore-results.jsonl and
tree-results.jsonl, a line a case: {"case": n, "loaded": bool, "listing":
text or null, "error": stderr's lines joined, cut at 300 characters, and for
restore "tested": bool}.
"""

import json
import os
import shutil
import subprocess
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
SEP = "#---- case end\n"
FILE_SEP = "#---- file "
COPIED = ("protocols", "services", "hosts", "nsswitch.conf", "host.conf", "gai.conf", "ld.so.cache", "ld.so.conf")
TMP = tempfile.mkdtemp(prefix="fw-oracle-")


def cases(name):
    with open(os.path.join(HERE, name), encoding="utf-8", newline="") as f:
        parts = f.read().split(SEP)
    return parts[:-1]


def run(script, path, flags="-rn"):
    p = subprocess.run(["unshare", flags, "sh", "-c", script, "sh", path],
                       capture_output=True, text=True, timeout=60)
    return p.returncode, p.stdout, p.stderr


def first_error(stderr):
    lines = [l.strip() for l in stderr.splitlines() if l.strip()]
    return " | ".join(lines).replace(TMP, "")[:300]


def nft(text, path):
    code, out, err = run('/usr/sbin/nft -f "$1" >/dev/null && /usr/sbin/nft -j list ruleset', path)
    if code != 0:
        return {"loaded": False, "listing": None, "error": first_error(err)}
    return {"loaded": True, "listing": out.strip(), "error": ""}


def restore(text, path):
    tool = "ip6tables" if text.startswith("# ip6tables\n") else "iptables"
    tested, _, _ = run('/usr/sbin/%s-restore --test "$1"' % tool, path)
    code, out, err = run('/usr/sbin/%s-restore "$1" && /usr/sbin/%s-save' % (tool, tool), path)
    if code != 0:
        return {"loaded": False, "listing": None, "error": first_error(err), "tested": tested == 0}
    kept = [l for l in out.splitlines() if not l.startswith("#")]
    return {"loaded": True, "listing": "\n".join(kept) + "\n", "error": "", "tested": tested == 0}


def tree(text, path):
    root = path + "-tree"
    os.makedirs(os.path.join(root, "work"))
    os.makedirs(os.path.join(root, "etc"))
    try:
        for name in COPIED:
            if os.path.exists("/etc/" + name):
                shutil.copy("/etc/" + name, os.path.join(root, "etc", name))
        for part in text.split(FILE_SEP)[1:]:
            name, data = part.split("\n", 1)
            dest = os.path.join(root, name)
            os.makedirs(os.path.dirname(dest), exist_ok=True)
            with open(dest, "w", encoding="utf-8", newline="") as f:
                f.write(data)
        code, out, err = run('mount --bind "$1/etc" /etc && cd "$1/work" && /usr/sbin/nft -f /etc/nftables.conf >/dev/null && /usr/sbin/nft -j list ruleset',
                             root, flags="-rnm")
    finally:
        shutil.rmtree(root)
    if code != 0:
        return {"loaded": False, "listing": None, "error": first_error(err)}
    return {"loaded": True, "listing": out.strip(), "error": ""}


def main():
    path = os.path.join(TMP, "case")
    try:
        for name, fn in (("nft", nft), ("restore", restore), ("tree", tree)):
            out = []
            for i, text in enumerate(cases(name + "-cases.txt")):
                with open(path, "w", encoding="utf-8", newline="") as f:
                    f.write(text)
                r = fn(text, path)
                r = {"case": i, **r}
                out.append(json.dumps(r, sort_keys=True))
            with open(os.path.join(HERE, name + "-results.jsonl"), "w", encoding="utf-8") as f:
                f.write("\n".join(out) + "\n")
    finally:
        os.remove(path)
        os.rmdir(TMP)


if __name__ == "__main__":
    main()
