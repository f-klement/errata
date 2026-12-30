"""Reads each ansible.cfg text of argv[1], a JSON list gen.go wrote, as
ansible-core 2.21.5 reads its config file (ConfigManager._parse_config_file):
the bytes decoded with to_text(errors='surrogate_or_strict'), then
configparser.ConfigParser(inline_comment_prefixes=(';',)).read_string. It
prints a JSON list, each case {"text": text, "answer": a}, where a is
{"error": msg} when configparser refuses the text, which stops ansible, and
else {"sections": [...], "options": {section: [...]}}: the sections the file
has, DEFAULT left out, and the keys each holds, DEFAULT's among them, which
is what parser.get(section, key, raw=True, fallback=None) finds.

Run it in a pod with pip install ansible-core==2.21.5, beside oracle.py:
  python3 -I cfgoracle.py cfgcases.json >cfg.json
"""
import configparser
import json
import sys

from ansible.module_utils.common.text.converters import to_text


def answer(text):
    p = configparser.ConfigParser(inline_comment_prefixes=(';',))
    try:
        p.read_string(to_text(text.encode('utf-8', 'surrogateescape'), errors='surrogate_or_strict'))
    except configparser.Error as e:
        return {"error": str(e).splitlines()[0][:200]}
    return {"sections": p.sections(), "options": {s: sorted(p.options(s)) for s in p.sections()}}


with open(sys.argv[1], encoding="utf-8") as f:
    texts = json.load(f)
out = [{"text": t, "answer": answer(t)} for t in texts]
sys.stdout.write("[\n" + ",\n".join(json.dumps(c) for c in out) + "\n]\n")
