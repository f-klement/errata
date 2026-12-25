"""Records what conda, rattler, pipenv, PDM and setuptools read in generated
files, for the python-deps kind's oracle tests (oracle_test.go).

Run in the image condaforge/miniforge3:26.9.4-2@sha256:3a0d9b6b5d8b9059aca9b82ee7660b5f558b71fe764b94dea294549e88287bcf,
whose conda is the one CONDA names (main checks it), from
internal/ext/python-deps, with the pins of requirements.txt:

    pip install -r testdata/oracle/requirements.txt
    python -I testdata/oracle/oracle.py testdata/oracle

The cases are seeded, so a run writes the same files. Each file of the
corpus is a JSON list of cases, each with the tool's answer.
"""

import contextlib
import io
import json
import os
import random
import sys
import tempfile
import tomllib
import warnings

warnings.simplefilter("ignore")

CONDA = "26.9.4"

out_dir = sys.argv[1]


def write(name, data):
    with open(os.path.join(out_dir, name), "w", encoding="utf-8") as f:
        json.dump(data, f, separators=(",", ":"), sort_keys=True, ensure_ascii=False)
        f.write("\n")


# Versions a range is tried against: releases of three or four numbers, which
# errata reads as whole versions under pep440 (a version of one or two
# numbers stands for every release of it), then pre, dev, post and local
# versions, on which conda's ordering and PEP 440's part.
VERSIONS = [
    "0.9.0", "1.0.0", "1.0.1", "1.1.0", "1.2.0", "1.2.3", "1.2.10", "1.3.0",
    "1.10.0", "1.20.0", "1.26.4", "2.0.0", "2.0.1", "2.1.0", "3.0.0",
    "1.2.3.4", "1.2.0.0", "10.0.0",
    "1.26.0rc1", "1.26.0a1", "1.26.0.dev0", "1.26.0+local", "1.26.4.post1",
    "2.0.0rc1", "2.0.0a1", "2.0.0.dev0", "1.2.0rc1", "1.2.0+local", "1.2.0.post1",
    "1.0.0.dev0", "2.1.0+cu121",
]
PLAIN = ["1", "1.2", "1.2.3", "2", "2.0", "1.26", "0.9", "1.10", "1.2.0", "10"]
ODD = ["1.2a1", "1.2.post1", "1.2_1", "1!2.0", "1.2.dev0", "2024a", "1.2.*", "1.*", "v1.2", "1.2+local"]


def matchspec_cases(rng, n):
    ops = ["==", ">=", "<", "=", "<=", ">", "!=", "~=", ""]
    out = []
    for _ in range(n):
        clauses = []
        for _ in range(rng.choice([1, 1, 1, 2, 2, 3])):
            op = rng.choice(ops)
            x = rng.choice(PLAIN if rng.random() < 0.8 else ODD)
            clauses.append(op + x)
        sep = rng.choice([",", ",", ",", "|", ", ", " ,"])
        rest = sep.join(clauses)
        r = rng.random()
        if r < 0.1:
            rest = ""
        elif r < 0.2:
            rest = rest + "=py_0" if rest.startswith("=") and not rest.startswith("==") else rest + " py*"
        elif r < 0.3:
            rest = " " + rest
        elif r < 0.35:
            rest = "[version='" + rest + "']"
        elif r < 0.4:
            rest = rest + "*"
        channel = rng.choice(["", "", "", "conda-forge", "defaults", "conda-forge/linux-64"])
        name = rng.choice(["numpy", "scipy", "python-dateutil"])
        out.append({"channel": channel, "name": name, "rest": rest})
    return out


def tri(f):
    """f's answer as T or F, or - when it raises."""
    try:
        return "T" if f() else "F"
    except Exception:  # noqa: BLE001
        return "-"


