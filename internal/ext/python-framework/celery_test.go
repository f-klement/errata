package pyframework

import (
	"strings"
	"testing"
)

// celeryConfig is a celeryconfig.py in Celery's new names.
const celeryConfig = "import os\nbroker_url = os.environ.get('REDIS', 'redis://localhost:6379/0')\nresult_backend = 'rpc://'\ntask_serializer = 'json'\ntask_default_queue = 'work'\ntimezone = None\n"

// Celery's value is what its Settings gives: CELERY_BROKER_URL and
// CELERY_RESULT_BACKEND before the module's keys, a property's fallback,
// as broker_write_url's to broker_url and task_default_exchange's to
// task_default_queue, a None it passes over, an old name read for the
// new, and Celery's refusal of a module that mixes them. Planted breaks:
// celery leaving the value under the name it falls back to or the new
// name, which selected nothing for broker_write_url and
// CELERY_TASK_SERIALIZER; mixed skipped, which loaded the mixed modules.
func TestCeleryReadsAConfigModuleAsItsSettingsDo(t *testing.T) {
	spec := func(path string) string { return `{"framework":"celery","path":"` + path + `"}` }
	fs := []string{"celeryconfig.py", celeryConfig}
	module := func(text string) []string { return []string{"celeryconfig.py", text} }
	run(t, []expect{
		{spec("broker_url"), fs, []string{
			"celeryconfig.py:2=redis://localhost:6379/0 [while the environment does not set CELERY_BROKER_URL and the environment does not set REDIS]",
			"celeryconfig.py:2=os.environ.get('REDIS', 'redis://localhost:6379/0') (not literal) [while the environment does not set CELERY_BROKER_URL and the environment sets REDIS]",
			"celeryconfig.py:2=CELERY_BROKER_URL (not literal) [while the environment sets CELERY_BROKER_URL]"}},
		{spec("result_backend"), fs, []string{
			"celeryconfig.py:3=rpc:// [while the environment does not set CELERY_RESULT_BACKEND]",
			"celeryconfig.py:3=CELERY_RESULT_BACKEND (not literal) [while the environment sets CELERY_RESULT_BACKEND]"}},
		{spec("task_serializer"), fs, []string{"celeryconfig.py:4=json"}},
		{spec("CELERY_TASK_SERIALIZER"), fs, []string{"celeryconfig.py:4=json"}},
		{spec("task_default_exchange"), fs, []string{"celeryconfig.py:5=work"}},
		{spec("broker_write_url"), fs, []string{
			"celeryconfig.py:2=redis://localhost:6379/0 [while the environment does not set CELERY_BROKER_WRITE_URL and the environment does not set CELERY_BROKER_URL and the environment does not set REDIS]",
			"celeryconfig.py:2=os.environ.get('REDIS', 'redis://localhost:6379/0') (not literal) [while the environment does not set CELERY_BROKER_WRITE_URL and the environment does not set CELERY_BROKER_URL and the environment sets REDIS]",
			"celeryconfig.py:2=CELERY_BROKER_WRITE_URL (not literal) [while the environment sets CELERY_BROKER_WRITE_URL]",
			"celeryconfig.py:2=CELERY_BROKER_URL (not literal) [while the environment sets CELERY_BROKER_URL]"}},
		{spec("timezone"), fs, []string{"no value: celeryconfig.py sets no timezone or CELERY_TIMEZONE, so Celery takes its default"}},
		{spec("worker_concurrency"), fs, []string{"no value: celeryconfig.py sets no worker_concurrency or CELERYD_CONCURRENCY, so Celery takes its default"}},
		{spec("task_serializer"), module("CELERY_TASK_SERIALIZER = 'pickle'\nBROKER_URL = 'amqp://'\n"), []string{"celeryconfig.py:1=pickle"}},
		{spec("broker_url"), module("CELERY_TASK_SERIALIZER = 'pickle'\nbroker_url = 'amqp://'\n"),
			[]string{"error: celeryconfig.py mixes Celery's new setting names with its old ones, which Celery refuses to load; rename CELERY_TASK_SERIALIZER -> task_serializer"}},
		{spec("broker_url"), module("CELERY_TASK_SERIALIZER = 'pickle'\nCELERY_ACCEPT_CONTENT = ['json']\nbroker_url = 'amqp://'\n"),
			[]string{"error: celeryconfig.py mixes Celery's new setting names with its old ones, which Celery refuses to load; rename broker_url -> BROKER_URL"}},
	})
}

// Under a namespace, as app.config_from_object("django.conf:settings",
// namespace="CELERY"), Celery reads the prefixed name in upper case, and
// the old name without the prefix, and sees no name in lower case.
// Planted break: visible true for every name, which read broker_url =
// 'lower'.
func TestCeleryReadsDjangoSettingsUnderANamespace(t *testing.T) {
	spec := func(path string) string { return `{"framework":"celery","namespace":"CELERY","path":"` + path + `"}` }
	fs := []string{"proj/settings.py", "CELERY_TASK_SERIALIZER = 'json'\nTIME_ZONE = 'Europe/Rome'\nCELERY_TIMEZONE = 'UTC'\nbroker_url = 'lower'\nCELERYD_CONCURRENCY = 4\n"}
	run(t, []expect{
		{spec("task_serializer"), fs, []string{"proj/settings.py:1=json"}},
		{spec("timezone"), fs, []string{"proj/settings.py:3=UTC"}},
		{spec("worker_concurrency"), fs, []string{"proj/settings.py:5=4"}},
		{spec("broker_url"), fs, []string{"no value: proj/settings.py sets no CELERY_BROKER_URL or BROKER_URL, so Celery takes its default, or for a key Django sets itself, such as TIME_ZONE, Django's"}},
	})
}

