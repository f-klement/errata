"""Asks ansible-core 2.21.5 each query of the cases gen.go wrote under
argv[1], and prints one answer a line: "<case>/<query> <json>". It reads an
inventory as ansible-inventory --list does, in this process: a DataLoader
whose base directory is the case's playbook directory, or an empty one, an
InventoryManager of the one source, with an unparsed source a failure, and
VariableManager.get_vars(host, include_hostvars=False, stage='all') for a
host's variables. An answer is {"refused": msg} when ansible fails,
{"nohost": true} or {"nogroup": true}, {"unset": true}, {"hosts": [...]}
for a group's hosts, sorted, {"value": v} for a host's variable, and
{"values": {host: v}} for each host's variable in a group, where v is
{"str": text} for a string and {"type": name, "repr": repr} for any other.

Run it in a pod (scripts/run-in-pod.sh in the k3s repository) with
pip install ansible-core==2.21.5, and the cases copied in:
  python3 -I oracle.py cases >answers.txt
"""
import json
import os
import sys
import tempfile

os.environ["ANSIBLE_INVENTORY_UNPARSED_FAILED"] = "True"
os.environ["ANSIBLE_LOCALHOST_WARNING"] = "False"

from ansible.inventory.manager import InventoryManager  # noqa: E402
from ansible.parsing.dataloader import DataLoader  # noqa: E402
from ansible.vars.manager import VariableManager  # noqa: E402

EMPTY = tempfile.mkdtemp()


def encode(v):
    if isinstance(v, str):
        return {"str": str(v)}
    return {"type": type(v).__name__, "repr": repr(v)}


def ask(case_dir, case):
    loader = DataLoader()
    loader.set_basedir(os.path.join(case_dir, case["playbook"]) if case.get("playbook") else EMPTY)
    try:
        inv = InventoryManager(loader=loader, sources=[os.path.join(case_dir, case["inventory"])])
        vm = VariableManager(loader=loader, inventory=inv)
    except Exception as e:  # the source does not parse
        msg = {"refused": str(e).splitlines()[0][:200]}
        return [msg for _ in case["queries"]]
    out = []
    for q in case["queries"]:
        try:
            out.append(answer(inv, vm, q))
        except Exception as e:
            out.append({"refused": str(e).splitlines()[0][:200] if str(e) else type(e).__name__})
    return out


def answer(inv, vm, q):
    if "group" in q and "variable" not in q:
        g = inv.groups.get(q["group"])
        if g is None:
            return {"nogroup": True}
        return {"hosts": sorted(h.name for h in g.get_hosts())}
    if "group" in q:
        g = inv.groups.get(q["group"])
        if g is None:
            return {"nogroup": True}
        values = {}
        for h in g.get_hosts():
            vs = vm.get_vars(host=h, include_hostvars=False, stage="all")
            if q["variable"] in vs:
                values[h.name] = encode(vs[q["variable"]])
        return {"values": values}
    h = inv.get_host(q["host"])
    if h is None or h.implicit:
        return {"nohost": True}
    vs = vm.get_vars(host=h, include_hostvars=False, stage="all")
    if q["variable"] not in vs:
        return {"unset": True}
    return {"value": encode(vs[q["variable"]])}


root = sys.argv[1]
for n in sorted(os.listdir(root), key=int):
    d = os.path.join(root, n)
    with open(os.path.join(d, "case.json"), encoding="utf-8") as f:
        case = json.load(f)
    for i, a in enumerate(ask(d, case)):
        print("%s/%d %s" % (n, i, json.dumps(a)))