def conda_answer(spec):
    from conda.models.match_spec import MatchSpec

    try:
        ms = MatchSpec(spec)
    except Exception as e:  # noqa: BLE001
        return {"refused": type(e).__name__}
    ans = {"name": ms.name, "build": ms.get_raw_value("build") is not None}
    ch = ms.get_raw_value("channel")
    ans["channel"] = None if ch is None else str(ch.canonical_name)
    v = ms.version
    if v is None:
        ans["any"] = True
        return ans
    ans["match"] = "".join(tri(lambda: v.match(x)) for x in VERSIONS)
    return ans


def rattler_answer(rest):
    import rattler

    try:
        ms = rattler.NamelessMatchSpec(rest)
    except Exception as e:  # noqa: BLE001
        return {"refused": type(e).__name__}
    ans = {"build": ms.build is not None}
    if ms.version is None:
        ans["any"] = True
        return ans
    vs = rattler.VersionSpec(str(ms.version))
    ans["match"] = "".join(tri(lambda: vs.matches(rattler.Version(x))) for x in VERSIONS)
    return ans


def matchspecs(rng):
    cases = matchspec_cases(rng, 2500)
    for c in cases:
        spec = (c["channel"] + "::" if c["channel"] else "") + c["name"] + c["rest"]
        c["conda"] = conda_answer(spec)
        c["rattler"] = rattler_answer(c["rest"]) if c["rest"].strip() else {"any": True}
    write("matchspec.json", {"versions": VERSIONS, "conda": CONDA, "cases": cases})


# Pipfile: each entry as pipenv's convert_deps_to_pip writes it for pip.

PIPFILE_VALUES = [
    '"*"', '">=1.2"', '"==1.2.3"', '"1.2"', '"~=1.2"', '"!=1.3"', '"=1.2"', '""', '"<2,>=1"',
    '{version = ">=1.2"}', '{version = "1.2"}', '{version = "*"}', '{version = ""}', '{extras = ["x"]}',
    '{version = ">=1", extras = ["a", "b"], markers = "os_name == \'nt\'"}',
    '{git = "https://github.com/x/y.git", ref = "v1"}', '{path = ".", editable = true}',
    '{file = "https://x/y-1.0.tar.gz"}', '{version = "==1.0", index = "pypi"}', '{hg = "https://h/x"}',
    '{version = "== 1.4"}', '">= 1.2"',
]


def pipfiles(rng):
    from pipenv.utils.dependencies import convert_deps_to_pip
    from pipenv.vendor import plette

    cases = []
    for _ in range(600):
        lines = []
        for sect in ["packages", "dev-packages"]:
            if rng.random() < 0.15:
                continue
            lines.append("[" + sect + "]")
            # A bare dotted key is a table in TOML, which plette refuses;
            # a quoted one is the name.
            for name in rng.sample(["numpy", "NumPy", "scipy", '"zope.interface"', "Zope_Interface", "six", "zope.interface"], rng.randint(1, 3)):
                lines.append(name + " = " + rng.choice(PIPFILE_VALUES))
        text = "\n".join(lines) + "\n"
        case = {"file": text}
        try:
            pf = plette.Pipfile.load(io.StringIO(text))
            ans = {}
            for sect in ["packages", "dev-packages"]:
                deps = pf._data.get(sect, {})
                ans[sect] = [[k, v] for k, v in convert_deps_to_pip(dict(deps), include_hashes=False).items()]
            case["pip"] = ans
        except Exception as e:  # noqa: BLE001
            case["refused"] = type(e).__name__
        cases.append(case)
    write("pipfile.json", cases)


