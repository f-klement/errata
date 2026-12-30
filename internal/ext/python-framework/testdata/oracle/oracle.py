"""The python-framework oracle: a seeded generator writes settings trees for
Django, Flask, pydantic-settings and Celery, and each framework says what it
takes for one setting of each tree, in a forked process with the environment
cleared (unset) and again with every variable the tree names set (set).

    python -I oracle.py SEED CASES [JOBS] > corpus.jsonl
    python -I oracle.py tables > celery-names.json

It prints one line of JSON a case. requirements.txt pins each framework at
the release the plugin reads; the oracle refuses to run with another. CI
never runs it: the corpus it writes is committed (oracle_test.go).
"""

import concurrent.futures
import importlib
import importlib.metadata
import io
import json
import multiprocessing
import os
import random
import signal
import sys
import tempfile
import contextlib
import warnings

HERE = os.path.dirname(os.path.abspath(__file__))


def pins():
    out = {}
    with open(os.path.join(HERE, "requirements.txt"), encoding="utf-8") as f:
        for line in f:
            line = line.split("#")[0].strip()
            if line:
                name, version = line.split("==")
                out[name] = version
    return out


def check_pins():
    for name, version in pins().items():
        have = importlib.metadata.version(name)
        if have != version:
            sys.exit(f"oracle: {name} is {have}, and requirements.txt pins {version}")


# ---------------------------------------------------------------- values


def text_of(v):
    """A value as the plugin writes a literal's text."""
    if v is None:
        return "None"
    if isinstance(v, bool):
        return "True" if v else "False"
    if isinstance(v, (int, float)):
        return repr(v)
    if isinstance(v, str):
        return v
    return "\x00" + type(v).__name__


def select(v, path):
    """The values path (a list of steps) selects in v, as text."""
    vals = [v]
    for step in path:
        nxt = []
        for x in vals:
            if step == "*":
                if isinstance(x, (list, tuple)):
                    nxt.extend(x)
                elif isinstance(x, dict):
                    nxt.extend(x.values())
                else:
                    raise LookupError("star on a scalar")
            elif isinstance(step, int):
                if not isinstance(x, (list, tuple)) or step >= len(x):
                    raise LookupError("no item")
                nxt.append(x[step])
            else:
                if not isinstance(x, dict) or step not in x:
                    raise LookupError("no key")
                nxt.append(x[step])
        vals = nxt
    return [text_of(x) for x in vals]


def path_text(name, path):
    out = name
    for step in path:
        if step == "*":
            out += "[*]"
        elif isinstance(step, int):
            out += "[%d]" % step
        else:
            out += "." + step
    return out


# ------------------------------------------------------------- generator


