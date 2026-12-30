package pyframework

import "testing"

// configClasses is Flask's documented config pattern: a base class and
// classes that set some of its names again.
const configClasses = "import os\n\nclass Config(object):\n    DEBUG = False\n    TESTING = False\n    DATABASE_URI = 'sqlite://:memory:'\n    MAIL = {'host': 'h', 'port': 25}\n\n    @property\n    def SERVER(self):\n        return 'x'\n\n" +
	"class ProductionConfig(Config):\n    DATABASE_URI = os.environ.get('DATABASE_URI', 'mysql://user@localhost/foo')\n\nclass DevelopmentConfig(Config):\n    DEBUG = True\n\nclass Both(DevelopmentConfig, ProductionConfig):\n    pass\n"

// A Flask config class gives from_object's value: the member of the first
// class in Python's order that sets it, so a base two classes share comes
// after both. A name the classes set in code errata does not read is an
// error, a class Python refuses is one, and a name none sets is no value.
// Planted break: the bases' orders joined depth first in place of C3's
// merge, which gave Both Config's DATABASE_URI and read C, which Python
// refuses.
func TestFlaskReadsAConfigClassInMethodOrder(t *testing.T) {
	spec := func(class, path string) string {
		return `{"framework":"flask","class":"` + class + `","path":"` + path + `"}`
	}
	fs := []string{"app/config.py", configClasses}
	run(t, []expect{
		{spec("ProductionConfig", "DEBUG"), fs, []string{"app/config.py:4=False"}},
		{spec("ProductionConfig", "DATABASE_URI"), fs, []string{
			"app/config.py:14=mysql://user@localhost/foo [while the environment does not set DATABASE_URI]",
			"app/config.py:14=os.environ.get('DATABASE_URI', 'mysql://user@localhost/foo') (not literal) [while the environment sets DATABASE_URI]"}},
		{spec("Both", "DEBUG"), fs, []string{"app/config.py:17=True"}},
		{spec("Config", "MAIL.port"), fs, []string{"app/config.py:7=25"}},
		{spec("Config", "SERVER"), fs, []string{"error: app/config.py names SERVER in code errata does not read as a member of a class, such as a method or a property, so errata cannot tell whether Config has it"}},
		{spec("Config", "SECRET_KEY"), fs, []string{"no value: Config and its bases set no SECRET_KEY, so from_object leaves the app's value as it was, Flask's default or what another call sets"}},
		{spec("Nope", "DEBUG"), fs, []string{"error: app/config.py holds no class Nope at its top, nor does a module it imports every name of"}},
		{spec("C", "X"), []string{"c.py", "class A:\n    Y = 1\nclass C(object, A):\n    X = 2\n"}, []string{"error: c.py:3: the bases of C have no order Python can merge, so Python refuses the class"}},
		{spec("B", "X"), []string{"c.py", "class B(mod.Base):\n    Y = 1\n"}, []string{"error: c.py:1: B has a base errata cannot read as a class of the entry's files"}},
		{`{"framework":"flask","class":"B","path":"X","context":["base.py"]}`, []string{"c.py", "from .base import *\nclass B(Base):\n    Y = 1\n", "base.py", "class Base:\n    X = 'b'\n"}, []string{"base.py:2=b"}},
	})
}

// appModule is a Flask app that writes its config in code.
const appModule = "import os\nfrom flask import Flask\n\napp = Flask(__name__)\napp.config.from_mapping(SECRET_KEY='dev', DATABASE=os.path.join(app.instance_path, 'x.sqlite'))\n" +
	"app.config['UPLOAD'] = '/tmp'\napp.config.update({'MAIL': {'port': 25}})\nif os.getenv('X'):\n    app.config['COND'] = 1\nprint(app.config['UPLOAD'])\nprint(app.config.get('SECRET_KEY'))\n"

// Without a class, the value is what the file writes into its app's
// config: from_mapping's and update's literal keys and an item set, the
// last write winning; a write under a condition, one another write may
// follow, and one in a function another function also writes are not
// literal. Planted breaks: overwritten ignoring a write whose keys errata
// cannot list, which kept SECRET_KEY 'a' before from_prefixed_env;
// enclosing ignoring the if, which gave COND 1.
func TestFlaskReadsWhatTheAppWritesIntoItsConfig(t *testing.T) {
	spec := func(path string) string { return `{"framework":"flask","path":"` + path + `"}` }
	fs := []string{"app/__init__.py", appModule}
	write := func(text string) []string {
		return []string{"app/__init__.py", "from flask import Flask\n" + text}
	}
	run(t, []expect{
		{spec("SECRET_KEY"), fs, []string{"app/__init__.py:5=dev"}},
		{spec("DATABASE"), fs, []string{"app/__init__.py:5=os.path.join(app.instance_path, 'x.sqlite') (not literal)"}},
		{spec("UPLOAD"), fs, []string{"app/__init__.py:6=/tmp"}},
		{spec("MAIL.port"), fs, []string{"app/__init__.py:7=25"}},
		{spec("COND"), fs, []string{"app/__init__.py:9=COND set under a condition (not literal)"}},
		{spec("ABSENT"), fs, []string{"no value: app/__init__.py writes no ABSENT into its app's config, so Flask keeps its default"}},
		{spec("SECRET_KEY"), write("app = Flask(__name__)\napp.config['SECRET_KEY'] = 'a'\napp.config.from_prefixed_env()\n"),
			[]string{"app/__init__.py:3=SECRET_KEY set again by another write of app.config (not literal)"}},
		{spec("SECRET_KEY"), write("app = Flask(__name__)\napp.config.from_prefixed_env()\napp.config['SECRET_KEY'] = 'a'\n"),
			[]string{"app/__init__.py:4=a"}},
		{spec("SECRET_KEY"), write("def create_app():\n    app = Flask(__name__)\n    app.config['SECRET_KEY'] = 'a'\n    return app\ndef other():\n    app = Flask(__name__)\n    app.config['SECRET_KEY'] = 'b'\n"),
			[]string{"app/__init__.py:8=SECRET_KEY set again by another write of app.config (not literal)"}},
		{spec("B[1]"), write("app = Flask(__name__)\napp.config.from_mapping(\n    A='x',\n    B=[1,\n       2],\n)\n"), []string{"app/__init__.py:6=2"}},
		{spec("SECRET_KEY"), []string{"app/__init__.py", "x = 1\n"}, []string{"error: app/__init__.py makes no Flask app, as app = Flask(__name__); to read a config class, name it in class"}},
	})
}