def pipfile_locks(rng):
    from pipenv.utils.dependencies import convert_deps_to_pip
    from pipenv.vendor import plette

    entries = [
        {"version": "==1.26.4"}, {"version": "==1.26.4", "markers": "python_version >= '3.9'", "hashes": ["sha256:00"]},
        {"version": "==2.0.0rc1"}, {"version": "===1.0"}, {"version": ">=1.0"}, {"git": "https://g/x.git", "ref": "abc"},
        {"path": ".", "editable": True}, {"file": "https://f/x-1.0.tar.gz"}, {"version": "== 1.2"},
    ]
    cases = []
    for _ in range(300):
        data = {"_meta": {"pipfile-spec": rng.choice([6, 6, 6, 5, 7, "6"]), "hash": {"sha256": "0"}, "requires": {}, "sources": []}}
        if rng.random() < 0.05:
            del data["_meta"]["pipfile-spec"]
        for sect in ["default", "develop"]:
            data[sect] = {n: rng.choice(entries) for n in rng.sample(["numpy", "scipy", "six"], rng.randint(0, 3))}
        text = json.dumps(data, indent=4) + "\n"
        case = {"file": text}
        try:
            lock = plette.Lockfile.load(io.StringIO(text))
            plette.Lockfile.validate(lock._data)
            case["spec"] = lock._data["_meta"].get("pipfile-spec")
            case["pip"] = {s: [[k, v] for k, v in convert_deps_to_pip(dict(lock._data[s]), include_hashes=False).items()] for s in ["default", "develop"]}
        except Exception as e:  # noqa: BLE001
            case["refused"] = type(e).__name__
        cases.append(case)
    write("pipfile-lock.json", cases)


# conda's environment file: the dependencies conda installs and the pip list
# it hands pip.

ENV_ITEMS = [
    "numpy", "numpy=1.26", "numpy>=1.26,<2", "conda-forge::numpy==1.26.4", "numpy=1.26=py_0", "numpy 1.26",
    "scipy", "NumPy>=1", "python=3.12", "numpy[version='>=1']", "numpy >=1.2", "python-dateutil=2.9",
    "conda-forge/linux-64::numpy=1.26",
]
PIP_ITEMS = [
    "numpy>=1.26", "NumPy==1.26.4 # pinned", "-r requirements.txt", "numpy @ https://x/numpy.whl", "scipy",
    "numpy>=${V}", "numpy[x] (>=1.2) ; python_version < '3.13'", "--index-url https://x", "numpy --hash=sha256:00",
]


def environments(rng):
    from conda.env.env import from_yaml

    cases = []
    for _ in range(500):
        lines = ["name: x", "channels: [conda-forge]", "dependencies:"]
        for _ in range(rng.randint(0, 6)):
            r = rng.random()
            if r < 0.15:
                lines.append("  - pip:")
                for p in rng.sample(PIP_ITEMS, rng.randint(1, 3)):
                    lines.append("      - " + json.dumps(p))
            elif r < 0.2:
                lines.append("  - " + rng.choice(["1.5", "true", "null", "[a]"]))
            else:
                lines.append("  - " + json.dumps(rng.choice(ENV_ITEMS)))
        if rng.random() < 0.05:
            lines[2] = "dependencies: numpy"
        text = "\n".join(lines) + "\n"
        case = {"file": text}
        try:
            env = from_yaml(text)
            raw = env.dependencies.raw or []
            from conda.models.match_spec import MatchSpec
            case["conda"] = [[MatchSpec(s).name, s] for s in raw if isinstance(s, str)]
            case["pip"] = list(env.dependencies.get("pip", []))
        except Exception as e:  # noqa: BLE001
            case["refused"] = type(e).__name__
        cases.append(case)
    write("environment.json", cases)


# PDM's lock: the packages pdm reads from a lock whose version it reads.

def pdm_locks(rng):
    from pdm.project.lockfile.pdmlock import PDMLock
    from pdm.project.lockfile.base import Compatibility

    cases = []
    for _ in range(300):
        lv = rng.choice(["4.5.0", "4.6.0", "4.4.1", "4.0", "5.0.0", "4.7.0", "3.0.0", "4.6.1", ""])
        lines = ["[metadata]", 'groups = ["default"]']
        if lv:
            lines.append('lock_version = "' + lv + '"')
        for name in rng.sample(["numpy", "NumPy", "scipy", "six", "zope.interface"], rng.randint(0, 3)):
            lines += ["", "[[package]]", 'name = "' + name + '"']
            if rng.random() < 0.9:
                lines.append('version = "' + rng.choice(["1.26.4", "2.0.0rc1", "1.2"]) + '"')
        text = "\n".join(lines) + "\n"
        case = {"file": text}
        data = tomllib.loads(text)
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "pdm.lock")
            with open(p, "w") as f:
                f.write(text)
            lock = PDMLock(p, ui=None, parse=False)
            lock._data = data
            compat = lock.compatibility()
        case["readable"] = compat != Compatibility.NONE
        case["packages"] = [[p.get("name"), p.get("version")] for p in data.get("package", [])]
        cases.append(case)
    write("pdm-lock.json", cases)


