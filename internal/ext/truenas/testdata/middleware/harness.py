"""Decide query filters and options as the TrueNAS middleware does.

Usage: python3 -I harness.py <dir>, where <dir> holds filters.py, options.py
and filter_ops.py of src/middlewared/middlewared/api/base/validators/ at the
tag TestTheMiddlewaresValidatorAgrees pins, and ejson.py of
github.com/truenas/api_client's truenas_api_client/ at the same tag. It runs
only under CPython 3.13, whose datetime.fromisoformat isoformat.go ports,
and refuses any other. Each line of stdin is a JSON
object whose "filters" and "options" are the JSON text of a query's two
params, or null where the entry leaves one out; each line of stdout is "ok"
or "no" and why.

The middleware reads a request with ejson.loads (utils/limits.py:76), whose
object_hook decodes the tagged objects such as {"$date": ms} or refuses the
request, so the filters and options are read with it here too.

The validators run as the tag writes them, imported as a package so that
filters.py finds filter_ops.py; the package's own __init__.py, which imports
the rest of the middleware, is not run. Before them the middleware validates
the params against the QueryArgs model of api/v27_0_0/common.py, which
pydantic decides and this image does not carry. The model's fields are
applied here instead, as BaseModel's model_config (api/base/model.py:216-221)
makes pydantic hold them: strict types, no key the model does not name, and
no string of more than 1024 characters or with a lone surrogate, which
pydantic cannot read, where the model types one as str.
filters is a bare list, so its members are not typed. Then validate_filters
runs on the filters, and validate_options on the options with the model's
defaults filled in, as its model_validator passes model_dump().
"""

import importlib
import importlib.util
import json
import os
import sys
import types

MAX_STR = 1024


def strict_str(v):
    if type(v) is not str or len(v) > MAX_STR:
        return False
    try:
        v.encode()
    except UnicodeEncodeError:
        return False
    return True


def strict_bool(v):
    return type(v) is bool


def strict_int(v):
    return type(v) is int


# The fields of QueryOptions (common.py), each with the check of its type.
FIELDS = {
    "extra": lambda v: type(v) is dict,
    "order_by": lambda v: type(v) is list and all(strict_str(o) for o in v),
    "select": lambda v: type(v) is list and all(strict_str(s) or type(s) is list for s in v),
    "count": strict_bool,
    "get": strict_bool,
    "offset": strict_int,
    "limit": strict_int,
    "force_sql_filters": strict_bool,
}

DEFAULTS = {
    "extra": {},
    "order_by": [],
    "select": [],
    "count": False,
    "get": False,
    "offset": 0,
    "limit": 0,
    "force_sql_filters": False,
}


def load(src):
    pkg = types.ModuleType("validators")
    pkg.__path__ = [src]
    sys.modules["validators"] = pkg
    spec = importlib.util.spec_from_file_location("ejson", os.path.join(src, "ejson.py"))
    ejson = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(ejson)
    return importlib.import_module("validators.filters"), importlib.import_module("validators.options"), ejson


def decide(case, filters_py, options_py, ejson):
    filters = [] if case["filters"] is None else ejson.loads(case["filters"])
    if type(filters) is not list:
        raise TypeError("filters: Input should be a valid list")
    filters_py.validate_filters(filters)

    options = {} if case["options"] is None else ejson.loads(case["options"])
    if type(options) is not dict:
        raise TypeError("options: Input should be a valid dictionary")
    for key, value in options.items():
        if key not in FIELDS:
            raise TypeError(f"options.{key}: Extra inputs are not permitted")
        if not FIELDS[key](value):
            raise TypeError(f"options.{key}: not of its type")
    options_py.validate_options({**DEFAULTS, **options})


def main():
    if sys.version_info[:2] != (3, 13):
        sys.exit(f"python3 is {sys.version.split()[0]}, not 3.13, whose datetime.fromisoformat isoformat.go ports")
    filters_py, options_py, ejson = load(sys.argv[1])
    out = []
    for line in sys.stdin:
        try:
            decide(json.loads(line), filters_py, options_py, ejson)
            out.append("ok")
        except Exception as e:  # any exception refuses the call, as the middleware answers it with an error
            why = str(e).splitlines()[0][:200] if str(e) else ""
            out.append("no " + type(e).__name__ + ": " + ascii(why))
    sys.stdout.write("\n".join(out) + "\n")


main()
