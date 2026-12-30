package pyframework

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzSpecs are a spec of each framework and mode the kind reads, each
// naming the setting NAME or a field name, with the second file as
// context.
var fuzzSpecs = []map[string]any{
	{"framework": "django", "path": "NAME"},
	{"framework": "flask", "class": "C", "path": "NAME"},
	{"framework": "flask", "path": "NAME"},
	{"framework": "pydantic", "class": "C", "path": "name"},
	{"framework": "celery", "path": "broker_read_url"},
	{"framework": "celery", "namespace": "CELERY", "path": "timezone"},
}

// The reader takes any module and any module it imports, and every value
// it gives errata takes (ext), lies on a line of a file the request sent,
// and is literal or not without a panic, whatever the bytes. The second
// file stands as base.py, which a star import or an env_file names.
func FuzzExtract(f *testing.F) {
	f.Add(uint8(0), []byte("from .base import *\nNAME = os.environ.get('X', 'd')\n"), []byte("NAME = 1\n__all__ = ['NAME']\n"))
	f.Add(uint8(1), []byte("class B:\n    NAME = {'a': [1, 2]}\nclass C(B, object):\n    @property\n    def X(self):\n        return 1\n"), []byte(""))
	f.Add(uint8(2), []byte("from flask import Flask\napp = Flask(__name__)\napp.config.from_mapping(\n    NAME='x',\n)\nif x:\n    app.config['NAME'] = 2\n"), []byte(""))
	f.Add(uint8(3), []byte("from pydantic_settings import BaseSettings\nclass C(BaseSettings):\n    model_config = {'env_file': 'base.py', 'env_prefix': 'A_'}\n    name: str = Field('x', alias='N')\n"), []byte("A_NAME=1\nN='two'\n"))
	f.Add(uint8(4), []byte("from celery import Celery\napp = Celery('p', broker='b')\napp.conf.broker_read_url = None\napp.conf['x'] = 1\n"), []byte(""))
	f.Add(uint8(5), []byte("TIME_ZONE = 'UTC'\nCELERY_TIMEZONE = env('TZ', default='UTC')\n"), []byte(""))
	f.Fuzz(func(t *testing.T, which uint8, entry, other []byte) {
		raw := fuzzSpecs[int(which)%len(fuzzSpecs)]
		raw["context"] = []string{"base.py"}
		spec, _ := json.Marshal(raw)
		files := []wire.File{{Path: "settings.py", Data: entry}, {Path: "base.py", Data: other}}
		reply := ext.Extract(t, string(spec), files...)
		for _, v := range reply.Values {
			lines := 0 // as errata counts them, a lone CR ending one too
			for _, fl := range files {
				if fl.Path == v.File {
					lines = core.LineOf(fl.Data, len(fl.Data))
				}
			}
			if v.Line < 1 || v.Line > lines {
				t.Fatalf("the value %q is at %s:%d, which is no line of a file the request sent", *v.Text, v.File, v.Line)
			}
		}
	})
}