# setuptools: install_requires and extras_require as a build reads them.

CFG_REQS = ["numpy>=1.26", "NumPy==1.26.4", "scipy", "numpy (>=1.2)", "numpy; python_version<'3.12'",
            "numpy @ https://x/n.whl", "zope.interface>=5", "numpy>=1.2,<2"]


def setup_cfgs(rng):
    # A build reads setup.cfg through setuptools' Distribution, whose
    # parse_config_files keeps each key's case (optionxform = str) before it
    # normalizes it. read_configuration goes through distutils' reading,
    # which lowers every key first, so it is not the build's reading.
    cases = []
    for _ in range(500):
        lines = ["[metadata]", "name = x", ""]
        if rng.random() < 0.1:
            lines = ["install_requires = numpy"] + lines
        if rng.random() < 0.15:
            lines += ["[DEFAULT]", "install_requires = numpy>=0.1", ""]
        lines.append("[options]")
        key = rng.choice(["install_requires", "install_requires", "install-requires", "Install_Requires"])
        reqs = rng.sample(CFG_REQS, rng.randint(1, 3))
        form = rng.random()
        if form < 0.3:
            lines.append(key + " = " + "; ".join(reqs))
        else:
            lines.append(key + " =" + (" " + reqs[0] if form < 0.5 else ""))
            for r in reqs[(1 if form < 0.5 else 0):]:
                if rng.random() < 0.2:
                    lines.append(rng.choice(["    # a comment", "", "; another"]))
                lines.append("    " + r)
        if rng.random() < 0.1:
            lines.append("install_requires = scipy")
        if rng.random() < 0.1:
            lines.append("v = 1.2")
            lines.append("tests_require = numpy>=%(v)s")
        if rng.random() < 0.3:
            lines += ["", "[options.extras_require]", "Test = " + rng.choice(CFG_REQS), "fast-math =", "    " + rng.choice(CFG_REQS)]
        if rng.random() < 0.05:
            lines += ["[options]", "zip_safe = False"]
        cases.append(setuptools_answer("\n".join(lines) + "\n"))
    # Specifiers on their own, as packaging's grammar takes or refuses them.
    for _ in range(400):
        spec = ",".join(rng.sample([cfg_clause(rng) for _ in range(3)], rng.choice([1, 1, 2])))
        cases.append(setuptools_answer("[options]\ninstall_requires = numpy" + spec + "\n"))
    # The characters str.splitlines ends a line at, and two white space
    # characters it does not, inside a value of several lines and of one.
    for sep in ["\v", "\f", "\x1c", "\x1d", "\x1e", "\x85", "\u2028", "\u2029", "\x1f", "\xa0"]:
        for text in ["[options]\ninstall_requires =\n    scipy<2" + sep + "numpy>=1\n",
                     "[options]\ninstall_requires =\n    numpy" + sep + ">=1.0\n",
                     "[options]\ninstall_requires = numpy" + sep + ">=1.0\n"]:
            cases.append(setuptools_answer(text))
    # The specifiers and names the kind's own tests try.
    for spec in CFG_FIXED:
        cases.append(setuptools_answer("[options]\ninstall_requires = numpy" + spec + "\n"))
    for text in ["[options]\ninstall_requires =\n    -e\n    numpy>=1\n", "[options]\ninstall_requires = _a; numpy>=1\n",
                 "[options]\ninstall_requires = numpy>=1; a.\n"]:
        cases.append(setuptools_answer(text))
    # Whole requirements, one a line: a name, extras, a specifier or a URL,
    # a marker and a comment, as packaging's grammar and setuptools'
    # drop_comment take or refuse them.
    for req in CFG_WHOLE:
        cases.append(setuptools_answer("[options]\ninstall_requires =\n    " + req + "\n"))
    for _ in range(600):
        req = cfg_requirement(rng)
        if rng.random() < 0.25:
            cases.append(setuptools_answer("[options.extras_require]\nfast =\n    scipy\n    " + req + "\n"))
        else:
            cases.append(setuptools_answer("[options]\ninstall_requires =\n    " + req + "\n"))
    write("setup-cfg.json", cases)


