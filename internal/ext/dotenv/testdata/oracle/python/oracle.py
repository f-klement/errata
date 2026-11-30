"""The python oracle: it reads each file it is given as python-dotenv 1.0.1's
load_dotenv reads it, and prints one line of JSON for each: the keys it set,
sorted, each [key, value with no environment, value with the sentinel
environment] as the hex of its bytes, "none" for a key with no value, or why
python-dotenv refused the file or skipped a line of it.

    python -I oracle.py interpolate|raw FILE...

raw reads with interpolate=False. requirements.txt pins python-dotenv; the
oracle refuses to run with another. CI never runs it: the corpora it writes
are committed (oracle_test.go).
"""

import importlib.metadata
import json
import os
import sys

from dotenv.main import DotEnv
from dotenv.parser import parse_stream

PIN = "1.0.1"
POOL = ["A", "B", "Z", "K_1", "x.y", "FOO", "b", "1"]


def hexed(v):
    return "none" if v is None else v.encode("utf-8", "surrogatepass").hex()


def read(path, interpolate):
    return DotEnv(path, interpolate=interpolate, override=False).dict()


def main():
    got = importlib.metadata.version("python-dotenv")
    if got != PIN:
        sys.exit(f"python-dotenv is {got}, the corpora pin {PIN}")
    mode = sys.argv[1]
    if mode not in ("interpolate", "raw"):
        sys.exit("the mode is interpolate or raw")
    for path in sys.argv[2:]:
        result = {}
        try:
            with open(path, encoding="utf-8") as f:
                for b in parse_stream(f):
                    if b.error:
                        raise ValueError(f"skipped: {b.original.string!r}")
            os.environ.clear()
            bare = read(path, mode == "interpolate")
            os.environ.clear()
            for k in POOL:
                if k not in bare:
                    os.environ[k] = f"<{k}>"
            sentinel = read(path, mode == "interpolate")
            keys = sorted(bare)
            if keys:
                result["entries"] = [
                    [hexed(k), hexed(bare[k])] + ([hexed(sentinel[k])] if k in sentinel else [])
                    for k in keys
                ]
        except Exception as e:  # noqa: BLE001 every refusal is a result
            result["refused"] = str(e) or type(e).__name__
        os.environ.clear()
        print(json.dumps(result))


main()