// An app made with Celery(...) takes the constructor's broker and backend
// and what the file writes into app.conf, by update, an attribute or an
// item; config_from_object is a source below them, which may set any name
// they do not. Planted break: a source marked as a write over the others,
// which made the constructor's broker_url not literal.
func TestCeleryReadsWhatTheAppWritesIntoItsConf(t *testing.T) {
	spec := func(path string) string {
		return `{"framework":"celery","path":"` + path + `","context":["proj/__init__.py"]}`
	}
	fs := []string{"proj/celery.py", "import os\nfrom celery import Celery\napp = Celery('proj', broker='redis://b')\napp.config_from_object('django.conf:settings', namespace='CELERY')\n" +
		"app.conf.update(task_serializer='json', result_backend=os.environ.get('RB', 'rpc://'))\napp.conf.timezone = 'UTC'\napp.conf['task_default_queue'] = 'q'\n", "proj/__init__.py", ""}
	run(t, []expect{
		{spec("broker_url"), fs, []string{
			"proj/celery.py:3=redis://b [while the environment does not set CELERY_BROKER_URL]",
			"proj/celery.py:3=CELERY_BROKER_URL (not literal) [while the environment sets CELERY_BROKER_URL]"}},
		{spec("task_serializer"), fs, []string{"proj/celery.py:5=json"}},
		{spec("result_backend"), fs, []string{
			"proj/celery.py:5=rpc:// [while the environment does not set CELERY_RESULT_BACKEND and the environment does not set RB]",
			"proj/celery.py:5=os.environ.get('RB', 'rpc://') (not literal) [while the environment does not set CELERY_RESULT_BACKEND and the environment sets RB]",
			"proj/celery.py:5=CELERY_RESULT_BACKEND (not literal) [while the environment sets CELERY_RESULT_BACKEND]"}},
		{spec("timezone"), fs, []string{"proj/celery.py:6=UTC"}},
		{spec("task_default_queue"), fs, []string{"proj/celery.py:7=q"}},
		{spec("worker_concurrency"), fs, []string{"error: proj/celery.py:4: config_from_object(...) changes the configuration in a way errata cannot list, so errata cannot tell whether it sets worker_concurrency"}},
	})
}

// A spec the kind cannot read is refused when errata builds it, naming
// what is wrong. Planted break: check dropped the celery name table,
// which built a spec of a setting Celery does not have.
func TestASpecTheKindCannotReadIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{"framework":"rails","path":"X"}`:                     "framework",
		`{"framework":"django","path":"debug"}`:                "upper case",
		`{"framework":"django","class":"C","path":"DEBUG"}`:    "class",
		`{"framework":"flask","namespace":"X","path":"DEBUG"}`: "namespace",
		`{"framework":"pydantic","path":"port"}`:               "class",
		`{"framework":"flask","class":"a.B","path":"DEBUG"}`:   "class",
		`{"framework":"celery","path":"no_such_setting"}`:      "no setting of Celery",
		`{"framework":"django","path":"DEBUG","context":[""]}`: "context",
		`{"framework":"django","path":"DEBUG","unknown":1}`:    "unknown",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: refused with %q, want a refusal naming %q", spec, got, want)
		}
	}
}

// Where a property takes the first true value, as broker_read_url's
// fallback to broker_url, Celery passes over a value Python reads as
// false and keeps any other: the string 'False' is true, as Python reads
// any string that is not empty. Planted break: skipped reading the text
// False as false whatever its type, which fell back to broker_url.
func TestCeleryKeepsATrueStringWhereItTakesTheFirstTrueValue(t *testing.T) {
	spec := `{"framework":"celery","path":"broker_read_url"}`
	run(t, []expect{
		{spec, []string{"celeryconfig.py", "broker_read_url = 'False'\nbroker_url = 'amqp://b'\n"}, []string{
			"celeryconfig.py:1=False [while the environment does not set CELERY_BROKER_READ_URL]",
			"celeryconfig.py:1=CELERY_BROKER_READ_URL (not literal) [while the environment sets CELERY_BROKER_READ_URL]"}},
		{spec, []string{"celeryconfig.py", "broker_read_url = False\nbroker_url = 'amqp://b'\n"}, []string{
			"celeryconfig.py:2=amqp://b [while the environment does not set CELERY_BROKER_READ_URL and the environment does not set CELERY_BROKER_URL]",
			"celeryconfig.py:2=CELERY_BROKER_READ_URL (not literal) [while the environment sets CELERY_BROKER_READ_URL]",
			"celeryconfig.py:2=CELERY_BROKER_URL (not literal) [while the environment sets CELERY_BROKER_URL]"}},
	})
}