CFG_FIXED = [">=abc", "~=1", ">=1.0.*", ">=1.0+local", "==1.0rc1.*", "===a, >=1", ">=1 <2", "==1.0+", "~=1.*",
             "==1.0+local", "==1.*", "!=1.0.*", "~=1.2", ">=1.0RC1", "<=1-2", "===foo", ">= 1.0 , <2",
             ">=v1!2.0.post1.dev3", "==1.0+Ubuntu-1.2", ">1.0a", "<1.0.r", "<2,", "===a,>=1", ">=1.0preview"]
CFG_OPS = ["==", "!=", "<=", ">=", "<", ">", "~=", "===", "", "= "]
CFG_RELEASES = ["1", "1.2", "1.2.3", "v1.2", "1!2.0", "abc", "", "01.2"]
CFG_SUFFIXES = ["", "", "", "rc1", "a", "RC1", ".post1", "-1", ".dev0", "-dev", ".*", "+local", "+Ubuntu-1.2",
                ".r", "c", "_beta_2", ".post", "+", ".*.1", "rc1.*", "+local.*"]


CFG_WHOLE = ["numpy>=1; bogus", "numpy>=1;", "numpy>=1 ; python_version", "numpy>=1; os_name == 'nt' and",
             "numpy>=1; (python_version>'3'", "numpy>=1; python_version>'3' python_version",
             "numpy>=1,<2 ;python_version>'3';os_name=='a'", "numpy[x,]>=1", "numpy[,x]>=1", "numpy[x y]>=1",
             "numpy[-x]>=1", "numpy[x-]>=1", "numpy[x;y]>=1", "numpy(>=1", "numpy (>=1", "numpy>=1 # c", "numpy>=1 #c",
             "numpy>=1#c", "numpy>=1.0po\u017ft1", "numpy==1.0+\u212a", "numpy[x]>=1", "numpy[]>=1", "numpy [x] >=1",
             "numpy[x.y_z]>=1", "numpy( >=1 , <2 )", "numpy(>=1);python_version>'3'",
             "numpy>=1; python_version >= \"3\" or (os_name=='a')", "numpy>=1; 'a' not in os_name",
             "numpy>=1; python_version in '3.8 3.9'", "numpy @ https://x/n.whl # c", "numpy_>=1",
             "numpy>=1; python_version > '3' andos_name=='a'", "numpy>=1; os_name == '\\x'", "numpy===a,>=b",
             "numpy>=1; " + "(" * 50 + "os_name=='a'" + ")" * 50, "numpy>=1; " + "(" * 51 + "os_name=='a'" + ")" * 51,
             "numpy>=1; " + "(" * 400 + "os_name=='a'" + ")" * 400, "numpy>=1; " + "(os_name=='a') and " * 60 + "os_name=='a'"]
CFG_NAMES = ["numpy", "numpy", "numpy", "NumPy", "numpy ", "numpy_", "numpy-", "num.py", "scipy"]
CFG_EXTRAS = ["", "", "", "[x]", "[]", "[x,]", "[,x]", "[x y]", "[-x]", "[x-]", "[x, y]", "[ x ]", "[x", "[x;y]", "[x]]",
              " [x] "]
