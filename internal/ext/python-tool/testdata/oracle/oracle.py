"""The python-tool oracle: for each case of a corpus that generated_test.go
wrote, it writes the case's tree to a directory with a .git directory at its
top, runs the case's tool from the case's dir as a user would, with an empty
home directory and no variable that names a configuration, and records what
the tool's own introspection says it took for the key: the value, or the
error the tool stopped on, and the file it says it read.

    python -I oracle.py CORPUS [JOBS]

It writes the corpus again with each case's answer, one line of JSON in
the part <case>/oracle. requirements.txt pins each tool at the release the
plugin's table cites; the oracle refuses to run with another. CI never runs
it: the corpus it writes is committed (generated_test.go).
"""

import ast
import concurrent.futures
import importlib.metadata
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import tomllib

HERE = os.path.dirname(os.path.abspath(__file__))
TIMEOUT = 120


def pins():
    out = {}
    with open(os.path.join(HERE, "requirements.txt"), encoding="utf-8") as f:
        for line in f:
            line = line.split("#")[0].strip()
            if line:
                name, version = line.split("==")
                out[re.sub(r"\[.*\]", "", name)] = version
    return out


def check_pins():
    for name, version in pins().items():
        got = importlib.metadata.version(name)
        if got != version:
            sys.exit(f"{name} is {got}, requirements.txt pins {version}")


def read_txtar(path):
    """The comment and the files of a txtar archive, in order."""
    with open(path, encoding="utf-8") as f:
        text = f.read()
    marker = re.compile(r"^-- (.+) --$", re.M)
    found = list(marker.finditer(text))
    comment = text[: found[0].start()] if found else text
    files = []
    for i, m in enumerate(found):
        end = found[i + 1].start() if i + 1 < len(found) else len(text)
        files.append((m.group(1), text[m.end() + 1 : end]))
    return comment, files


def write_txtar(path, comment, files):
    with open(path, "w", encoding="utf-8") as f:
        f.write(comment)
        for name, data in files:
            if data and not data.endswith("\n"):
                data += "\n"
            f.write(f"-- {name} --\n{data}")


def cases(files):
    """The cases of the corpus: name, spec and tree, in order."""
    out = {}
    for name, data in files:
        case, part = name.split("/", 1)
        c = out.setdefault(case, {"name": case, "tree": {}})
        if part == "spec":
            c["spec"] = json.loads(data)
        elif part.startswith("tree/"):
            c["tree"][part[len("tree/") :]] = data
    return list(out.values())


def run(argv, cwd, env, stdin=None):
    p = subprocess.run(argv, cwd=cwd, env=env, capture_output=True, text=True, timeout=TIMEOUT, input=stdin)
    return p.returncode, p.stdout, p.stderr


def tail(text, n=3):
    lines = [l.strip() for l in text.strip().splitlines() if l.strip()]
    return " | ".join(lines[-n:])


def rel(top, p, cwd=None):
    """p relative to the tree's top; a relative p is relative to cwd, the
    directory the tool ran in."""
    if p is None:
        return None
    p = os.path.realpath(os.path.join(cwd or top, str(p)))
    return os.path.relpath(p, top) if p.startswith(top) else p


# --- each tool ------------------------------------------------------------

RUFF = {
    "line-length": "linter.line_length",
    "indent-width": "formatter.indent_width",
    "lint.mccabe.max-complexity": "linter.mccabe.max_complexity",
}


def ruff(top, cwd, env, key):
    code, out, err = run(["ruff", "check", "--show-settings", "t.py"], cwd, env)
    if code != 0:
        return {"error": tail(err or out)}
    read = re.search(r'^Settings path: "(.*)"$', out, re.M)
    value = re.search(r"^" + re.escape(RUFF[key]) + r" = (.*)$", out, re.M)
    return {"value": int(value.group(1)), "read": rel(top, read.group(1)) if read else None}


