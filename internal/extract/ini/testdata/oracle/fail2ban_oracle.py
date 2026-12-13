"""Prints, for each file named, one line of JSON: the value fail2ban's own
reader resolves for every key of every section of the jail configuration
the file holds, or the read's refusal.

Each file holds the configuration's files as name, NUL, body, NUL, in
turn. They are written to a directory, which fail2ban's ConfigReader reads
as "jail" (jail.conf, jail.d/*.conf, jail.local, jail.d/*.local and their
[INCLUDES]). Before it resolves a value, it adds fail2ban_version and
fail2ban_confpath to [DEFAULT] as JailReader.getOptions does, each a mark
that makes the value not literal. [DEFAULT] is resolved as a section of
that mark's name, so %(__name__)s in it is marked too. A name no file sets
is "\\x01notliteral", and a value configparser refuses "\\x01refused:" and
the error's type. TestRegenerateFail2banCorpus runs it; see oracle_test.go.
"""
import configparser
import json
import os
import sys
import tempfile
from collections import ChainMap

from fail2ban.client.configreader import ConfigReader

MARK = "\x01runtime"
NOT_LITERAL = "\x01notliteral"
RUNTIME = ("fail2ban_version", "fail2ban_confpath")


def resolve(cfg, section, key):
    try:
        if section == "DEFAULT":
            raw = cfg._defaults[key]
            value = cfg._interpolation.before_get(
                cfg, MARK, key, raw, ChainMap({}, {}, cfg._defaults))
        else:
            value = cfg.get(section, key)
    except configparser.InterpolationMissingOptionError:
        return NOT_LITERAL
    except configparser.Error as e:
        return "\x01refused:" + type(e).__name__
    return NOT_LITERAL if MARK in value else value


def read(path):
    with open(path, encoding="utf-8", newline="") as f:
        parts = f.read().split("\x00")
    with tempfile.TemporaryDirectory() as d:
        for name, body in zip(parts[0::2], parts[1::2]):
            p = os.path.join(d, name)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w", encoding="utf-8", newline="") as f:
                f.write(body)
        reader = ConfigReader(basedir=d)
        try:
            reader.read("jail")
        except (configparser.Error, RecursionError) as e:
            # A file that includes itself through its .local nests until
            # Python's recursion limit ends the read.
            return {"refused": type(e).__name__}
        reader.merge_defaults({name: MARK for name in RUNTIME})
        cfg = reader._cfg
        entries = []
        for key in sorted(cfg._defaults):
            if key not in RUNTIME:
                entries.append(["DEFAULT", key, resolve(cfg, "DEFAULT", key)])
        for section in sorted(reader.sections()):
            for key in sorted(cfg.options(section)):
                if key not in RUNTIME:
                    entries.append([section, key, resolve(cfg, section, key)])
        return {"entries": entries}


for path in sys.argv[1:]:
    print(json.dumps(read(path)))