CFG_SPECS = ["", "", ">=1", " >=1", ">=1,<2", "(>=1)", " (>=1,<2)", "(>=1", ">=1)", "( >=1 , <2 )", "()", " ()",
             "((>=1))", "==1.0+\u212a", ">=1.0po\u017ft1", "===a", "(===a,>=1)", ">=1,", ">=1 , <2", "~=1.2"]
CFG_MARKERS = ["", "", "", ";", "; bogus", "; python_version>'3'", ";python_version >= \"3.8\"",
               "; os_name == 'nt' and", "; extra == 'x'", "; (python_version>'3'", "; python_version>'3')",
               "; (os_name=='a' or extra=='b') and python_version<'4'", "; 'a' not in os_name",
               "; 'a' notin os_name", "; 'a' not\tin os_name", "; platform.machine == 'x'", "; Python_version>'3'",
               "; python_version>'3' python_version", "; python_version > '3' andos_name=='a'",
               "; os_name=='a'and os_name=='b'", "; os_name == 'a\\\\b'", "; os_name == \"a'b\"", "; os_name == 'a",
               "; extras == 'x'", "; dependency_groups == 'x'", "; implementation_name == 'x'",
               "; sys.platform ~= 'x'", "; os_name === 'x'", "; python_version in '3.8 3.9'", "; ((os_name=='a'))",
               "; os_name == 'a' or", "; os_name == 'a' OR os_name == 'b'", "; os_name <> 'a'", "; os_name == '\u00e9'"]
CFG_TAILS = ["", "", "", " # c", " #c", "#c", "  # c", "\t# c"]


def cfg_requirement(rng):
    head = rng.choice(CFG_NAMES) + rng.choice(CFG_EXTRAS)
    if rng.random() < 0.15:
        body = rng.choice([" @ https://x/n.whl", "@https://x/n.whl", " @ ", " @ https://x/n.whl;"]) + rng.choice(["", " "])
    else:
        body = rng.choice(CFG_SPECS)
    return head + body + rng.choice(CFG_MARKERS) + rng.choice(CFG_TAILS)


def cfg_clause(rng):
    return rng.choice(CFG_OPS) + rng.choice(["", "", " "]) + rng.choice(CFG_RELEASES) + rng.choice(CFG_SUFFIXES)


def setuptools_answer(text):
    """What setuptools' Distribution reads in the setup.cfg text."""
    from setuptools.dist import Distribution

    case = {"file": text}
    with tempfile.TemporaryDirectory() as d:
        p = os.path.join(d, "setup.cfg")
        with open(p, "w", encoding="utf-8") as f:
            f.write(text)
        cwd = os.getcwd()
        os.chdir(d)
        try:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                dist = Distribution()
                dist.parse_config_files(filenames=[p])
            case["install_requires"] = [str(r) for r in (dist.install_requires or [])]
            case["extras_require"] = {k: [str(r) for r in v] for k, v in (dist.extras_require or {}).items()}
        except Exception as e:  # noqa: BLE001
            case["refused"] = type(e).__name__
        finally:
            os.chdir(cwd)
    return case


# pixi's lock: the packages rattler_lock reads.

CONDA_URLS = [
    "https://conda.anaconda.org/conda-forge/linux-64/numpy-1.26.4-py312h8753938_0.conda",
    "https://conda.anaconda.org/conda-forge/noarch/scipy-1.13.1-pyhd8ed1ab_0.tar.bz2",
    "https://conda.anaconda.org/conda-forge/linux-64/tzdata-2024a-h0c530f3_0.conda",
    "https://conda.anaconda.org/conda-forge/linux-64/python-dateutil-2.9.0.post0-pyhd8ed1ab_0.conda",
    "https://conda.anaconda.org/conda-forge/linux-64/ld_impl_linux-64-2.46.1-default_hbd61a6d_103.conda",
]