class Gen:
    def __init__(self, rnd):
        self.r = rnd
        self.vars = {}  # env variable -> the text run "set" gives it
        self.lists = set()  # names whose last assignment so far is a list

    def pick(self, xs):
        return self.r.choice(xs)

    def word(self):
        return self.pick(["a", "b", "prod", "db", "x-1", "redis://h:6379/0", "", "UTC", "json"])

    def var(self, kind="str"):
        names = ["APP_DEBUG", "DB_PORT", "DB_HOST", "SECRET", "ALLOWED", "REDIS", "MODE", "NAME"]
        if kind == "int":
            names = ["WORKERS", "PORT_NUMBER"]
        name = self.pick(names)
        self.vars.setdefault(name, {"str": "zz-" + name.lower(), "int": "7777", "bool": "true"}[kind])
        return name

    def scalar(self, kinds=("str", "int", "bool", "none")):
        k = self.pick(kinds)
        if k == "str":
            return repr(self.word())
        if k == "int":
            return str(self.pick([0, 1, 8000, 5432, 25]))
        if k == "bool":
            return self.pick(["True", "False"])
        return "None"

    def literal(self, depth=0):
        k = self.pick(["s", "s", "s", "list", "dict"] if depth < 2 else ["s"])
        if k == "s":
            return self.scalar()
        if k == "list":
            return "[" + ", ".join(self.scalar(("str",)) for _ in range(self.r.randint(0, 3))) + "]"
        keys = self.r.sample(["default", "PORT", "HOST", "ENGINE", "BACKEND", "OPTIONS"], self.r.randint(1, 3))
        return "{" + ", ".join("%r: %s" % (k, self.value(depth + 1)) for k in keys) + "}"

    def env_read(self, environ):
        v = self.var()
        d = self.scalar(("str", "int", "bool", "none"))
        if self.r.random() < 0.03:
            return "os.environ[%r]" % v  # stops the program while v is unset
        forms = ["os.environ.get(%r, %s)" % (v, d), "os.getenv(%r, %s)" % (v, d), "os.getenv(%r)" % v,
                 "os.environ.get(%r, default=%s)" % (v, d), "int(os.getenv(%r, '1'))" % self.var("int")]
        if environ:
            forms += ["env(%r, default=%s)" % (v, d), "env.str(%r, default=%s)" % (v, d), "env.bool(%r, default=False)" % v,
                      "env.int(%r, default=%s)" % (self.var("int"), self.scalar(("int",))), "env.list(%r, default=[])" % v,
                      "env.url(%r, default='http://h')" % v, "env(%r, default='$OTHER')" % v]
        return self.pick(forms)

    def value(self, depth=0, environ=False):
        if self.r.random() < 0.25:
            return self.env_read(environ)
        if self.r.random() < 0.05:
            return self.pick(["len('ab')", "'a' + 'b'", "1 if True else 2", "[x for x in 'ab']"])
        return self.literal(depth)


DJANGO_NAMES = ["DEBUG", "ALLOWED_HOSTS", "INSTALLED_APPS", "DATABASES", "CACHES", "TIME_ZONE", "SITE_NAME"]
DJANGO_PATHS = {"DEBUG": [[]], "ALLOWED_HOSTS": [["*"], [0]], "INSTALLED_APPS": [["*"]], "TIME_ZONE": [[]], "SITE_NAME": [[]],
                "DATABASES": [["default", "PORT"], ["default", "HOST"], ["default", "ENGINE"], ["default"]],
                "CACHES": [["default", "BACKEND"], ["default", "*"]]}


def module_text(g, names, star=None, environ=False, decoy=True):
    """A settings module: a header, then statements over names, with the
    star import at a random place."""
    head = ["import os"]
    if environ:
        head += ["import environ", "env = environ.Env()" if g.r.random() < 0.8 else "env = environ.Env(DEBUG=(bool, False))"]
    body = []
    for _ in range(g.r.randint(1, 6)):
        n = g.pick(names)
        form = g.r.random()
        if 0.65 <= form < 0.77 and n not in g.lists:
            form = 0  # += and append on a name that holds no list stop the program
        if form < 0.65:
            v = g.value(environ=environ)
            if n == "TIME_ZONE" and g.r.random() < 0.9:
                v = g.pick(["'UTC'", "'Europe/Rome'", "None", "env.str('TZ', default='UTC')" if environ else "os.getenv('TZ', 'UTC')"])
                if "TZ" in v:
                    g.vars["TZ"] = "Asia/Tokyo"
            if n in ("ALLOWED_HOSTS", "INSTALLED_APPS") and g.r.random() < 0.97:
                v = g.pick(["[%s]" % g.scalar(("str",)), "[]", "['a', 'b']", "env.list(%r, default=['h'])" % g.var() if environ else "['h']"])
            body.append("%s = %s" % (n, v))
            if v.startswith("["):
                g.lists.add(n)
            else:
                g.lists.discard(n)
        elif form < 0.72:
            body.append("%s += [%s]" % (n, g.scalar(("str",))))
        elif form < 0.77:
            body.append("%s.append(%s)" % (n, g.scalar(("str",))))
        elif form < 0.82:
            body.append("if os.getenv('X'):\n    %s = %s" % (n, g.literal()))
        elif form < 0.86:
            body.append("%s, _Z = %s, 1" % (n, g.literal()))
        elif form < 0.9:
            body.append("# %s = 'commented'" % n)
        elif form < 0.93:
            body.append("NOTE = 'from .base import *  %s = 1'" % n)
        elif form < 0.96:
            body.append("_%s = %s" % (n, g.literal()))
        else:
            body.append("def f():\n    global %s\n    %s = 1" % (n, n))
    if star:
        body.insert(g.r.randint(0, len(body)), star)
    if g.r.random() < 0.04:
        body.append("try:\n    from .local import *\nexcept ImportError:\n    pass")
    return "\n".join(head + body) + "\n"