def black(top, cwd, env, key):
    code, out, err = run(["black", "--check", "-v", "t.py"], cwd, env)
    if code not in (0, 1):
        return {"error": tail(err or out)}
    name = key.replace("-", "_")
    value = re.search(r"^" + name + r": (.*)$", err, re.M)
    root = re.search(r"^Identified `(.*)` as project root", err, re.M)
    using = re.search(r"^Using configuration", err, re.M)
    v = None
    if value:
        try:
            v = ast.literal_eval(value.group(1))
        except (ValueError, SyntaxError):
            v = value.group(1)
    read = None
    if using and root:
        read = os.path.join(rel(top, root.group(1)), "pyproject.toml")
    return {"value": v, "read": read}


PY_SNIPPETS = {
    "mypy": """
import json, sys
from mypy.main import process_options
_, o = process_options(["t.py"])
v = getattr(o, sys.argv[1])
if isinstance(v, tuple):
    v = ".".join(map(str, v))
print("ORACLE " + json.dumps({"value": v, "read": o.config_file}))
""",
    "flake8": """
import json, sys
from flake8.options.parse_args import parse_args
from flake8.options.config import load_config
_, o = parse_args(["t.py"])
v = getattr(o, sys.argv[1].replace("-", "_"))
cfg, d = load_config(None, [])
print("ORACLE " + json.dumps({"value": v, "read": d if cfg.has_section("flake8") else None}))
""",
    "coverage": """
import json, sys
import coverage
c = coverage.Coverage()
section, option = sys.argv[1].split(".")
v = c.config.get_option(section + ":" + option)
print("ORACLE " + json.dumps({"value": v, "read": c.config.config_files_read}))
""",
}


def snippet(top, cwd, env, tool, key):
    code, out, err = run([sys.executable, "-I", "-c", PY_SNIPPETS[tool], key], cwd, env)
    found = re.search(r"^ORACLE (.*)$", out, re.M)
    if not found:
        return {"error": tail(err or out)}
    a = json.loads(found.group(1))
    read = a.get("read")
    a["read"] = [rel(top, r, cwd) for r in read] if isinstance(read, list) else rel(top, read, cwd)
    if err.strip():
        a["stderr"] = tail(err)
    return a


PTORACLE = """
import json, os

def pytest_configure(config):
    v = config._inicfg.get(os.environ["PTORACLE_KEY"])
    with open(os.environ["PTORACLE_OUT"], "w") as f:
        json.dump({"value": None if v is None else v.value,
                   "read": str(config.inipath) if config.inipath else None}, f)
"""


def pytest(top, cwd, env, key):
    plugdir = tempfile.mkdtemp()
    with open(os.path.join(plugdir, "ptoracle.py"), "w") as f:
        f.write(PTORACLE)
    outfile = os.path.join(plugdir, "out.json")
    env = dict(env, PYTHONPATH=plugdir, PYTHONSAFEPATH="1", PTORACLE_KEY=key, PTORACLE_OUT=outfile)
    try:
        code, out, err = run([sys.executable, "-m", "pytest", "-p", "ptoracle", "-p", "no:cacheprovider", "--co", "-q"], cwd, env)
        if not os.path.exists(outfile):
            return {"error": tail(err or out)}
        with open(outfile) as f:
            a = json.load(f)
        a["read"] = rel(top, a["read"])
        if code not in (0, 5):
            a["error"] = tail(err or out)
        return a
    finally:
        shutil.rmtree(plugdir)


def isort(top, cwd, env, key):
    code, out, err = run(["isort", "--show-config"], cwd, env)
    if code != 0:
        return {"error": tail(err or out)}
    config = json.loads(out[out.index("{") :])
    v = config.get(key)
    if isinstance(v, list):
        v = sorted(v)
    sources = [s.get("source") for s in config.get("sources", []) if s.get("source") not in (None, "defaults")]
    return {"value": v, "read": rel(top, sources[-1]) if sources else None}