def pixi_locks(rng):
    cases = []
    for _ in range(300):
        version = rng.choice([6, 7, 7, 7, 5, 8])
        pkgs, refs = [], []
        for url in rng.sample(CONDA_URLS, rng.randint(0, 3)):
            entry = ["- conda: " + url, "  sha256: " + "0" * 64, "  md5: " + "0" * 32]
            r = rng.random()
            if r < 0.15:
                entry.append("  name: numpy-base")
            elif r < 0.3:
                entry.append("  version: 1.26.4.1")
            pkgs += entry
            refs.append("      - conda: " + url)
        if rng.random() < 0.5:
            v = rng.choice(["2.31.0", "'3.7'", "1.0rc1"])
            url = "https://files.pythonhosted.org/packages/x/" + rng.choice(["requests", "NumPy"]) + "-2.31.0-py3-none-any.whl"
            pkgs += ["- pypi: " + url, "  name: " + rng.choice(["requests", "numpy", "NumPy"]), "  version: " + v, "  sha256: " + "0" * 64]
            refs.append("      - pypi: " + url)
        lines = ["version: " + str(version)]
        if version >= 7:
            lines += ["platforms:", "- name: linux-64"]
        lines += ["environments:", "  default:", "    channels:", "    - url: https://conda.anaconda.org/conda-forge/", "    packages:", "      linux-64:"] + refs + ["packages:"] + pkgs
        if not pkgs:
            lines[-1] = "packages: []"
        if not refs:
            lines[lines.index("      linux-64:")] = "      linux-64: []"
        cases.append(pixi_answer("\n".join(lines) + "\n"))
    # A PyPI entry's version, which rattler holds to PEP 440.
    url = "https://files.pythonhosted.org/packages/x/numpy-1.0.tar.gz"
    for v in PIXI_PYPI_VERSIONS:
        lines = ["version: 6", "environments:", "  default:", "    channels:", "    - url: https://conda.anaconda.org/conda-forge/",
                 "    packages:", "      linux-64:", "      - pypi: " + url, "packages:", "- pypi: " + url, "  name: numpy",
                 "  version: " + v, "  sha256: " + "0" * 64]
        cases.append(pixi_answer("\n".join(lines) + "\n"))
    write("pixi-lock.json", cases)


PIXI_PYPI_VERSIONS = ["yes", "on", "no", "1:20", "1.2e", "'1,2'", "1 2", "'1.0'", "1.0.post1", "1!2.0", "2.1.0+cu121",
                      "1.0a1", "1.0.dev0", "1.0rc1.post2.dev3", "abc", "1.0+", "1.0-", "'1.0 '", "1..0", "1.0+a..b"]


def pixi_answer(text):
    """What rattler_lock reads in the pixi.lock text."""
    import rattler

    case = {"file": text}
    with tempfile.TemporaryDirectory() as d:
        p = os.path.join(d, "pixi.lock")
        with open(p, "w") as f:
            f.write(text)
        try:
            lock = rattler.LockFile.from_path(p)
            got = []
            envs = lock.environments()
            for env in (envs.values() if hasattr(envs, "values") else [e for _, e in envs]):
                for ps in env.packages_by_platform().values():
                    for pk in ps:
                        name = getattr(pk.name, "source", pk.name)
                        got.append([str(name), str(pk.version)])
            case["packages"] = sorted(got)
        except Exception as e:  # noqa: BLE001
            case["refused"] = str(e)[:200]
    return case


def main():
    import conda

    if conda.__version__ != CONDA:
        sys.exit(f"conda is {conda.__version__}, not {CONDA}: run in the image the header names")
    for name, f, seed in [("matchspec", matchspecs, 1), ("pipfile", pipfiles, 2), ("pipfile-lock", pipfile_locks, 3),
                          ("environment", environments, 4), ("pdm-lock", pdm_locks, 5), ("setup-cfg", setup_cfgs, 6),
                          ("pixi-lock", pixi_locks, 7)]:
        if len(sys.argv) > 2 and name not in sys.argv[2:]:
            continue
        f(random.Random(seed))
        print("wrote", name, file=sys.stderr)


main()