def gen_django(g):
    pkg = g.pick(["proj/settings", "config/settings", "mysite/conf"])
    files, entry = {}, pkg + "/production.py"
    environ = g.r.random() < 0.4
    files[pkg + "/__init__.py"] = ""
    layers = g.r.randint(1, 3)
    if layers >= 3:
        files[pkg + "/common.py"] = module_text(g, DJANGO_NAMES, environ=environ)
    if layers >= 2:
        files[pkg + "/base.py"] = module_text(g, DJANGO_NAMES, star="from .common import *" if layers >= 3 else None, environ=environ)
        star = g.pick(["from .base import *", "from %s.base import *" % pkg.replace("/", ".")])
    else:
        star = None
    files[entry] = module_text(g, DJANGO_NAMES, star=star, environ=environ)
    name = g.pick(DJANGO_NAMES)
    path = g.pick(DJANGO_PATHS[name])
    module = entry[:-3].replace("/", ".")
    return {"framework": "django", "entry": entry, "files": files, "name": name, "path": path, "module": module}


FLASK_NAMES = ["DEBUG", "TESTING", "SQLALCHEMY_DATABASE_URI", "SECRET_KEY", "MAIL_PORT"]


def gen_flask_class(g):
    classes = []
    lines = ["import os", ""]
    for i in range(g.r.randint(1, 4)):
        name = ["Config", "DevelopmentConfig", "ProductionConfig", "TestingConfig"][i]
        bases = g.r.sample(classes, min(len(classes), g.r.randint(0, 2))) if classes else []
        lines.append("class %s(%s):" % (name, ", ".join(bases) or "object"))
        members = []
        for _ in range(g.r.randint(0, 4)):
            n = g.pick(FLASK_NAMES + ["lower_name"])
            f = g.r.random()
            if f < 0.75:
                members.append("    %s = %s" % (n, g.value()))
            elif f < 0.85:
                members.append("    @property\n    def %s(self):\n        return 1" % n)
            else:
                members.append("    def method(self):\n        self.%s = 2" % n)
        lines += members or ["    pass"]
        lines.append("")
        classes.append(name)
    cls = g.pick(classes)
    name = g.pick(FLASK_NAMES)
    return {"framework": "flask", "entry": "app/config.py", "files": {"app/__init__.py": "", "app/config.py": "\n".join(lines)},
            "name": name, "path": [], "class": cls, "module": "app.config"}


APP_KEYS = ["DATABASE", "UPLOAD_DIR", "MAIL_HOST", "API_URL"]


def gen_flask_app(g):
    lines = ["import os", "from flask import Flask", "", "app = Flask(__name__)"]
    for _ in range(g.r.randint(1, 5)):
        k = g.pick(APP_KEYS)
        f = g.r.random()
        if f < 0.3:
            lines.append("app.config.from_mapping(%s)" % ", ".join("%s=%s" % (x, g.value()) for x in g.r.sample(APP_KEYS, 2)))
        elif f < 0.45:
            lines.append("app.config.update({%r: %s})" % (k, g.value()))
        elif f < 0.7:
            lines.append("app.config[%r] = %s" % (k, g.value()))
        elif f < 0.8:
            lines.append("if os.getenv('X'):\n    app.config[%r] = %s" % (k, g.literal()))
        elif f < 0.88:
            lines.append("app.config.from_pyfile('missing.cfg', silent=True)")
        else:
            lines.append("app.config.from_mapping(\n    %s=%s,\n)" % (k, g.value()))
    return {"framework": "flask", "entry": "app/__init__.py", "files": {"app/__init__.py": "\n".join(lines) + "\n"},
            "name": g.pick(APP_KEYS), "path": [], "module": "app", "app": True}


