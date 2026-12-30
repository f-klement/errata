# The PyYAML and ruamel.yaml oracle: in python:3.13-slim, after pip install
# pyyaml ruamel.yaml, python probe.py in a directory holding keys.txt writes
# pyyaml.jsonl. Each row is a text, then the type and str() of the key
# PyYAML's safe_load, ruamel.yaml's safe loader and its round trip loader
# make of a plain key of that text.
import json, sys
import yaml
from ruamel.yaml import YAML
import ruamel.yaml as ry

def load_pyyaml(s):
    return yaml.safe_load(s)

def ruamel(typ):
    y = YAML(typ=typ, pure=True)
    return lambda s: y.load(s)

loaders = [('pyyaml', load_pyyaml), ('ruamel-safe', ruamel('safe')), ('ruamel-rt', ruamel('rt'))]
print(json.dumps(['#pyyaml', yaml.__version__, 'ruamel', ry.__version__]))
for t in open('keys.txt').read().split('\n'):
    if not t:
        continue
    row = [t]
    for name, load in loaders:
        try:
            d = load(t + ': 0\n')
            (k,) = d.keys()
            row += [type(k).__name__, str(k)]
        except Exception as e:
            row += ['ERROR', type(e).__name__]
    print(json.dumps(row))
