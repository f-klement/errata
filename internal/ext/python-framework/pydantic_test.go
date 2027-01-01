package pyframework

import (
	"slices"
	"strings"
	"testing"
)

// settingsClass is a pydantic settings class with a prefix, an env file
// and the kinds of field pydantic reads.
const settingsClass = "from typing import ClassVar, Optional\nfrom pydantic import Field\nfrom pydantic_settings import BaseSettings, SettingsConfigDict\n\n" +
	"class Settings(BaseSettings):\n    model_config = SettingsConfigDict(env_prefix='APP_', env_file='.env', extra='ignore')\n    port: int = 8000\n    name: str = 'svc'\n" +
	"    url: Optional[str] = Field(None, alias='SERVICE_URL')\n    hosts: list[str] = Field(default_factory=list)\n    token: str\n    limit: ClassVar[int] = 3\n    debug: bool = Field(..., description='d')\n"

// A pydantic settings field gives its default under the variable
// pydantic-settings reads first, its prefix before the name or its alias
// alone, matched in any case unless case_sensitive; a value of the env
// file the entry sends wins over the default, literal only for a str
// field; an env file the entry does not send is a source errata does not
// read. Planted breaks: setting putting the prefix before an alias, which
// named APP_SERVICE_URL; isStr true for any annotation, which gave port
// 9000 literal.
func TestPydanticReadsAFieldUnderItsVariables(t *testing.T) {
	spec := func(path string) string {
		return `{"framework":"pydantic","class":"Settings","path":"` + path + `","context":[".env"]}`
	}
	fs := []string{"app/config.py", settingsClass, ".env", "APP_NAME=fromfile\nAPP_PORT=9000\nOTHER=1\n"}
	run(t, []expect{
		{spec("port"), fs, []string{
			".env:2=9000 (not literal) [while the environment does not set APP_port in any case]",
			".env:2=APP_port (not literal) [while the environment sets APP_port in any case]"}},
		{spec("name"), fs, []string{
			".env:1=fromfile [while the environment does not set APP_name in any case]",
			".env:1=APP_name (not literal) [while the environment sets APP_name in any case]"}},
		{spec("url"), fs, []string{
			"app/config.py:9=None [while the environment does not set SERVICE_URL in any case]",
			"app/config.py:9=SERVICE_URL (not literal) [while the environment sets SERVICE_URL in any case]"}},
		{spec("hosts"), fs, []string{
			"app/config.py:10=Field(default_factory=list) (not literal) [while the environment does not set APP_hosts in any case]",
			"app/config.py:10=APP_hosts (not literal) [while the environment sets APP_hosts in any case]"}},
		{spec("token"), fs, []string{"app/config.py:5=APP_token (not literal) [while the environment sets APP_token]"}},
		{spec("debug"), fs, []string{"app/config.py:13=APP_debug (not literal) [while the environment sets APP_debug]"}},
		{spec("limit"), fs, []string{"error: app/config.py:5: limit is no field of Settings: pydantic reads a ClassVar or a name that starts with _ as none"}},
		{spec("absent"), fs, []string{"error: Settings has no field absent that errata can read: no class of it annotates the name at its top level"}},
		{`{"framework":"pydantic","class":"Settings","path":"name"}`, []string{"app/config.py", settingsClass}, []string{
			"app/config.py:8=svc [while the environment does not set APP_name in any case and .env does not set it]",
			"app/config.py:8=APP_name (not literal) [while the environment sets APP_name in any case]",
			"app/config.py:8=name (not literal) [while .env sets it and the environment does not]"}},
		{`{"framework":"pydantic","class":"S","path":"name"}`, []string{"app/config.py", "from pydantic_settings import BaseSettings\nclass S(BaseSettings):\n    model_config = {'case_sensitive': True, 'env_prefix': 'my_'}\n    name: str = 'a'\n"}, []string{
			"app/config.py:4=a [while the environment does not set my_name]",
			"app/config.py:4=my_name (not literal) [while the environment sets my_name]"}},
	})
}

