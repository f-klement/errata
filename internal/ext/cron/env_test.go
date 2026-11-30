package cron

import "testing"

// loadEnv reads a setting as cronie's load_env does, and reports false for
// a line cron reads as a job. Planted breaks: equals passing a byte other
// than a blank before the =; nameByte taking an = into a quoted name;
// step letting a byte follow a closing quote; loadEnv keeping the blanks
// at the end of an unquoted value, or taking an unterminated quote.
func TestLoadEnvReadsASettingAsCronieDoes(t *testing.T) {
	type setting struct {
		name, value string
		ok          bool
	}
	for line, want := range map[string]setting{
		"MAILTO=ops":           {"MAILTO", "ops", true},
		"PATH = /bin:/usr/bin": {"PATH", "/bin:/usr/bin", true},
		"A\t=\tb c \t\v":       {"A", "b c", true},
		`A="b c "`:             {"A", "b c ", true},
		`'A'  = 'b' `:          {"A", "b", true},
		`"A B"=c`:              {"A B", "c", true},
		"A=":                   {"A", "", true},
		"A = ":                 {"A", "", true},
		`"A=B"=c`:              {ok: false},
		`A="b"c`:               {ok: false},
		`A="b`:                 {ok: false},
		`"A`:                   {ok: false},
		"A":                    {ok: false},
		"A b=c":                {ok: false},
		"0 0 * * * a=b":        {ok: false},
		"*/5 * * * * x":        {ok: false},
	} {
		name, value, ok := loadEnv(line)
		if ok != want.ok || ok && (name != want.name || value != want.value) {
			t.Errorf("%q: got %q=%q %v, want %q=%q %v", line, name, value, ok, want.name, want.value, want.ok)
		}
	}
}
