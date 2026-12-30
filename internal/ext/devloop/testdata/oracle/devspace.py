# The oracle of the devloop kind's DevSpace reader: for each devspace.yaml
# named on the command line, one line of JSON with what DevSpace holds of
# each image once the profiles the file's first line names are applied,
# as `devspace print` prints the configuration: an entry ["image", name,
# image, dockerfile, context] for each image, sorted by name. A file
# DevSpace refuses is {"refused": ...}, the last line it wrote, and a run
# past 60 seconds or 2 GiB is refused too.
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
        with open(os.path.join(d, "devspace.yaml"), "w") as f:
            f.write(text)
        args = ["devspace", "print", "--skip-info", "--no-warn"]
        for p in profiles:
            args += ["-p", p]
        try:
            run = subprocess.run(args, cwd=d, capture_output=True, text=True, timeout=60, preexec_fn=cap)
        except subprocess.TimeoutExpired:
            return {"refused": "no answer within 60 seconds"}
        if run.returncode < 0:
            return {"refused": "killed by signal %d" % -run.returncode}
        if run.returncode != 0:
            lines = [l for l in (run.stderr + run.stdout).splitlines() if l.strip()]
            return {"refused": (lines or ["exit %d" % run.returncode])[-1].replace(d, "<dir>")}
        config = yaml.safe_load(run.stdout) or {}
        entries = []
        for name, image in sorted((config.get("images") or {}).items()):
            image = image or {}
            entries.append(["image", name, str(image.get("image") or ""), str(image.get("dockerfile") or ""), str(image.get("context") or "")])
        return {"entries": entries}


for path in sys.argv[1:]:
    print(json.dumps(oracle(path)), flush=True)