// What pydantic or pydantic-settings refuses, and a config errata cannot
// read, are errors: an env file key no field reads under extra='forbid',
// a class that is no BaseSettings, a prefix not literal, and a field set
// without an annotation. Planted break: extraKeys skipped, which gave port
// 2 where pydantic-settings refuses the file.
func TestPydanticRefusesWhatPydanticRefuses(t *testing.T) {
	spec := `{"framework":"pydantic","class":"S","path":"port"}`
	class := func(body string) []string {
		return []string{"app/config.py", "from pydantic_settings import BaseSettings\nclass S(BaseSettings):\n" + body}
	}
	run(t, []expect{
		{`{"framework":"pydantic","class":"S","path":"port","context":[".env"]}`, append(class("    model_config = {'env_file': '.env'}\n    port: int = 1\n"), ".env", "PORT=2\nSTRAY=3\n"),
			[]string{"error: .env:2: STRAY is no field's variable, and pydantic-settings refuses a key of an env file no field reads unless model_config's extra is ignore or allow"}},
		{spec, []string{"app/config.py", "from pydantic import BaseModel\nclass S(BaseModel):\n    port: int = 1\n"},
			[]string{"error: app/config.py:2: S's base BaseModel is no class errata reads in the request's files: app/config.py names BaseModel in code errata does not read as setting it at the top, such as an import, a list of names one assignment sets, or a block, so errata cannot tell whether it sets it"}},
		{spec, class("    model_config = {'env_prefix': PREFIX}\n    port: int = 1\n"),
			[]string{"error: app/config.py:3: model_config's env_prefix is not literal, so errata cannot tell where the fields' values come from"}},
		{spec, class("    port = 1\n"), []string{"error: app/config.py:3: S sets port without annotating it, which pydantic refuses or reads as no field"}},
		{spec, []string{"app/config.py", "class S:\n    port: int = 1\n"}, []string{"error: app/config.py:1: S does not inherit from BaseSettings, so pydantic-settings does not read it"}},
	})
}

// dotenv_filtering only_existing reads only the fields' variables from an
// env file, so a key no field reads is no refusal; any other filtering is
// one errata does not read. Planted break: the dotenv_filtering setter
// reading nothing, which refused the stray key under only_existing.
func TestPydanticReadsDotenvFiltering(t *testing.T) {
	spec := `{"framework":"pydantic","class":"S","path":"port","context":[".env"]}`
	class := func(filtering string) []string {
		return []string{"app/config.py", "from pydantic_settings import BaseSettings\nclass S(BaseSettings):\n    model_config = {'env_file': '.env', 'dotenv_filtering': " + filtering + "}\n    port: int = 1\n", ".env", "PORT=2\nSTRAY=3\n"}
	}
	run(t, []expect{
		{spec, class("'only_existing'"), []string{
			".env:1=2 (not literal) [while the environment does not set port in any case]",
			".env:1=port (not literal) [while the environment sets port in any case]"}},
		{spec, class("'all'"), []string{"error: app/config.py:3: dotenv_filtering is all, which errata does not read; only_existing reads only the fields' variables"}},
	})
}

// An env file key no field reads, whose value interpolates past max_bytes,
// does not refuse the field read beside it: pydantic-settings 2.16.4 with
// python-dotenv reads name from MY_NAME as v, and B3 to B5 grow past the
// request's files, at whose size max_bytes is. The fuzz case pyd-0003 was
// refused at B5. Planted break: dotenv's readPython refusing the value past
// max_bytes, which refused the request at .env:4.
func TestPydanticReadsBesideAnUnreadValuePastMaxBytes(t *testing.T) {
	cls := "from pydantic_settings import BaseSettings, SettingsConfigDict\n\nclass Settings(BaseSettings):\n    model_config = SettingsConfigDict(extra='ignore', env_file='.env', env_prefix='my_')\n    name: str = 'd'\n"
	env := "B0=" + strings.Repeat("b", 45) + "\nB1=${B0}${B0}\nB2=${B1}${B1}\nB3=${B2}x${B2}\nB4=${B3}${B3}\nB5=${B4}x${B4}\nMY_NAME=v\n"
	fs := files("app/config.py", cls, ".env", env)
	got := shown(ext.Within(int64(len(cls)+len(env))).Extract(t, `{"framework":"pydantic","class":"Settings","path":"name","context":[".env"]}`, fs...))
	want := []string{".env:7=v [while the environment does not set my_name in any case]", ".env:7=my_name (not literal) [while the environment sets my_name in any case]"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
