package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// buildspec is a CodeBuild buildspec.yml with variables, values from
// Parameter Store and Secrets Manager, runtimes and the commands of each
// phase.
const buildspec = `version: 0.2
env:
  variables:
    STAGE: prod
    REF: !Ref Stage
  parameter-store:
    TOKEN: /app/token
  secrets-manager:
    DB: db:password
  exported-variables:
    - STAGE
phases:
  install:
    runtime-versions:
      nodejs: 22
      python: 3.12
      java: $JAVA
    commands:
      - npm ci
  pre_build:
    commands:
      - npm test
  build:
    commands:
      - npm run build
      - echo $STAGE
  post_build:
    commands:
      - echo done
`

// A buildspec's parts read what they name: its variables, literal, and
// what Parameter Store and Secrets Manager give when the build runs, which
// is not; its runtimes, of which one with $ names a variable; and the
// commands of each phase, which are text. A buildspec calls no
// CloudFormation function, so !Ref is a tag errata does not know. Planted
// breaks: run reading parameter-store as literal; run passing $ in
// runtime-versions; buildspecParts missing post_build; newDoc reading a
// buildspec as a template.
func TestABuildspecsPartsReadWhatTheyName(t *testing.T) {
	f := accepttest.File("buildspec.yml", buildspec)
	for spec, want := range map[string]string{
		`{"buildspec": "variables", "key": "STAGE"}`:         "buildspec.yml:4=prod key STAGE",
		`{"buildspec": "variables", "key": "REF"}`:           `buildspec.yml:5=!Ref "Stage" (not literal) key REF`,
		`{"buildspec": "parameter-store", "key": "TOKEN"}`:   "buildspec.yml:7=/app/token (not literal) key TOKEN",
		`{"buildspec": "secrets-manager", "key": "DB"}`:      "buildspec.yml:9=db:password (not literal) key DB",
		`{"buildspec": "exported-variables", "key": "[0]"}`:  "buildspec.yml:11=STAGE key exported-variables",
		`{"buildspec": "runtime-versions", "key": "nodejs"}`: "buildspec.yml:15=22 key nodejs",
		`{"buildspec": "runtime-versions", "key": "python"}`: "buildspec.yml:16=3.12 key python",
		`{"buildspec": "runtime-versions", "key": "java"}`:   "buildspec.yml:17=$JAVA (not literal) key java",
		`{"buildspec": "install", "key": "commands[0]"}`:     "buildspec.yml:19=npm ci key commands",
		`{"buildspec": "pre_build", "key": "commands[0]"}`:   "buildspec.yml:22=npm test key commands",
		`{"buildspec": "build", "key": "commands[*]"}`:       "buildspec.yml:25=npm run build key commands when phases.build.commands[0]|buildspec.yml:26=echo $STAGE key commands when phases.build.commands[1]",
		`{"buildspec": "post_build", "key": "commands[0]"}`:  "buildspec.yml:29=echo done key commands",
		`{"key": "version"}`:                                 "buildspec.yml:1=0.2 key version",
	} {
		if got := strings.Join(shown(ext.Extract(t, spec, f)), "|"); got != want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", spec, got, want)
		}
	}
}
