# The oracle of the devloop kind's Tiltfile reader that is Tilt itself:
# for each Tiltfile named on the command line, one line of JSON with what
# Tilt 0.38.0 made of it, `tilt alpha tiltfile-result` run in a directory
# that holds the Tiltfile, a Dockerfile, k8s.yaml (a Deployment api of the
# image api) and a chart in chart/. A line allowing the kube context is
# added after the file, and the kube context is a fake one, so no cluster
# is reached. A file Tilt loads is {"entries": []}; one it refuses is
# {"refused": ...}, its error with the directory as <dir>, after "run: "
# when it fails as it runs (Tilt prints a traceback), and after
# "compile: " otherwise: when Tilt refuses it before it runs, or checks
# what it made once it has run, such as a k8s_resource of no resource. A run past 60 seconds is
# refused too. Tilt's run is not held to an address space: Starlark
# reserves 4 GiB of it at start and warns when it cannot, so the pod's
# memory limit bounds it instead.
import concurrent.futures
import json
import os
import subprocess
import sys
import tempfile

KUBECONFIG = """apiVersion: v1
kind: Config
clusters:
- name: kind-kind
  cluster: {server: "https://127.0.0.1:1"}
contexts:
- name: kind-kind
  context: {cluster: kind-kind, user: kind-kind}
current-context: kind-kind
users:
- name: kind-kind
  user: {token: fake}
"""

K8S = """apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  selector: {matchLabels: {app: api}}
  template:
    metadata: {labels: {app: api}}
    spec:
      containers:
      - {name: api, image: api}
"""

FILES = {
    "Dockerfile": "FROM scratch\n",
    "k8s.yaml": K8S,
    "chart/Chart.yaml": "apiVersion: v2\nname: chart\nversion: 0.1.0\n",
    "chart/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cm}\n",
}


def oracle(path):
    with open(path) as f:
        text = f.read()
    with tempfile.TemporaryDirectory() as d:
        for name, body in FILES.items():
            os.makedirs(os.path.join(d, os.path.dirname(name)), exist_ok=True)
            with open(os.path.join(d, name), "w") as f:
                f.write(body)
        with open(os.path.join(d, "Tiltfile"), "w") as f:
            f.write(text + "\nallow_k8s_contexts(k8s_context())\n")
        with open(os.path.join(d, "kubeconfig"), "w") as f:
            f.write(KUBECONFIG)
        env = dict(os.environ, KUBECONFIG=os.path.join(d, "kubeconfig"), HOME=d)
        try:
            run = subprocess.run(["tilt", "alpha", "tiltfile-result", "--file", "Tiltfile"], cwd=d, env=env,
                                 capture_output=True, text=True, timeout=60)
        except subprocess.TimeoutExpired:
            return {"refused": "no answer within 60 seconds"}
        if run.returncode < 0:
            return {"refused": "killed by signal %d" % -run.returncode}
        if run.returncode == 0:
            return {"entries": []}
        lines = [l.strip() for l in (run.stderr + run.stdout).replace(d, "<dir>").splitlines()]
        lines = [l for l in lines if l and not l.startswith("Loading Tiltfile at")]
        stage = "run: " if any(l.startswith("Traceback") for l in lines) else "compile: "
        lines = [l for l in lines if not l.startswith("Traceback")]
        return {"refused": stage + " | ".join(lines or ["exit %d" % run.returncode])}


with concurrent.futures.ThreadPoolExecutor(4) as pool:
    for result in pool.map(oracle, sys.argv[1:]):
        print(json.dumps(result), flush=True)
