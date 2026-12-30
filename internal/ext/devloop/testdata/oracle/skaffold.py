# The oracle of the devloop kind's Skaffold reader: for each skaffold.yaml
# named on the command line, one line of JSON with what Skaffold holds of
# each artifact once the profiles the file's first line names are
# applied, as `skaffold diagnose --yaml-only` prints it: an entry
# ["artifact", image, context, dockerfile] for each artifact of each
# configuration, the context "<default>" where Skaffold filled in the
# workspace. A file Skaffold refuses is {"refused": ...}, the last line it
# wrote, or the first of a panic or a Go runtime crash, and a run past 60
# seconds or 2 GiB is refused too. A crash is run again first, up to three
# times, since one under load says nothing of the file.
import json
import os
import resource
import subprocess
import sys
import tempfile

import yaml


def cap():
    # A file can make the tool build a structure without end (a patch that
    # copies a node into itself); 2 GiB of address space ends it.
    resource.setrlimit(resource.RLIMIT_AS, (2 << 30, 2 << 30))


def oracle(path):
    with open(path) as f:
        text = f.read()
    first = text.split("\n", 1)[0]
    profiles = [p for p in first.removeprefix("# profiles: ").split(",") if p]
    with tempfile.TemporaryDirectory() as d:
        with open(os.path.join(d, "skaffold.yaml"), "w") as f:
            f.write(text)
        args = ["skaffold", "diagnose", "--yaml-only"]
        for p in profiles:
            args += ["-p", p]
        # A Go runtime crash, such as one of address space under the cap
        # while other runs load the node, says nothing of the file: run it
        # again, up to three times, and keep a crash that stays.
        for _ in range(3):
            try:
                run = subprocess.run(args, cwd=d, capture_output=True, text=True, timeout=60, preexec_fn=cap)
            except subprocess.TimeoutExpired:
                return {"refused": "no answer within 60 seconds"}
            if "fatal error:" not in run.stderr:
                break
        if run.returncode < 0:
            return {"refused": "killed by signal %d" % -run.returncode}
        if run.returncode != 0:
            lines = [l for l in (run.stderr + run.stdout).splitlines() if l.strip()]
            panic = [l for l in lines if l.startswith("panic:") or l.startswith("fatal error:")]
            return {"refused": (panic or lines or ["exit %d" % run.returncode])[-1 if not panic else 0].replace(d, "<dir>")}
        entries = []
        for doc in yaml.safe_load_all(run.stdout):
            for a in ((doc or {}).get("build") or {}).get("artifacts") or []:
                context = a.get("context", "")
                if context == d:
                    context = "<default>"
                elif context.startswith(d + "/"):
                    context = context[len(d) + 1:]
                entries.append(["artifact", a.get("image", ""), context, ((a.get("docker") or {}).get("dockerfile")) or ""])
        return {"entries": entries}


for path in sys.argv[1:]:
    print(json.dumps(oracle(path)), flush=True)