PYD_FIELDS = [("port", "int"), ("name", "str"), ("debug", "bool"), ("hosts", "list[str]"), ("url", "Optional[str]")]


def pyd_default(g, typ):
    if typ == "int":
        return str(g.pick([0, 8000, 5432]))
    if typ == "bool":
        return g.pick(["True", "False"])
    if typ == "list[str]":
        return g.pick(["[]", "['a', 'b']"])
    return g.pick(["'a'", "'prod'", "None" if typ.startswith("Optional") else "'x'"])


def gen_pydantic(g):
    prefix = g.pick(["", "APP_", "my_"])
    env_file = g.pick([None, ".env", (".env", ".env.prod")])
    case = g.pick([None, True, False])
    cfg = []
    if prefix:
        cfg.append("env_prefix=%r" % prefix)
    if env_file:
        cfg.append("env_file=%r" % (env_file,))
    if case is not None:
        cfg.append("case_sensitive=%s" % case)
    lines = ["from typing import Optional", "from pydantic import Field", "from pydantic_settings import BaseSettings, SettingsConfigDict", ""]
    lines.append("class Settings(BaseSettings):")
    style = g.r.random()
    if style < 0.6:
        lines.append("    model_config = SettingsConfigDict(%s)" % ", ".join(cfg))
    elif style < 0.8:
        lines.append("    model_config = {%s}" % ", ".join("%r: %s" % tuple(c.split("=", 1)) for c in cfg))
    elif cfg:
        lines.append("    class Config:")
        lines += ["        " + c.replace("=", " = ", 1) for c in cfg]
    fields = g.r.sample(PYD_FIELDS, g.r.randint(1, len(PYD_FIELDS)))
    for fname, typ in fields:
        f = g.r.random()
        if f < 0.55:
            lines.append("    %s: %s = %s" % (fname, typ, pyd_default(g, typ)))
        elif f < 0.7:
            lines.append("    %s: %s = Field(%s)" % (fname, typ, pyd_default(g, typ)))
        elif f < 0.78:
            lines.append("    %s: %s = Field(default=%s, alias=%r)" % (fname, typ, pyd_default(g, typ), fname.upper() + "_ALIAS"))
        elif f < 0.85:
            lines.append("    %s: %s = Field(default_factory=lambda: %s)" % (fname, typ, pyd_default(g, typ)))
        else:
            lines.append("    %s: %s" % (fname, typ))
    sub = g.r.random() < 0.3
    if sub:
        lines += ["", "class Prod(Settings):"]
        fname, typ = g.pick(fields)
        lines.append("    %s: %s = %s" % (fname, typ, pyd_default(g, typ)))
    files = {"app/__init__.py": "", "app/config.py": "\n".join(lines) + "\n"}
    for f in ([env_file] if isinstance(env_file, str) else list(env_file or [])):
        if g.r.random() < 0.7:
            fname, typ = g.pick(fields)
            key = g.pick([prefix + fname, (prefix + fname).upper(), fname.upper() + "_ALIAS"])
            val = {"int": "9001", "bool": "true", "list[str]": '["e"]'}.get(typ, "from-dotenv")
            files[f] = "%s=%s\n" % (key, val)
    name, typ = g.pick(fields)
    envs = {}
    for fname, typ2 in fields:
        val = {"int": "7777", "bool": "true", "list[str]": '["zz"]'}.get(typ2, "zz-" + fname)
        for key in {prefix + fname, (prefix + fname).upper(), fname.upper() + "_ALIAS"}:
            envs[key] = val
    g.vars.update(envs)
    return {"framework": "pydantic", "entry": "app/config.py", "files": files, "name": name, "path": [],
            "class": "Prod" if sub else "Settings", "module": "app.config"}


CELERY_NAMES = ["broker_url", "result_backend", "task_serializer", "timezone", "broker_read_url",
                "task_default_queue", "task_default_exchange", "worker_concurrency", "include"]