def pylint(top, cwd, env, key):
    code, out, err = run(["pylint", "--verbose", "--generate-toml-config"], cwd, env)
    start = out.find("[tool.pylint")
    if start < 0:
        return {"error": tail(err or out)}
    data = tomllib.loads(out[start:])["tool"]["pylint"]
    v = None
    for table in data.values():
        if isinstance(table, dict) and key in table:
            v = table[key]
    read = re.search(r"^Using config file (.*)$", err, re.M)
    a = {"value": v, "read": rel(top, read.group(1)) if read else None}
    if "config-parse-error" in out or "config-parse-error" in err:
        a["error"] = "config-parse-error"
    return a


def pyright(top, cwd, env, key):
    code, out, err = run(["pyright", "--verbose", "t.py"], cwd, env)
    text = out + err
    bad = re.search(r"^.*(?:could not be parsed|Config file .* (?:error|invalid)|cannot be resolved).*$", text, re.M)
    read = re.findall(r"^Loading (?:configuration|pyproject\.toml) file at (.*)$", text, re.M)
    field = {"pythonVersion": "Python version", "pythonPlatform": "Python platform"}[key]
    value = re.search(r"^\s*" + field + r": (.*)$", text, re.M)
    a = {"value": value.group(1).strip() if value else None, "read": [rel(top, r) for r in read]}
    if bad:
        a["error"] = bad.group(0).strip()
    return a


TOOLS = {
    "ruff": ruff,
    "black": black,
    "pytest": pytest,
    "isort": isort,
    "pylint": pylint,
    "pyright": pyright,
    "mypy": lambda top, cwd, env, key: snippet(top, cwd, env, "mypy", key),
    "flake8": lambda top, cwd, env, key: snippet(top, cwd, env, "flake8", key),
    "coverage": lambda top, cwd, env, key: snippet(top, cwd, env, "coverage", key),
}


def answer(case):
    spec = case["spec"]
    base = tempfile.mkdtemp(prefix="pt-")
    try:
        top = os.path.realpath(os.path.join(base, "repo"))
        home = os.path.join(base, "home")
        os.makedirs(os.path.join(top, ".git"))
        os.makedirs(home)
        for name, data in case["tree"].items():
            p = os.path.join(top, name)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w", encoding="utf-8") as f:
                f.write(data)
        cwd = os.path.join(top, spec["dir"])
        os.makedirs(cwd, exist_ok=True)
        with open(os.path.join(cwd, "t.py"), "w") as f:
            f.write("x = 1\n")
        env = {"PATH": os.environ["PATH"], "HOME": home, "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8"}
        try:
            return scrub(TOOLS[spec["tool"]](top, cwd, env, spec["key"]), top)
        except subprocess.TimeoutExpired:
            return {"error": "timeout"}
        except Exception as e:  # the oracle's own failure, which TestGenerated refuses
            return {"oracle": repr(e)}
    finally:
        shutil.rmtree(base, ignore_errors=True)


def scrub(a, top):
    """a with the tree's top taken out of every text, so that an error names
    a file of the tree relative to it."""
    if isinstance(a, dict):
        return {k: scrub(v, top) for k, v in a.items()}
    if isinstance(a, list):
        return [scrub(v, top) for v in a]
    if isinstance(a, str):
        return a.replace(top + "/", "").replace(top, ".")
    return a


def main():
    check_pins()
    corpus = sys.argv[1]
    jobs = int(sys.argv[2]) if len(sys.argv) > 2 else os.cpu_count()
    comment, files = read_txtar(corpus)
    files = [(n, d) for n, d in files if not n.endswith("/oracle")]
    todo = cases(files)
    with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
        answers = dict(zip((c["name"] for c in todo), pool.map(answer, todo)))
    out = []
    for i, (name, data) in enumerate(files):
        out.append((name, data))
        case = name.split("/", 1)[0]
        if i + 1 == len(files) or files[i + 1][0].split("/", 1)[0] != case:
            out.append((case + "/oracle", json.dumps(answers[case], sort_keys=True) + "\n"))
    write_txtar(corpus, comment, out)
    failed = sum(1 for a in answers.values() if "error" in a)
    print(f"{len(answers)} cases, {failed} where the tool reported an error")


if __name__ == "__main__":
    main()
