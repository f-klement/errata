"""Records what GNU gettext's msgfmt makes of each PO file named on the command line.

Run by TestRegenerateOracleCorpus (oracle_test.go) with python3 -I, where msgfmt
PIN is installed. For each file it prints one line of JSON:

  {"refused": msgfmt's first message, the file's path cut from it}
      when msgfmt without --use-fuzzy exits with an error, or the same after
      "with --use-fuzzy: " when only msgfmt --use-fuzzy does; or
  {"entries": [["stats", translated, fuzzy, untranslated], entry, ...]}
      where the stats are the counts msgfmt --statistics prints, and each entry is a
      message of the MO file msgfmt --use-fuzzy writes:
      ["fuzzy" or "", "-" or "c:" and the msgctxt, msgid, "-" or msgid_plural, msgstr forms...],
      every string as the hex of its bytes. A message the MO file msgfmt writes without
      --use-fuzzy leaves out is fuzzy.
"""

import json
import os
import re
import struct
import subprocess
import sys
import tempfile

PIN = "0.23.1"


def check_version():
    out = subprocess.run(["msgfmt", "--version"], capture_output=True, text=True, check=True).stdout
    first = out.splitlines()[0]
    if not first.endswith(" " + PIN):
        sys.exit("msgfmt is " + first + ", and the corpus pins " + PIN)


def mo_entries(path):
    # msgfmt writes no MO file when it has no message to write.
    if not os.path.exists(path):
        return {}
    with open(path, "rb") as f:
        data = f.read()
    magic = struct.unpack("<I", data[:4])[0]
    order = "<" if magic == 0x950412DE else ">"
    _, _, n, originals, translations = struct.unpack(order + "5I", data[:20])
    out = {}
    for i in range(n):
        length, at = struct.unpack(order + "2I", data[originals + 8 * i:originals + 8 * i + 8])
        tlength, tat = struct.unpack(order + "2I", data[translations + 8 * i:translations + 8 * i + 8])
        out[data[at:at + length]] = data[tat:tat + tlength]
    return out


def entry(key, value, fuzzy):
    ctx = "-"
    if b"\x04" in key:
        c, key = key.split(b"\x04", 1)
        ctx = "c:" + c.hex()
    plural = "-"
    if b"\x00" in key:
        key, p = key.split(b"\x00", 1)
        plural = p.hex()
    forms = value.split(b"\x00") if plural != "-" else [value]
    return ["fuzzy" if fuzzy else "", ctx, key.hex(), plural] + [f.hex() for f in forms]


def count(pattern, text):
    m = re.search(r"(\d+) " + pattern, text)
    return m.group(1) if m else "0"


def first_error(err, path):
    lines = [line for line in err.splitlines() if "warning:" not in line and not line.startswith(" ")]
    first = lines[0] if lines else err.strip()
    return first.replace(path, "f")


def record(path, tmp):
    plain = os.path.join(tmp, "plain.mo")
    fuzzy = os.path.join(tmp, "fuzzy.mo")
    for p in (plain, fuzzy):
        if os.path.exists(p):
            os.remove(p)
    run = subprocess.run(["msgfmt", "--statistics", "-o", plain, path], capture_output=True)
    err = run.stderr.decode("utf-8", "backslashreplace")
    if run.returncode != 0:
        return {"refused": first_error(err, path)}
    with_fuzzy = subprocess.run(["msgfmt", "--use-fuzzy", "-o", fuzzy, path], capture_output=True)
    if with_fuzzy.returncode != 0:
        return {"refused": "with --use-fuzzy: " + first_error(with_fuzzy.stderr.decode("utf-8", "backslashreplace"), path)}
    kept = mo_entries(plain)
    entries = [["stats", count("translated message", err), count("fuzzy translation", err), count("untranslated message", err)]]
    for key, value in sorted(mo_entries(fuzzy).items()):
        entries.append(entry(key, value, key not in kept))
    return {"entries": entries}


def main():
    check_version()
    with tempfile.TemporaryDirectory() as tmp:
        for path in sys.argv[1:]:
            print(json.dumps(record(path, tmp)))


main()