CELERY_OLD = {"broker_url": "BROKER_URL", "result_backend": "CELERY_RESULT_BACKEND", "task_serializer": "CELERY_TASK_SERIALIZER",
              "timezone": "CELERY_TIMEZONE", "broker_read_url": "BROKER_READ_URL", "task_default_queue": "CELERY_DEFAULT_QUEUE",
              "task_default_exchange": "CELERY_DEFAULT_EXCHANGE", "worker_concurrency": "CELERYD_CONCURRENCY", "include": "CELERY_INCLUDE"}


def celery_value(g, key):
    if key == "timezone":
        return g.pick(["'UTC'", "'Europe/Rome'", "None"])
    if key in ("worker_concurrency",):
        return g.pick(["2", "8", "None"])
    if key == "include":
        return g.pick(["['a.tasks']", "[]"])
    if g.r.random() < 0.2:
        return g.env_read(False)
    return g.pick(["'redis://h'", "'amqp://'", "'json'", "'UTC'", "'q'", "None", "''"])


def gen_celery(g):
    g.vars.update({"CELERY_BROKER_URL": "zz-broker", "CELERY_RESULT_BACKEND": "zz-backend", "CELERY_BROKER_READ_URL": "zz-read"})
    mode = g.pick(["module", "module", "namespace", "app"])
    name = g.pick(CELERY_NAMES)
    lines = ["import os"]
    if mode == "module":
        for _ in range(g.r.randint(1, 5)):
            k = g.pick(CELERY_NAMES)
            k = CELERY_OLD[k] if g.r.random() < 0.3 else k
            lines.append("%s = %s" % (k, celery_value(g, next((n for n, o in CELERY_OLD.items() if k in (n, o)), k))))
        return {"framework": "celery", "entry": "celeryconfig.py", "files": {"celeryconfig.py": "\n".join(lines) + "\n"},
                "name": name, "path": [], "module": "celeryconfig", "mode": mode}
    if mode == "namespace":
        for _ in range(g.r.randint(1, 5)):
            k = g.pick(CELERY_NAMES)
            key = g.pick(["CELERY_" + k.upper(), CELERY_OLD[k], k, "TIME_ZONE"])
            lines.append("%s = %s" % (key, celery_value(g, "timezone" if key == "TIME_ZONE" else k)))
        return {"framework": "celery", "entry": "proj/settings.py", "files": {"proj/__init__.py": "", "proj/settings.py": "\n".join(lines) + "\n"},
                "name": name, "path": [], "module": "proj.settings", "mode": mode, "namespace": "CELERY"}
    lines += ["from celery import Celery", "", "app = Celery('proj'%s)" % g.pick(["", ", broker='redis://ctor'", ", backend='rpc://ctor', broker=None"])]
    for _ in range(g.r.randint(1, 4)):
        k = g.pick(CELERY_NAMES)
        f = g.r.random()
        if f < 0.4:
            lines.append("app.conf.update(%s=%s)" % (k, celery_value(g, k)))
        elif f < 0.7:
            lines.append("app.conf.%s = %s" % (k, celery_value(g, k)))
        elif f < 0.85:
            lines.append("app.conf[%r] = %s" % (k, celery_value(g, k)))
        else:
            lines.append("app.config_from_object('missing_module_x', silent=True)")
    return {"framework": "celery", "entry": "proj/celery_app.py", "files": {"proj/__init__.py": "", "proj/celery_app.py": "\n".join(lines) + "\n"},
            "name": name, "path": [], "module": "proj.celery_app", "mode": mode}


GENERATORS = [gen_django, gen_django, gen_flask_class, gen_flask_app, gen_pydantic, gen_pydantic, gen_celery, gen_celery]


def generate(seed, count):
    rnd = random.Random(seed)
    for i in range(count):
        g = Gen(rnd)
        case = rnd.choice(GENERATORS)(g)
        case["case"] = "%s-%d-%04d" % (case["framework"], seed, i)
        case["env"] = dict(sorted(g.vars.items()))
        yield case


# ---------------------------------------------------------------- answers


SENTINEL = object()


