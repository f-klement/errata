# The cfn-lint oracle: in python:3.13-slim, after pip install cfn-lint, python
# probe.py in a directory holding keys.txt writes cfn-lint.jsonl: each text,
# and the type and str() of the key cfn-lint's own decoder makes of a plain
# key of it in a template's Mappings.
import json
from importlib.metadata import version
from cfnlint.decode import decode_str

print(json.dumps(['#cfn-lint', version('cfn-lint')]))
for t in open('keys.txt').read().split('\n'):
    if not t:
        continue
    doc = 'Mappings:\n  M:\n    ' + t + ':\n      v: x\nResources:\n  R:\n    Type: AWS::SNS::Topic\n'
    try:
        tpl, errs = decode_str(doc)
        if tpl is None:
            print(json.dumps([t, 'ERROR', str(errs[0].message)[:80] if errs else '']))
            continue
        (k,) = tpl['Mappings']['M'].keys()
        print(json.dumps([t, type(k).__name__, str(k)]))
    except Exception as e:
        print(json.dumps([t, 'ERROR', type(e).__name__]))