def run(case, env):
    """What the framework takes for the case's setting, with env as the
    whole environment, as {"value": [...]} or {"unset": true} or
    {"error": "..."}; in a process of its own."""
    root = tempfile.mkdtemp()
    for p, text in case["files"].items():
        full = os.path.join(root, p)
        os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "w", encoding="utf-8") as f:
            f.write(text)
    os.chdir(root)
    sys.path.insert(0, root)
    os.environ.clear()
    os.environ.update(env)
    warnings.simplefilter("ignore")
    try:
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            v = globals()["answer_" + case["framework"]](case)
    except BaseException as e:  # noqa: BLE001 - a framework's refusal is an answer
        return {"error": type(e).__name__ + ": " + str(e)[:200]}
    if v is SENTINEL:
        return {"unset": True}
    default = False
    if isinstance(v, Taken):
        v, default = v.value, v.default
    try:
        return {"value": select(v, case["path"]), "default": default}
    except LookupError as e:
        return {"path": str(e)}


def answer_django(case):
    os.environ["DJANGO_SETTINGS_MODULE"] = case["module"]
    from django.conf import settings
    mod = importlib.import_module(case["module"])
    if not hasattr(mod, case["name"]):
        getattr(settings, "DEBUG")
        return SENTINEL
    return getattr(settings, case["name"])


def answer_flask(case):
    from flask import Flask
    mod = importlib.import_module(case["module"])
    if case.get("app"):
        cfg = mod.app.config
        return cfg[case["name"]] if case["name"] in cfg else SENTINEL
    cls = getattr(mod, case["class"])
    app = Flask("oracle")
    app.config.from_object(cls)
    if case["name"] not in [k for k in dir(cls) if k.isupper()]:
        return SENTINEL
    return app.config[case["name"]]


def answer_pydantic(case):
    mod = importlib.import_module(case["module"])
    obj = getattr(mod, case["class"])()
    return getattr(obj, case["name"])


def answer_celery(case):
    from celery import Celery
    if case["mode"] == "app":
        mod = importlib.import_module(case["module"])
        conf = mod.app.conf
    else:
        importlib.import_module(case["module"])  # its own error, not Celery's lazy AttributeError
        app = Celery("oracle", set_as_current=False)
        if case["mode"] == "namespace":
            os.environ["DJANGO_SETTINGS_MODULE"] = case["module"]
            import django
            django.setup()
            app.config_from_object("django.conf:settings", namespace="CELERY")
        else:
            app.config_from_object(case["module"])
        conf = app.conf
    v = getattr(conf, case["name"])
    bare = Celery("bare", set_as_current=False)
    return Taken(v, v == getattr(bare.conf, case["name"]))


class Taken:
    """A value a framework took, and whether it is its default."""

    def __init__(self, value, default):
        self.value, self.default = value, default


def answered(case):
    out = dict(case)
    out["unset"] = run_forked(case, {})
    out["set"] = run_forked(case, case["env"])
    return out


def run_forked(case, env):
    """run in a forked child, which a 60 s alarm ends."""
    r, w = os.pipe()
    pid = os.fork()
    if pid == 0:
        os.close(r)
        signal.alarm(60)
        try:
            out = run(case, env)
        except BaseException as e:  # noqa: BLE001
            out = {"error": "oracle: " + repr(e)[:200]}
        with os.fdopen(w, "w", encoding="utf-8") as f:
            f.write(json.dumps(out))
        os._exit(0)
    os.close(w)
    with os.fdopen(r, encoding="utf-8") as f:
        data = f.read()
    os.waitpid(pid, 0)
    return json.loads(data) if data else {"error": "the run ended without an answer"}


def tables():
    from celery.app import defaults as d
    return {"new": sorted(d.SETTING_KEYS), "to_old": d._TO_OLD_KEY}


def main():
    check_pins()
    if sys.argv[1] == "tables":
        print(json.dumps(tables(), sort_keys=True))
        return
    seed, count = int(sys.argv[1]), int(sys.argv[2])
    jobs = int(sys.argv[3]) if len(sys.argv) > 3 else 2
    cases = list(generate(seed, count))
    with concurrent.futures.ProcessPoolExecutor(jobs, mp_context=multiprocessing.get_context("spawn")) as pool:
        for out in pool.map(answered, cases, chunksize=8):
            print(json.dumps(out, sort_keys=True), flush=True)


if __name__ == "__main__":
    main()
