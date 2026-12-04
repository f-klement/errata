package litparse

import (
	"strings"
	"testing"
)

// What PowerShell's literals read as, by its tokenizer (tokenizer.cs in
// PowerShell/PowerShell). A single quoted string takes no escape and writes
// ” for a quote (ScanStringLiteral). A double quoted one writes "" for a
// quote and decodes the backtick escapes Windows PowerShell 5.1 and
// PowerShell 7 share, `0 `a `b `f `n `r `t `v and a backtick before any
// other byte errata names (Backtick); `e and `u{...}, 7 alone, are not
// literal. A $ before a variable's first byte, a ( or a { is code
// (ScanDollarInStringExpandable), and a here string keeps a CRLF in its
// body as written. Variables fold case, so $Port and $port are one name. A
// number is literal when it is decimal: 010 is ten to PowerShell and eight
// to core's reading, and 1kb or 0x10 are written other ways. Planted breaks:
// the doubled quote not undone; the escapes' table left out; Dollars off;
// RawLines off; Folds off; Decimal off.
func TestPowerShellValues(t *testing.T) {
	for _, c := range []struct{ src, path, want string }{
		{"$x = 'it''s `n'\n", "x", "it's `n@1"},
		{"$x = \"say \"\"hi\"\" `\"`$y`` `t.\"\n", "x", "say \"hi\" \"$y` \t.@1"},
		// An escaped quote before a doubled one is two quotes.
		{"$x = \"`\"\"\"\"\n", "x", "\"\"@1"},
		{"$x = \"a`qb\"\n", "x", "~\"a`qb\"@1"},
		{"$x = \"a`eb\"\n", "x", "~\"a`eb\"@1"},
		{"$x = \"a$b\"\n$y = \"a$(1)\"\n$z = \"a${b}\"\n$w = \"a$?\"\n", "$[*]",
			"~\"a$b\"@1, ~\"a$(1)\"@2, ~\"a${b}\"@3, ~\"a$?\"@4"},
		{"$x = \"5 $ or 5$\"\n", "x", "5 $ or 5$@1"},
		{"$x = @'\r\na\r\nb\r\n'@\r\n", "x", "a\r\nb@1"},
		{"$x = @\"\n`$a\n\"@\n", "x", "$a@1"},
		{"$Port = 1\n$port = 2\n", "Port", "2@2"},
		{"$Port = 1\n$port = 2\n", "port", ""},
		{"$a = 10\n$b = 1.5\n$c = -2\n$d = 010\n$e = 0x10\n$f = 1kb\n", "$[*]",
			"10@1, 1.5@2, -2@3, ~010@4, ~0x10@5, ~1kb@6"},
		{"${x} = 'a'\n", "x", "a@1"},
		{"$x = $true\n$y = @{a = 1}\n$z = 'a' -f 1\n", "$[*]", "~$true@1, ~@{a = 1}@2, ~'a' -f 1@3"},
		{"$x = 'a' # c\n<# $x = 'b' #>\n", "x", "a@1"},
		// A $ before a line end is text.
		{"$x = \"a$\nb\"\n", "x", "a$\nb@1"},
		// A lone CR ends a comment's line.
		{"# a\r$x = 'b'\r", "x", "b@2"},
		{"$x = 1e300\n$y = 1e400\n", "$[*]", "1e300@1, ~1e400@2"},
		// A name with a scope or a drive is no name the reader sets.
		{"$script:a = 1\n$env:Port = 'x'\n${env:b} = 2\n", "$[*]", ""},
		// A command's name sets nothing, nor does a = on a line of its own.
		{"Port = 8080\n", "$[*]", ""},
		{"$x = 'a'\nx = 'b'\n", "x", "a@1"},
		{"$x = 'a'\n$x\n= 'b'\n", "x", "a@1"},
		// Case folds only ASCII's letters: past it a name is not literal,
		// and two spellings PowerShell may read as one are one key.
		{"$σ = 1\n$ς = 2\n", "σ", "~2@2"},
		{"$µ = 1\n$μ = 2\n", "µ", "~2@2"},
		{"$i = 1\n$İ = 2\n", "i", "~2@2"}, // two names to PowerShell, one key here: a refusal
		{"$s = 2\n$ſ = 3\n", "s", "~3@2"},
		{"$ſ = 1\n$s = 2\n", "ſ", "~2@2"},
		{"$x = 1\n$w = –2\n", "w", "~–2@2"},
		{"icacls --% a\n", "x", "error: f: line 1: text passed on untouched opens here and runs to the end of the file, so the lexer lost its place and cannot tell comments from code after it; a construct it does not understand, such as a heredoc or a regular expression, holds a quote or a comment's opener (docs/reference.md#comment)"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}

// A name PowerShell may change after it assigns it is computed: one a block
// or a loop assigns, one in a list of names an assignment changes, and
// every name before a dot sourced file, which runs in the file's own scope.
// A line that starts with an operator starts a statement.
// f('a', 'b') is a command given one array, not a call. A braced name with
// a backtick in it is refused. Planted breaks: Source ignored; Commands off;
// a line's leading operator read as going on; the list of names not
// watched; the braced name's escape read; a Source glued to its operand
// ignored, or read before a path; the variable drive not a setter; the ++
// before a bracket dropped; PSStyle left out of Automatic; a Source glued
// to a ; or a bracket ignored, or one before a ( ignored; Get-Variable,
// PSVariable, Tee-Object or -NoNewScope left out of Setters; Items or
// Locations ignored; any argument read as plain; a setter, an item cmdlet
// or a dot source in a block setting only the names before it, or one in
// any bracket every name; the call operator ignored, or read as a call
// before a bare word, a block or a line's end, or after a >,
// or a variable read as a bare word; Definers ignored, or any of them left
// out; a dot before a blank sourcing only after an opener, or any operand
// before a glued dot ignored; ref or PSReference left out of Setters; a
// variable on a drive not matched; a parameter's name read as a command; a
// word with a $ in it, or one with a variable or a string glued after it,
// read as named; a control's or a function's } read as an operand.
func TestPowerShellChanges(t *testing.T) {
	for _, c := range []struct{ src, path, want string }{
		{"$x = 'a'\nIf ($c) { $X = 'b' }\n", "x", "~'a'@1"},
		{"$x = 'a'\nforeach ($x in $l) {}\n", "x", "~'a'@1"},
		{"$a = 'x'\n$b, $A = 'y', 'z'\n", "a", "~'x'@1"},
		{"$a = 'x'\n. ./b.ps1\n$b = 'y'\n", "$[*]", "~'x'@1, y@3"},
		{"$a = 'x'\n.\\b.ps1\n", "a", "x@1"},
		{"$a = 'x'\n./b.ps1\n", "a", "x@1"},
		// A dot glued to a variable, a string or a block sources it.
		{"$a = 'x'\n$f = './b.ps1'\n.$f\n", "a", "~'x'@1"},
		{"$a = 'x'\n.\"./b.ps1\"\n", "a", "~'x'@1"},
		{"$a = 'x'\n.'./b.ps1'\n", "a", "~'x'@1"},
		{"$a = 'x'\n.{ $ExecutionContext.SessionState.PSVariable.Set('a', 'y') }\n", "a", "~'x'@1"},
		{"f('a', 'b')\n", "f", ""},
		{"$x = f('a', 'b')\n", "x", "~f('a', 'b')@1"},
		{"$a = 'x'\n-not $a\n$b = 'y'\n+ 1\n", "$[*]", "x@1, y@3"},
		{"${a`}} = 'x'\n", "x", "error: f: line 1: a quoted name with an escape in it stands here, so the literal reader lost its place and cannot tell values from code after it (docs/reference.md#literal)"},
		// A line that starts with a pipe goes on with the pipeline.
		{"$x = 'a'\n| ForEach-Object { 'b' }\n", "x", "~'a'\n| ForEach-Object { 'b' }@1"},
		{"$x = 'a' # c\n| ForEach-Object { 'b' }\n", "x", "~'a' # c\n| ForEach-Object { 'b' }@1"},
		{"$x = 'a'\n  |ForEach-Object { 'b' }\n", "x", "~'a'\n  |ForEach-Object { 'b' }@1"},
		// ++ and -- before or after a name, with any of the dashes.
		{"$x = 1\n++$x\n", "x", "~1@1"},
		{"$x = 1\n--$x\n", "x", "~1@1"},
		{"$x = 1\n$x––\n", "x", "~1@1"},
		{"$x = 1\n–—$x\n", "x", "~1@1"},
		{"$x = 1\n$x ―= 1\n", "x", "~1@1"},
		{"$x = 1\n++($x)\n", "x", "~1@1"},
		// A scope or a drive before the name changes the name.
		{"$a = 1\n${script:a} = 2\n", "a", "~1@1"},
		{"$a = 1\n${variable:a} = 2\n", "a", "~1@1"},
		{"$a = 1\n$script:a = 2\n", "a", "~1@1"},
		// A dot source inside any block.
		{"$a = 'x'\nGet-ChildItem ./b.ps1 | ForEach-Object { . $_.FullName }\n", "a", "~'x'@1"},
		{"$a = 'x'\nif ($c) { . ./b.ps1 }\n", "a", "~'x'@1"},
		// The variable cmdlets and the common parameters that set a name.
		{"$a = 'x'\nSet-Variable a 'y'\n", "a", "~'x'@1"},
		{"$a = 'x'\nsv a 'y'\n", "a", "~'x'@1"},
		{"$a = 'x'\nNew-Variable a 'y' -Force\n", "a", "~'x'@1"},
		{"$a = 'x'\n.{ Clear-Variable a }\n", "a", "~'x'@1"},
		{"$a = 'x'\nWrite-Output 'y' -OutVariable a\n", "a", "~'x'@1"},
		{"$a = 'x'\nWrite-Output 'y' -ov a\n", "a", "~'x'@1"},
		{"$a = 'x'\nWrite-Output 'y' –OutV a\n", "a", "~'x'@1"},
		{"$a = 'x'\nWrite-Output 'y' -Pipe a | Out-Null\n", "a", "~'x'@1"},
		// The variable drive, as a word or a string.
		{"$x = 'a'\nSet-Item variable:x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\nNew-Item -Path 'Variable:y' -Value 'b'\n", "x", "~'a'@1"},
		{"$a = 'x'\nWrite-Output 'y' -OutBuffer 1 -ErrorAction Stop\nGet-Variables\n", "a", "x@1"},
		// A dot glued to a ; or an opening bracket before it sources, and so
		// does one before a glued (; one glued to an operand is a member.
		{"$a = 'x';. ./b.ps1\n", "a", "~'x'@1"},
		{"$a = 'x'\nif ($true) {. ./b.ps1}\n", "a", "~'x'@1"},
		{"$a = 'x'\n$(. ./b.ps1)\n", "a", "~'x'@1"},
		{"$a = 'x'\n(. ./b.ps1)\n", "a", "~'x'@1"},
		{"$a = 'x'\n.(Join-Path $PWD b.ps1)\n", "a", "~'x'@1"},
		{"$a = 'x'\n$x.y\n$h.Keys\n$h.'k'\n", "a", "x@1"},
		// A member named at run time may be any, so it sets every name, a
		// Source only the names before it.
		{"$a = 'x'\n$h.$k\n$b = 'y'\n", "b", "~'y'@3"},
		// Get-Variable's PSVariable, a session state's, and Tee-Object.
		{"$x = 'a'\n(Get-Variable x).Value = 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n$ExecutionContext.SessionState.PSVariable.Set('x', 'b')\n", "x", "~'a'@1"},
		{"$x = 'a'\n'b' | Tee-Object -Variable x\n", "x", "~'a'@1"},
		{"$x = 'a'\nInvoke-Command -NoNewScope $sb\n", "x", "~'a'@1"},
		// An item cmdlet whose path is not plain, or after the location
		// moved, may set any name; one with a plain path sets none.
		{"$p = 'variable:x'\n$x = 'a'\nSet-Item $p 'b'\n", "x", "~'a'@2"},
		{"$x = 'a'\nSet-Item 'var`iable:x' 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\nGet-Item (f) | ForEach-Object { 1 }\n", "x", "~'a'@1"},
		{"Set-Location 'variable:'\n$x = 'a'\nSet-Item x 'b'\n", "x", "~'a'@2"},
		{"$x = 'a'\nNew-Item -ItemType Directory -Path C:\\a/b.txt, ../c -Name 'd' -Force\n", "x", "a@1"},
		// The names PowerShell sets itself.
		{"$Matches = 'a'\n'x' -match 'x'\n$lastExitCode = 0\n", "$[*]", "~'a'@1, ~0@3"},
		{"$PSStyle = 'x'\n", "PSStyle", "~'x'@1"},
		// A keyword in any case.
		{"$x = 'a'\nForEach ($x in $l) {}\n", "x", "~'a'@1"},
		// A setter in a block or a function's body may run after any
		// statement, so it sets any name of the file.
		{"$sb = { Set-Variable x 'b' }\n$x = 'a'\n1 | ForEach-Object $sb\n", "x", "~'a'@2"},
		{"$sb = { 'b' | Tee-Object -Variable x }\n$x = 'a'\n$null = 1 | % $sb\n", "x", "~'a'@2"},
		{"$sb = { $null = Write-Output 'b' -OutVariable x }\n$x = 'a'\n1 | % $sb\n", "x", "~'a'@2"},
		{"function s { Set-Variable x 'b' -Scope 1 }\n$x = 'a'\ns\n", "x", "~'a'@2"},
		{"function f { Set-Item $p 'b' }\n$x = 'a'\nf\n", "x", "~'a'@2"},
		{"$sb = { . ./b.ps1 }\n$x = 'a'\n1 | % $sb\n", "x", "~'a'@2"},
		// A setter in brackets runs where it stands.
		{"$x = 'a'\n$y = (Set-Variable z 1)\n$w = 'b'\n", "w", "b@3"},
		// The call operator before a string or a variable may run a setter;
		// before a bare word or a block it runs none the reader cannot see,
		// and 2>&1 and a job's & call nothing.
		{"$x = 'a'\n& 'Set-Variable' x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& \"Set-Variable\" x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& 'sv' x 'b'\n", "x", "~'a'@1"},
		{"$c = 'Set-Variable'\n$x = 'a'\n& $c x 'b'\n", "x", "~'a'@2"},
		{"function g { & 'Set-Variable' x 'b' -Scope 1 }\n$x = 'a'\ng\n", "x", "~'a'@2"},
		{"$x = 'a'\n& { $y = 1 }\n& git status\ngit status 2>&1\nStart-Sleep 1 &\n$y = 1\nStart-Sleep 1 &", "x", "a@1"},
		// A bare word with a $ in it, or a variable or a string glued after
		// it, names a command built as it runs.
		{"$v = '-Variable'\n$x = 'a'\n& Set$v x 'b'\n", "x", "~'a'@2"},
		{"$x = 'a'\n& Set'-Variable' x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& s\"v\" x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& Set$(1) x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& Set-$v x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& git.exe status\n& git-lfs pull\n", "x", "a@1"},
		// An alias the file defines anywhere may name a setter.
		{"Set-Alias s Set-Variable\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"New-Item alias:s -Value Set-Variable | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"nal s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"sal s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"New-Alias s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		// So may a variable on the alias drive, an imported alias, and a
		// function the function drive defines from a string.
		{"$alias:s = 'Set-Variable'\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"${alias:s} = 'Set-Variable'\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"Import-Alias ./al.csv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"ipal ./al.csv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$function:s = 'Set-Variable x b -Scope 1'\n$x = 'a'\ns\n", "x", "~'a'@2"},
		{"${function:s} = 'Set-Variable x b -Scope 1'\n$x = 'a'\ns\n", "x", "~'a'@2"},
		{"Set-Item function:s 'Set-Variable x b -Scope 1'\n$x = 'a'\ns\n", "x", "~'a'@2"},
		{"New-Item function:s -Value 'Set-Variable x b -Scope 1' | Out-Null\n$x = 'a'\ns\n", "x", "~'a'@2"},
		// A script block made from a string, or a string run as code, may
		// run after any statement.
		{"$sb = [scriptblock]::Create('$x = ''b''')\n$x = 'a'\n1 | ForEach-Object $sb\n", "x", "~'a'@2"},
		{"$sb = $ExecutionContext.InvokeCommand.NewScriptBlock('$x = ''b''')\n$x = 'a'\n1 | % $sb\n", "x", "~'a'@2"},
		{"$sb = [System.Management.Automation.ScriptBlock]::Create('$x = 1')\n$x = 'a'\n& $sb\n", "x", "~'a'@2"},
		{"iex 'Set-Alias s sv'\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"Invoke-Expression 'Set-Alias s sv'\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		// So does a block a parser or a static Create makes, through any
		// value or a member the reader cannot read, a string run by
		// InvokeScript, and a string that names a Definers word. pwsh 7.7
		// ends each with x=b.
		{"$y = [Management.Automation.Language.Parser]::ParseInput('Set-Alias s sv', [ref]$null, [ref]$null).GetScriptBlock()\n. $y\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$ExecutionContext.InvokeCommand.InvokeScript('Set-Alias s sv -Scope 1')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$sb = {}\n. $sb::Create('Set-Alias s sv')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{". {}::'Create'('Set-Alias s sv')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{". {}::$m('Set-Alias s sv')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{". {}::('Create')('Set-Alias s sv')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"& 'Set-Alias' s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$sb = ([type]'ScriptBlock')::Create('Set-Alias s sv')\n. $sb\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$x = 'a'\n$y = 'Microsoft.PowerShell.Utility\\Set-Alias'\n", "x", "~'a'@1"},
		{"$t = [type]'System.Management.Automation.ScriptBlock'\n$x = 'a'\n", "x", "~'a'@2"},
		{"& @'\nSet-Alias\n'@ s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@4"},
		// pwsh keeps x=a: Round is a static member of a pure type and no
		// Definers word, and git is none either. A :: with a blank after
		// it counts, as pwsh reads a member past the blank in expression
		// mode, though not in a command's argument, as here.
		{"$x = 'a'\n$y = [Math]::Round(1.5)\n", "x", "a@1"},
		{". {}:: Create('Set-Alias s sv')\n$x = 'a'\n", "x", "~'a'@2"},
		{"$x = 'a'\nWrite-Output 'b'\n& 'git' status\n$y = 'b'\n", "y", "b@4"},
		// A type constraint makes no block from a string; the type alone
		// may be made one later, as $t::Create.
		{"[scriptblock]$sb = { 1 }\nparam([scriptblock[]] $a, [System.Management.Automation.ScriptBlock]${b})\n$x = 'a'\n", "x", "a@3"},
		{"$t = [scriptblock]\n$x = 'a'\n", "x", "~'a'@2"},
		{"$c = 'Set-Alias s sv'\niex $c\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"[scriptblock]\n$x = 'a'\n", "x", "~'a'@2"},
		// A command's name built with a backtick or a glued string may be
		// any command; a backtick that ends its line continues it.
		{"$x = 'a'\nSet-Var`iable x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n& Set-Var`iable x 'b'\n", "x", "~'a'@1"},
		{"Set-Ali`as s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"Set-`Alias s sv\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$x = 'a'\nSet-Var'iable' x 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\nWrite-Output a`\n  b\n", "x", "a@1"},
		// A parameter's name is no command's, nor is a variable on the
		// variable drive a setter.
		{"$x = 'a'\nInvoke-Command -ScriptBlock { 1 } -sv 1\n$y = $variable:z\n", "x", "a@1"},
		// A dot with a blank after it sources whatever is glued before it,
		// and one glued to what follows sources unless an operand is glued
		// before it.
		{"$a = 'x'\n$y =. ./b.ps1\n", "a", "~'x'@1"},
		{"$a = 'x'\n1 |. ./b.ps1\n", "a", "~'x'@1"},
		{"$a = 'x'\n$true &&. ./b.ps1\n", "a", "~'x'@1"},
		{"$a = 'x'\nif ($true) {}. ./b.ps1\n", "a", "~'x'@1"},
		{"$a = 'x'\n$y =.$f\n", "a", "~'x'@1"},
		{"$a = 'x'\n$s.\"k\"\n", "a", "x@1"},
		{"$a = 'x'\n@{}.$k\n(1).$k\n$b = 'y'\n", "b", "~'y'@4"},
		{"$a = 'x'\n$s = 1.$k\n$t = 'u'.$k\n$b = 'y'\n", "b", "~'y'@4"},
		// A } that closes a control's or a function's block ends no value.
		{"$f = './b.ps1'\n$a = 'x'\nif ($true) {}.$f\n", "a", "~'x'@2"},
		{"$f = './b.ps1'\n$a = 'x'\nfunction g {}.$f\n", "a", "~'x'@2"},
		{"$f = './b.ps1'\n$a = 'x'\nswitch (1) { 1 {}.$f }\n", "a", "~'x'@2"},
		{"$a = 'x'\n$sb = {}.$f\n@{}.$k\n$b = 'y'\n", "b", "~'y'@4"},
		// A control's word after a value's } is an argument, and the break
		// in its block counts: pwsh ends the run at & $sb.
		{"foreach ($i in 1) { $sb = (Write-Output {} while { break })[2] }\n& $sb\n$x = 'b'\n", "x", "~'b'@3"},
		{"$x = 'a'\nforeach ($i in 1) {} while ($true) { break }\n$x = 'b'\n", "x", "b@3"},
		{"foreach ($i in 1) { $sb = (Write-Output @{} while { break })[2] }\n& $sb\n$x = 'b'\n", "x", "~'b'@3"},
		// Invoke-Expression and a reference may set any name.
		{"$x = 'a'\niex '$x = ''b'''\n", "x", "~'a'@1"},
		{"$x = 'a'\nInvoke-Expression '$x = 1'\n", "x", "~'a'@1"},
		{"function g { iex '$x = ''b''' }\n$x = 'a'\ng\n", "x", "~'a'@2"},
		{"$x = 'a'\n$r = [ref]$x\n$r.Value = 'b'\n", "x", "~'a'@1"},
		{"$x = 'a'\n$r = [System.Management.Automation.PSReference]$x\n", "x", "~'a'@1"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}

// The drive matches a string past any quote PowerShell reads, the
// typographic ones too: ‘variable:x’ names x. Planted break: the
// typographic quotes not trimmed.
func TestDriveInTypographicQuotes(t *testing.T) {
	for _, src := range []string{"\u2018variable:x\u2019", "\u201cvariable:x\u201d", "\u201evariable:x\u201d", "'variable:x'"} {
		p := &parser{src: src}
		if !p.onDrive(token{kind: tString, start: 0, end: len(src)}, "variable:", false) {
			t.Errorf("%s: not on the variable drive", src)
		}
	}
}

// A string names a Definers word past any quote PowerShell reads, the
// typographic ones and a here string's too. Planted break: the
// typographic quotes not trimmed.
func TestNamesInQuotes(t *testing.T) {
	for _, src := range []string{"\u2018Set-Alias\u2019", "\u201cSet-Alias\u201d", "@'\r\nSet-Alias\r\n'@", "'set-alias'"} {
		p := &parser{src: src}
		if !p.names(token{kind: tString, start: 0, end: len(src)}, "set-alias") {
			t.Errorf("%s: names no Definers word", src)
		}
	}
}

// A command or a provider path computed in the file may define an alias
// or a function, so every name of the file is not literal, as a Definer
// makes it: the call operator or a dot source before anything but a bare
// word, a block or a script file's name; an item cmdlet that writes, with
// a path the reader cannot read or one relative to a location moved;
// Get-Command with a name it cannot read; the providers and the
// runspaces a string reaches; and a script block made by reflection.
// pwsh 7.7.0 ends each of the first rows with x=b.
func TestComputedCommands(t *testing.T) {
	const set = "\n$x = 'a'\ns x 'b'\n"
	for _, c := range []struct{ src, path, want string }{
		{"& ('Set-Ali'+'as') s sv" + set, "x", "~'a'@2"},
		{". ('Set-Ali'+'as') s sv" + set, "x", "~'a'@2"},
		{"& \"Set-Al$('ias')\" s sv" + set, "x", "~'a'@2"},
		{". \"Set-Al$('ias')\" s sv" + set, "x", "~'a'@2"},
		{"$m = 'Microsoft.PowerShell.Utility'\n& \"$m\\Set-Alias\" s sv" + set, "x", "~'a'@3"},
		{"& \"$PSHOME/Modules/Microsoft.PowerShell.Utility\\Set-Alias\" s sv" + set, "x", "~'a'@2"},
		{"$c = 'Set-'+'Alias'\n& $c s sv" + set, "x", "~'a'@3"},
		{"$c = 'Set-'+'Alias'\n. $c s sv" + set, "x", "~'a'@3"},
		{"$c = 'Set-'+'Alias'\n.$c s sv" + set, "x", "~'a'@3"},
		{"$c = Get-Command ('Set-Ali'+'as')\n& $c s sv" + set, "x", "~'a'@3"},
		{"$c = $ExecutionContext.InvokeCommand.GetCommand('Set-Ali'+'as', 'Cmdlet')\n& $c s sv" + set, "x", "~'a'@3"},
		{"Write-Output \"$(& ('Set-Ali'+'as') s sv)\"" + set, "x", "~'a'@2"},
		{"Write-Output \"$(. ('Set-Ali'+'as') s sv)\"" + set, "x", "~'a'@2"},
		{"Set-Item ('ali'+'as:s') Set-Variable" + set, "x", "~'a'@2"},
		{"New-Item -Path ('ali'+'as:') -Name s -Value Set-Variable" + set, "x", "~'a'@2"},
		{"Set-Content ('func'+'tion:f') 'Set-Alias s sv'\n. f" + set, "x", "~'a'@3"},
		{"Set-Location ('ali'+'as:')\nNew-Item s -Value Set-Variable" + set, "x", "~'a'@3"},
		{"$ExecutionContext.InvokeProvider.Item.New('ali'+'as:', 's', '', 'Set-Variable', $false)" + set, "x", "~'a'@2"},
		{"$x = 'a'\n$ExecutionContext.InvokeProvider.Item.Set('vari'+'able:x', 'b')\n", "x", "~'a'@1"},
		{"[powershell]::Create('CurrentRunspace').AddCommand('Set-Ali'+'as').AddArgument('s').AddArgument('sv').Invoke()" + set, "x", "~'a'@2"},
		{"[powershell]::Create('CurrentRunspace').AddScript('Set-Ali'+'as s sv', $false).Invoke()" + set, "x", "~'a'@2"},
		// Reflection reaches ScriptBlock.Create, and ForEach-Object runs
		// the block in the file's own scope.
		{"$sb = {}.GetType().GetMethod('Create').Invoke($null, @('Set-Alias s sv'))\n1 | % $sb" + set, "x", "~'a'@3"},
		{"$m = {}.GetType().GetMethods() | Where-Object Name -eq ('Cre'+'ate')\n$sb = $m.Invoke($null, @('Set-Alias s sv'))\n1 | % $sb" + set, "x", "~'a'@4"},
		{"$sb = {}.GetType().InvokeMember('Create', 'InvokeMethod,Public,Static', $null, $null, @('Set-Alias s sv'))\n1 | % $sb" + set, "x", "~'a'@3"},
		{"$sb = {}.GetType().GetMember('Create')[0].Invoke($null, @('Set-Alias s sv'))\n1 | % $sb" + set, "x", "~'a'@3"},
		{"$sb = {}.GetType().GetMethod('Create').Invoke($null, @('Set-Alias s sv'))\nInvoke-Command -NoNewScope $sb" + set, "x", "~'a'@3"},
		// Get-Command with a name it cannot read may return a Definer,
		// which a later command may run.
		{"Get-Command ('Set-Ali'+'as')\n$x = 'a'\n", "x", "~'a'@2"},
		{"gcm -Name $n\n$x = 'a'\n", "x", "~'a'@2"},
		// A bare word, a block and a script file's name keep the names
		// after them: pwsh resolves no name that ends in .ps1 or .psm1 to
		// a cmdlet or an alias, so what it runs is a file, outside the
		// file read.
		{"$a = 'x'\n& git status\n. ./defs.ps1\n$b = 'y'\n", "$[*]", "~'x'@1, y@4"},
		{"$a = 'x'\n. \"$PSScriptRoot\\defs.ps1\"\n& \"$d/build.PS1\" -v\n.\"$d/m.psm1\"\n& { 1 }\n$b = 'y'\n", "$[*]", "~'x'@1, y@6"},
		{"$a = 'x'\n& \"Set-Alias.ps1\" s sv\n$b = 'y'\n", "$[*]", "~'x'@1, y@3"},
		{"$a = 'x'\n& \"$c.ps1\"x\n$b = 'y'\n", "$[*]", "~'x'@1, ~'y'@3"},
		// An item cmdlet that reads or removes, and Get-Command with a
		// name it can read, define nothing.
		{"$a = Get-ChildItem $d\nRemove-Item $p\n$c = Get-Command git\nif (Get-Command git -ErrorAction SilentlyContinue) {}\n$b = 'y'\n", "b", "y@5"},
		{"Set-Location $d\nRemove-Item b\n$b = 'y'\n", "b", "y@3"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}

// Code that reaches the engine by reflection, by a member it names at run
// time or by code it compiles may define any command, so every name of the
// file is not literal: a member or a string that holds invoke, in any
// case, or a word given to ForEach-Object that does; a . or a :: before a
// variable, a bracket or a string that is not plain; ForEach-Object, %,
// .ForEach or .Where given anything but a plain name or a block; and
// Add-Type with anything but -AssemblyName and plain names. pwsh 7.7.0
// ends each of the first twelve rows, the review's, with x=b. Planted
// breaks: the member's invoke ignored, the string's invoke ignored, the
// lookup's invoke word ignored, a dashed word read as an invoke word; a
// member named at run time ignored, a Source read as one; a Lookups mark
// counted outside a pipe, a member form's bracket not stepped into, a
// lookup not ended at its |, a nested block's arguments read as its own;
// a lookup in a function's body not ended at a line's end, or ended at
// one a , or a backtick goes on past, or a backtick that ends a line read
// as a name; Add-Type's name read as an argument, Loads ignored, a
// parameter after Loads read as plain.
func TestReflection(t *testing.T) {
	const set = "\n$x = 'a'\ns x 'b'\n"
	for _, c := range []struct{ src, path, want string }{
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$m.Invoke($null, @(,('Set-Ali'+'as s sv -Scope Global'))).Invoke()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$m = [System.Reflection.RuntimeReflectionExtensions]::GetRuntimeMethod({}.GetType(), 'Create', [type[]]@([string]))\n$m.Invoke($null, @(,('Set-Ali'+'as s sv -Scope Global'))).Invoke()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$m = [System.Reflection.RuntimeReflectionExtensions]::GetRuntimeMethods({}.GetType()) | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$m.Invoke($null, @(,('Set-Ali'+'as s sv -Scope Global'))).Invoke()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$ExecutionContext.InvokeCommand.PSObject.Methods['Invoke'+'Script'].Invoke(('Set-Ali'+'as s sv -Scope Global')) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$n = 'Invoke'+'Member'\n$sb = {}.GetType().$n('Create', [System.Reflection.BindingFlags]'InvokeMethod,Public,Static', $null, $null, @(,('Set-Ali'+'as s sv -Scope Global')))\n$sb.Invoke()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@4"},
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[string,object]], $m)\n$d.Invoke(('Set-Ali'+'as s sv -Scope Global')).Invoke()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@4"},
		{"$ExecutionContext.InvokeCommand.('Invoke'+'Script')(('Set-Ali'+'as s sv -Scope Global')) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"@($ExecutionContext.InvokeCommand).ForEach(('Invoke'+'Script'), ('Set-Ali'+'as s sv -Scope Global')) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$ExecutionContext.InvokeCommand | % ('Invoke'+'Script') ('Set-Ali'+'as s sv -Scope Global') | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"[runspace]::DefaultRunspace.CreateNestedPipeline(('Set-Ali'+'as s sv -Scope Global'), $false).Invoke() | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"$host.Runspace.CreateNestedPipeline(('Set-Ali'+'as s sv -Scope Global'), $false).Invoke() | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"Add-Type -TypeDefinition ('public static class C9 { public static void F() { System.Management.Automation.Script'+'Block.Create(\"Set-Ali\"+\"as s sv -Scope Global\").Invoke(); } }')\n[C9]::F()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		// Each clause alone.
		{"$d.DynamicInvoke(1)" + set, "x", "~'a'@2"},
		{"$n = 'InvokeScript'" + set, "x", "~'a'@2"},
		{"$m | % Invoke" + set, "x", "~'a'@2"},
		{"$o.$n()" + set, "x", "~'a'@2"},
		{"[t]::$m()" + set, "x", "~'a'@2"},
		{"$o.('a'+'b')()" + set, "x", "~'a'@2"},
		{"$o.\"$n\"()" + set, "x", "~'a'@2"},
		{"$l | % ('a'+'b')" + set, "x", "~'a'@2"},
		{"$l | foreach $n" + set, "x", "~'a'@2"},
		{"ForEach-Object -InputObject $o -MemberName Name" + set, "x", "~'a'@2"},
		{"$l | ForEach-Object -MemberName $n" + set, "x", "~'a'@2"},
		{"function f {\n$l | ForEach-Object `\n  -MemberName $n\n}" + set, "x", "~'a'@5"},
		{"function f {\nAdd-Type -AssemblyName System.Web,\n  $n\n}" + set, "x", "~'a'@5"},
		{"$l.ForEach($n)" + set, "x", "~'a'@2"},
		{"$l.Where([int])" + set, "x", "~'a'@2"},
		{"Add-Type 'public class C {}'" + set, "x", "~'a'@2"},
		{"Add-Type -TypeDefinition 'public class C {}'" + set, "x", "~'a'@2"},
		{"Add-Type -Path ./c.dll" + set, "x", "~'a'@2"},
		{"Add-Type -AssemblyName $n" + set, "x", "~'a'@2"},
		{"Add-Type -AssemblyName System.Web -PassThru" + set, "x", "~'a'@2"},
		// Members, lookups and assemblies the reader reads keep their
		// reads.
		{"$h.Keys\n$h.'k'\n$s = $i % $n\nforeach ($v in $l) {}\n$l | % Trim | Write-Output $v\n" +
			"$l | % { git commit -m $msg }\n$l | ForEach-Object -Parallel { $_ } -ThrottleLimit 4\n" +
			"@(1).ForEach({ $_ }).Where('Name')\nGet-Command Invoke-Build -ErrorAction SilentlyContinue\n" +
			"Invoke-WebRequest $u\n. \"$d/m.psm1\"\nAdd-Type -AssemblyName System.IO.Compression\n" +
			"Add-Type -AN System.Windows.Forms, System.Drawing | Write-Output $v\nfunction f {\n$l | % Trim\n$v | Out-Null\n}\n$l | ForEach-Object `\n  -Parallel { $_ }\n" +
			"Add-Type -AssemblyName System.Web\n$v | Out-Null\n$b = 'y'\n", "b", "y@22"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}

// A call, a static member or a type object reaches the engine unless it is
// on a short list of pure members and types, so the file's code is what
// the reader reads by construction rather than by a list of the ways
// around it. Every other one makes every name of the file not literal: a
// method called, with a ( or a block, whose name is not one of Pure, as
// .GetType() or .Set('x', 'b'); after a ::, a member that PureTypes does
// not list for the type literal before it; a . after a type literal of
// any other type; the PSObject member; the member name a Calls lookup is
// given, as % Set x b; Select-Object and Group-Object given anything but
// plain names, blocks and plain calculated properties; and -ExpandProperty
// given anything but a plain name, a wildcard counting as not plain. The
// member is read past blanks, comments and a backtick that ends its line.
// pwsh 7.7.0 ends each of the first 30 rows, verify pass 8's, with x=b,
// and verify pass 9's and 10's routes as their rows say. Planted breaks: Pure
// ignored for a call, PureTypes ignored, a pure type's members not held
// to its list, a :: through a value read as a type's, a type object's
// member ignored, PSObject ignored, a generic call's types not stepped
// over, a block not read as a call, the member read only when glued, the
// backtick not stepped over, a Source read where a blank stands after the
// mark, the Calls name ignored, a parameter's name read as the Calls
// name, a block not ending the Calls name's place, .ForEach out of Calls,
// -ExpandProperty, Select-Object or Group-Object out of Lookups, a
// calculated property let through whole or refused whole, a block in it
// refused, a parameter's prefix not held to the name it spells, a lookup
// read after a dash, an index read as a type literal, a dotted attribute
// read as a call, an index read as an attribute, the sigil form of
// Definers ignored, a quoted member's name not read as a Lookup's,
// Add-Member or Update-TypeData out of Lookups.
func TestPureMembersOnly(t *testing.T) {
	const set = "\n$x = 'a'\ns x 'b'\n"
	for _, c := range []struct{ src, path, want string }{
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[string,object]], $m)\n$sb = [Linq.Enumerable]::First([Linq.Enumerable]::Select([string[]]@('Set-Ali'+'as s sv'), $d))\nInvoke-Command -NoNewScope $sb\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                           // d1
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = $m.CreateDelegate([Func[string,object]])\n$sb = [Linq.Enumerable]::First([Linq.Enumerable]::Select([string[]]@('Set-Ali'+'as s sv -Scope Global'), $d))\nNew-Module -ScriptBlock $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                  // d2
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\nNew-Module -ScriptBlock $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                 // d3
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$sb = [Array]::ConvertAll([string[]]@('Set-Ali'+'as s sv -Scope Global'), $m.CreateDelegate([Converter[string,object]]))[0]\nNew-Module -ScriptBlock $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@4"},                                                                                   // d4
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$l = [Collections.Generic.List[string]]::new()\n$l.Add('Set-Ali'+'as s sv -Scope Global')\n$sb = $l.ConvertAll($m.CreateDelegate([Converter[string,object]]))[0]\nNew-Module -ScriptBlock $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@6"},                                              // d5
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$t = [Threading.Tasks.Task[object]]::new($d)\n$t.RunSynchronously()\nNew-Module -ScriptBlock $t.Result | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@6"},                                           // d6
		{"$t = $ExecutionContext.GetType().Assembly.GetType('System.Management.Automation.Script'+'Block')\n$m = $t.DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\nNew-Module -ScriptBlock ([Lazy[object]]::new($d).Value) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},  // d7
		{"$a = [System.Management.Automation.Language.Parser]::ParseInput(('Set-Ali'+'as s sv -Scope Global'), [ref]$null, [ref]$null)\n$g = $a.GetType().DeclaredMethods | ? { $_.Name -eq ('GetScript'+'Block') }\n$d = [delegate]::CreateDelegate([Func[object]], $a, $g)\nNew-Module -ScriptBlock ([Lazy[object]]::new($d).Value) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"}, // d8
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\nMeasure-Command $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                         // r2
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\n1 | Where-Object $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                        // r3
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\n1 | Sort-Object $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                         // r4
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\n$p = $sb.GetSteppablePipeline()\n$p.Begin($false)\n$p.End()\n$x = 'a'\ns x 'b'\n", "x", "~'a'@7"},                                                            // r5
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\n1 | Select-Object @{n='n';e=$sb} | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                            // r6
		{"$m = {}.GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\n$sb = [Lazy[object]]::new($d).Value\nInvoke-Command $sb\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                                     // r7
		{"$x = 'a'\n$ExecutionContext.SessionState.PSObject.Properties['PSVar'+'iable'].Value.Set('x', 'b')\n", "x", "~'a'@1"},                                                        // v3
		{"$x = 'a'\n$ss = $ExecutionContext.SessionState\n$ss.GetType().GetProperty('PSVar'+'iable').GetValue($ss).Set('x', 'b')\n", "x", "~'a'@1"},                                   // v4
		{"$x = 'a'\n$ic = $ExecutionContext.PSObject.Properties['Inv'+'okeCommand'].Value\n$null = $ic.ExpandString('$(Set-Vari'+'able x b)')\n", "x", "~'a'@1"},                      // v7
		{"$ic = $ExecutionContext.PSObject.Properties['Inv'+'okeCommand'].Value\n$null = $ic.ExpandString('$(Set-Ali'+'as s sv -Scope Global)')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"}, // v8
		{"$x = 'a'\n($ExecutionContext.SessionState | Select-Object -ExpandProperty ('PSVar'+'iable')).Set('x', 'b')\n", "x", "~'a'@1"},                                               // e1
		{"$x = 'a'\n[System.Management.Automation.SessionState].GetProperty('PSVar'+'iable').GetValue($ExecutionContext.SessionState).Set('x', 'b')\n", "x", "~'a'@1"},                // e2
		{"$x = 'a'\n$ic = $ExecutionContext | Select-Object -ExpandProperty ('Inv'+'okeCommand')\n$null = $ic.ExpandString('$(Set-Vari'+'able x b)')\n", "x", "~'a'@1"},               // e3
		{"$t = [AppDomain]::CurrentDomain.GetAssemblies().DefinedTypes | ? FullName -eq ('System.Management.Automation.Script'+'Block')\n$m = $t.DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\nNew-Module -ScriptBlock ([Lazy[object]]::new($d).Value) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                                // e4
		{"$x = 'a'\n$ss = $ExecutionContext | Select-Object -ExpandProperty SessionState\n$pv = $ss | Select-Object -ExpandProperty ('PSVar'+'iable')\n$pv.Set('x', 'b')\n", "x", "~'a'@1"},                                                                                                                                                                                                                                                                                                                       // e6
		{"$ic = $ExecutionContext | Select-Object -ExpandProperty ('Inv'+'okeCommand')\n$null = $ic.ExpandString('$(Set-Ali'+'as s sv -Scope Global)')\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},                                                                                                                                                                                                                                                                                                                      // e7
		{"$t = [AppDomain]::CurrentDomain.GetAssemblies().DefinedTypes | ? FullName -eq ('System.Management.Automation.Script'+'Block')\n$m = $t.DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$sb = [Array]::ConvertAll([string[]]@('Set-Ali'+'as s sv -Scope Global'), $m.CreateDelegate([Converter[string,object]]))[0]\n1 | Where-Object $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                                // e8
		{"$x = 'a'\n$ExecutionContext.SessionState | Select-Object -ExpandProperty PSVar* | % Set x b\n", "x", "~'a'@1"},                                                                                                                                                                                                                                                                                                                                                                                          // w2
		{"$x = 'a'\n$ExecutionContext.SessionState | Select-Object -ExpandProperty PSVar* | ForEach-Object Set x b\n", "x", "~'a'@1"},                                                                                                                                                                                                                                                                                                                                                                             // w3
		{"$x = 'a'\n$ic = $ExecutionContext | Select-Object -ExpandProperty Inv*Command\n$null = $ic.ExpandString('$(Set-Vari'+'able x b)')\n", "x", "~'a'@1"},                                                                                                                                                                                                                                                                                                                                                    // w5
		{"$ms = [System.Reflection.RuntimeReflectionExtensions]::GetRuntimeMethods([type]('System.Management.Automation.Script'+'Block'))\n$m = $ms | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]::CreateDelegate([Func[object]], ('Set-Ali'+'as s sv -Scope Global'), $m)\nNew-Module -ScriptBlock ([Lazy[object]]::new($d).Value) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},                                                                                                             // z1
		{"$ms = [System.Reflection.RuntimeReflectionExtensions]::GetRuntimeMethods([type]('System.Management.Automation.Script'+'Block'))\n$m = $ms | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$p = [Linq.Expressions.Expression]::Constant(('Set-Ali'+'as s sv -Scope Global'))\n$f = [Linq.Expressions.Expression]::Lambda([Func[object]], [Linq.Expressions.Expression]::Call($m, $p)).Compile()\nNew-Module -ScriptBlock ([Lazy[object]]::new($f).Value) | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@6"}, // z2
		// Each clause alone.
		{"$o.GetType()" + set, "x", "~'a'@2"},
		{"$o.Make[string]()" + set, "x", "~'a'@2"},
		{"$a[$o.Make()]" + set, "x", "~'a'@2"},
		{"$o.'Set'(1)" + set, "x", "~'a'@2"},
		{"$o.PSObject" + set, "x", "~'a'@2"},
		{"[AppDomain]::CurrentDomain" + set, "x", "~'a'@2"},
		{"$t::Join(',', $l)" + set, "x", "~'a'@2"},
		{"$a[0]::Join(',', $l)" + set, "x", "~'a'@2"},
		{"[AppDomain].Assembly" + set, "x", "~'a'@2"},
		{"$l | % GetType" + set, "x", "~'a'@2"},
		{"$l | ForEach-Object -MemberName GetType" + set, "x", "~'a'@2"},
		{"$l.ForEach('GetType')" + set, "x", "~'a'@2"},
		{"$s | Select-Object -ExpandProperty $n" + set, "x", "~'a'@2"},
		{"$s | select -exp PSVar* | Out-Null" + set, "x", "~'a'@2"},
		// Verify pass 9: a member past a blank or a backtick that ends
		// its line (V1, C2), and past a comment, which the lexer refuses; a pure type's static member not on
		// its list (V2, V4, V6); Remove (V3); a call with a block (C1).
		{"$m = {}. GetType().DeclaredMethods | ? { $_.Name -eq 'Create' -and $_.IsPublic }\n$d = [delegate]:: CreateDelegate([Func[string,object]], $m)\n$sb = [Linq.Enumerable]:: First([Linq.Enumerable]:: Select([string[]]@('Set-Ali'+'as s sv'), $d))\nNew-Module -ScriptBlock $sb | Out-Null\n$x = 'a'\ns x 'b'\n", "x", "~'a'@5"},
		{"$y = [AppDomain]:: CurrentDomain\n$x = 'a'\n", "x", "~'a'@2"},
		{"$y = $o.`\nGetType()\n$x = 'a'\n", "x", "~'a'@3"},
		{"$y = $o. GetType()" + set, "x", "~'a'@2"},
		{"$y = $o?.GetType()" + set, "x", "~'a'@2"},
		{"$y = {}.<#c#>GetType()" + set, "x", "error: f: line 1" + commentLost},
		// Verify pass 11's Q3: a comment after a mark made the values
		// before it not literal; it now refuses the file at the lexer.
		{"$x = 'a'\n$y = $o.<#c#>Length\n", "x", "error: f: line 2" + commentLost},
		{"$y = [string]::<#c#>Create(1, 'a', $d)" + set, "x", "error: f: line 1" + commentLost},
		{"$y = [string]:: `\nCreate(1, 'a', $d)" + set, "x", "~'a'@3"},
		{"$ic = ($ExecutionContext | Group-Object ('Inv'+'okeCommand')).Values[0]\n$x = 'a'\n$null = [Array]::ConvertAll([string[]]@('$(Set-Vari'+'able x b)'), [Converter[string,string]]$ic.ExpandString)\n", "x", "~'a'@2"},
		{"$x = 'a'\n[Environment]::FailFast('m')\n$x = 'b'\n", "x", "~'b'@3"},
		{"$y = [regex]::Replace('a', 'a', $e)" + set, "x", "~'a'@2"},
		{"$y = [Math]::Create()" + set, "x", "~'a'@2"},
		{"$y = [Array]::ConvertAll($l, $c)" + set, "x", "~'a'@2"},
		{"$y.Remove('x')" + set, "x", "~'a'@2"},
		{"$y = [string]::$n" + set, "x", "~'a'@2"},
		{"$x = 'a'\n($ExecutionContext.SessionState | Group-Object ('PSVar'+'iable')).Values[0].Remove('x')\n", "x", "~'a'@1"},
		{"$x = 'a'\n($ExecutionContext.SessionState | Select-Object @{n='p';e=('PSVar'+'iable')}).p.Remove('x')\n", "x", "~'a'@1"},
		{"$x = 'a'\n$p = @{ExpandProperty = ('PSVar'+'iable')}\n($ExecutionContext.SessionState | Select-Object @p).Remove('x')\n", "x", "~'a'@1"},
		// G1: Group-Object and Select-Object given a name the reader
		// cannot read, a calculated property's among them, or a splat.
		{"$x = 'a'\n($ExecutionContext.SessionState | Group-Object ('PSVar'+'iable')).Values[0].ToString()\n", "x", "~'a'@1"},
		{"$x = 'a'\n($ExecutionContext.SessionState | Select-Object @{n='p';e=('PSVar'+'iable')}).p.ToString()\n", "x", "~'a'@1"},
		{"$x = 'a'\n$p = @{ExpandProperty = ('PSVar'+'iable')}\n($ExecutionContext.SessionState | Select-Object @p).ToString()\n", "x", "~'a'@1"},
		{"$x = 'a'\n$s | group -Property $n -AsHashTable\n", "x", "~'a'@1"},
		{"$x = 'a'\n$s | select @{n='p';e=$n}\n", "x", "~'a'@1"},
		{"$x = 'a'\n$s | select @{n='p';e={ 1 }}, @(1)\n", "x", "~'a'@1"},
		// Verify pass 10: a <# after a mark glued to ] or to a $ inside a
		// word is a command argument's word in pwsh, and the lines after
		// it run (P1: k1b, k4, m3); a quoted .'ForEach'( is a Lookup and a
		// Calls (P2: k6, k7, n5); Add-Member names a member (P3: n4).
		{"$x = 'a'\nWrite-Output [int]::<#\nSet-Variable x b\n#>Parse\n", "x", "error: f: line 2" + commentLost},
		{"$x = 'a'\nWrite-Output [int]?.<#\nSet-Variable x b\n#>\n", "x", "error: f: line 2" + commentLost},
		{"$x = 'a'\nWrite-Output a$o?.<#\nSet-Variable x b\n#>\n", "x", "error: f: line 2" + commentLost},
		{"$x = 'a'\n$t = @({}).'ForEach'('GetType')\n", "x", "~'a'@1"},
		{"$x = 'a'\n$ss = $ExecutionContext.SessionState\nAdd-Member -InputObject $ss -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n" +
			"$l = [Collections.Generic.List[string]]@('x')\n$l.'ForEach'([Action[string]]$ss.Foo.Remove)\n", "x", "~'a'@1"},
		{"$x = 'a'\n$l = [Collections.Generic.List[string]]@('x')\n$l.\"ForEach\"([Action[string]]$m)\n", "x", "~'a'@1"},
		{"$x = 'a'\n$l.'ForEach'([Action[string]]$m)\n", "x", "~'a'@1"},
		{"$x = 'a'\n$ss = $ExecutionContext.SessionState\nAdd-Member -InputObject $ss -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "~'a'@1"},
		{"$x = 'a'\nUpdate-TypeData -TypeName T -MemberType AliasProperty -MemberName Foo -Value $n\n", "x", "~'a'@1"},
		// V5: a default parameter value sets a variable through a common
		// parameter, for every command after it.
		{"$x = 'a'\n$PSDefaultParameterValues['*:Out'+'Variable'] = 'x'\nWrite-Output b | Out-Null\n", "x", "~'a'@1"},
		{"$x = 'a'\n$PSDefaultParameterValues.Add('*:Out'+'Variable', 'x')\nWrite-Output b | Out-Null\n", "x", "~'a'@1"},
		{"$PSDefaultParameterValues['*:Out'+'Variable'] = 'x'\n$x = 'a'\nWrite-Output b | Out-Null\n", "x", "~'a'@2"},
		{"$global:PSDefaultParameterValues['*:OutVariable'] = 'x'\n$x = 'a'\nWrite-Output b | Out-Null\n", "x", "~'a'@2"},
		{"${PSDefaultParameterValues}['*:OutVariable'] = 'x'\n$x = 'a'\nWrite-Output b | Out-Null\n", "x", "~'a'@2"},
		{"(Get-Variable PSDefaultParameterValues).Value['*:OutVariable'] = 'x'\n$x = 'a'\nWrite-Output b | Out-Null\n", "x", "~'a'@2"},
		{"$x = 'a'\n$l.ConvertAll{ $_ }\n", "x", "~'a'@1"},
		{"$x = 'a'\n$l.M[string]{ $_ }\n", "x", "~'a'@1"},
		// Pure members and types, indices and attributes keep their reads.
		{"$s.Trim().Split(',').Replace('a', 'b')\n$l.Add(1)\n$h.ContainsKey('k')\n$h.GetEnumerator()\n" +
			"[string]::Join(',', $l)\n[System.String[]]::new(2)\n[Math]::Round(1.5)\n" +
			"[System.StringComparison]::OrdinalIgnoreCase\n[IO.Path]::Combine('a', 'b')\n[string].Name\n" +
			"$a[0].Name\n$a[0].Trim()\n$o.Name\n$l | % Trim\n$l | % Replace a b\n$l.ForEach('Trim')\n" +
			"$l | ForEach-Object -MemberName Trim\n$l | ForEach-Object -Process { $_ }\n" +
			"$l | ForEach-Object { $_ } -ErrorAction Stop\n$h[a].Length\n" +
			"$s | Select-Object -ExpandProperty Name\n$s | select -exp Name -First 1\n" +
			"Write-Output -Expiration $d\nfunction f {\n[System.Diagnostics.DebuggerHidden()]\nparam()\n}\n" +
			"$y = $o.Name <#c#>\n$y = ($s).Length;<#c#>\n$y = [Math]:: Max(1, 2)\n$l.ForEach{ $_ }\n" +
			"$y = $l.Where{ $_ }\n. ./defs.ps1\n. f(1)\n$l | Select-Object Name, Id -First 1 -Unique\n" +
			"$l | select @{n='p'; e={ $_.Name }}, @{Name='q'; Expression='Id'} -ErrorAction Ignore\n" +
			"$l | Group-Object -Property Name -AsHashTable\nGet-Thing -Group $g\n$PSDefaultParameterValuesX = 1\n" +
			"$b = 'y'\n", "b", "y@40"},
		// A calculated property over several lines, P4 of verify pass 10,
		// and Add-Member and Update-TypeData with plain arguments keep
		// their reads.
		{"$l | Select-Object @{\n  n = 'p'\n  e = { $_.Name }\n}, @{\n  Name = 'q'; Expression = 'Id'\n}\n" +
			"Add-Member -MemberType NoteProperty -Name n -Value 1\n" +
			"Update-TypeData -TypeName T -MemberType AliasProperty -MemberName Foo -Value Name\n$b = 'y'\n", "b", "y@9"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}

// commentLost is the lexer's refusal of a # or <# that may be a word's.
const commentLost = ": a comment opens here and runs to the end of the file, so the lexer lost its place and cannot tell comments from code after it; " +
	"a construct it does not understand, such as a heredoc or a regular expression, holds a quote or a comment's opener (docs/reference.md#comment)"

// Each row is a file run in pwsh 7.7.0 (verify pass 11's to 13's cases and
// fix round 12's to 14's), with what pwsh left in the variable at path: x,
// or b for the rows that hide a default of OutVariable b, where pwsh's empty
// b means the hidden line ran. A # or <# opens a comment only at a line's
// start or after a blank, a lone CR or a ;, none of them escaped, and outside
// a [...] (w, n); anywhere else the lexer refuses the file (lost@ and the
// line), as pwsh may read it as a word's or an assembly name's. Past a , in
// [...] a quote refuses too (n11 to n17), and a here string opens only at a
// line's start or after a blank, a lone CR or one of ; ( { , & (h, m, w12,
// w13, w39). A word that is --% once its backticks and empty strings are
// dropped stops parsing (vp13/v03 to v20), which the lexer refuses, and a
// ${...} inside a double quoted string is a name, not code (vp13/s).
// Where pwsh ran a line errata could read as a comment, the read is a
// refusal or not literal; a literal read is pwsh's value, unless pwsh failed
// to parse the file (an empty x). Planted breaks: a ) read as a token's
// start before #; the escape before a blank or a line end ignored; NotIn
// left out; RawList ignored; a here string's After left out; the forms of
// --% after a backtick left out; Dropped left out; Braced left out; a
// string's code read inside a braced name (fix14/t10).
func TestCasesAgainstPwsh(t *testing.T) {
	for _, c := range []struct{ name, src, path, pwsh, want string }{
		{"a01", "$x = 'a'\nWrite-Output a #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a02", "$x = 'a'\nWrite-Output a\t#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a03", "$x = 'a'\nWrite-Output a;#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a04", "$x = 'a'\nWrite-Output a\n#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a05", "$x = 'a'\nWrite-Output a\r#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a06", "$x = 'a'\n$y = 1 #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a07", "$x = 'a'\n$y = 1\t#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a08", "$x = 'a'\n$y = 1;#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a09", "$x = 'a'\n$y = (1\n#c; Set-Variable x b\n)\n", "x", "a", "a@1"},
		{"a10", "$x = 'a'\n$y = 1\r#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a11", "$x = 'a'\nWrite-Output a\r\n#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a12", "$x = 'a'\n$y = $x.Length #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a13", "$x = 'a'\nWrite-Output \"a\" #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a14", "$x = 'a'\nWrite-Output a$(1) #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a15", "$x = 'a'\nWrite-Output a${o} #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a16", "$x = 'a'\nif (1) {} #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a17", "$x = 'a'\nif (1) {};#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"a18", "$x = 'a'\nWrite-Output a$(1);#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"b01", "$x = 'a'\nWrite-Output a <#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b02", "$x = 'a'\nWrite-Output a\t<#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b03", "$x = 'a'\nWrite-Output a;<#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b04", "$x = 'a'\n$y = 1 <#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b05", "$x = 'a'\n$y = 1;<#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b06", "$x = 'a'\nWrite-Output a\r<#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b07", "$x = 'a'\nWrite-Output a$(1) <#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b08", "$x = 'a'\nif (1) {} <#\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"b09", "$x = 'a'\n$o = 1\n$y = $o. <#\nSet-Variable x b\n#>\n", "x", "", "~'a'@1"},
		{"c01", "Write-Output a`).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "refused@1"},
		{"c02", "Write-Output a`}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "refused@1"},
		{"c03", "Write-Output a` $o.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c04", "Write-Output a${o}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c05", "Write-Output a$(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c06", "Write-Output $o\u00ac.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c07", "Write-Output (1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c08", "Write-Output {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c09", "$a = 's'\nWrite-Output $a.Trim().<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@2"},
		{"c10", "Write-Output @().<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c11", "Write-Output \"$(1).<#\"\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "~'y'@4"},
		{"c12", "Write-Output a(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c13", "Write-Output a$o.b().<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c14", "Write-Output a@(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c15", "Write-Output $o\u00a0.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c16", "if (1) {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c17", "do {} until (1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c18", "function f {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c19", "try {} finally {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c20", "foreach ($i in 1) {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c21", "switch (1) {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c22", "Write-Output a{}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c24", "$y = @\"\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "refused@1"},
		{"c26", "Write-Output a,(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c27", "Write-Output -InputObject:(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c28", "class C {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c29", "while (0) {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c31", "& {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c36", "Write-Output $(1).<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@1"},
		{"c38", "param().<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c39", "filter f {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c40", "enum E { A }.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c41", "trap {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c42", "if (0) {} else {}.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c43", "Write-Output a$o?.Trim().<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"c44", "$o = ' s'\nWrite-Output $o.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "y", "lost@2"},
		{"ctl", "$PSDefaultParameterValues['*:OutVariable'] = 'b'\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "~'y'@2"},
		{"d1", "$x = 'a'\nWrite-Output a$(1)<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d2", "$x = 'a'\nWrite-Output a${o}<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d3", "$x = 'a'\nWrite-Output a`;<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d4", "$x = 'a'\nWrite-Output a` <#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d5", "$x = 'a'\nWrite-Output a$(1)$o.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d6", "$x = 'a'\nWrite-Output a`(<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d8", "$x = 'a'\nWrite-Output a`|<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"d9", "$x = 'a'\nWrite-Output a`)<#\nSet-Variable x b\n#>\n", "x", "b", "refused@2"},
		{"e01", "$x = 'a'\nWrite-Output a{#c; Set-Variable x b\n}\n", "x", "a", "lost@2"},
		{"e02", "$x = 'a'\nWrite-Output a(#c; Set-Variable x b\n1)\n", "x", "a", "lost@2"},
		{"e03", "$x = 'a'\nWrite-Output a|#c; Set-Variable x b\n", "x", "", "lost@2"},
		{"e04", "$x = 'a'\nWrite-Output a,#c; Set-Variable x b\n", "x", "", "lost@2"},
		{"e05", "$x = 'a'\nWrite-Output a&#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"e06", "$x = 'a'\nWrite-Output (1)#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"e07", "$x = 'a'\n$y = @{#c; Set-Variable x b\n}\n", "x", "a", "lost@2"},
		{"e08", "$x = 'a'\n$y = (#c; Set-Variable x b\n1)\n", "x", "a", "lost@2"},
		{"e09", "$x = 'a'\nWrite-Output a\u000b#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"e10", "$x = 'a'\nWrite-Output a\f#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"e11", "$x = 'a'\nWrite-Output 'a'#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"e12", "$x = 'a'\nforeach ($i in 1) {#c; Set-Variable x b\n}\n", "x", "a", "lost@2"},
		{"e5", "Write-Output a$(1)$o.<#\n$PSDefaultParameterValues['*:OutVariable'] = 'b'\n#>Trim\n$b = 'y'\nWrite-Output z | Out-Null\n", "b", "", "lost@1"},
		{"g1", "$x = 'a'\nWrite-Output a$(1)#c; Set-Variable x b\n", "x", "b", "lost@2"},
		{"g2", "$x = 'a'\nWrite-Output a${o}#c; Set-Variable x b\n", "x", "b", "lost@2"},
		{"g3", "$x = 'a'\nWrite-Output a` #c; Set-Variable x b\n", "x", "b", "lost@2"},
		{"k01", "$x = 'a'\n$y = [int <#\nSet-Variable x b\n#>]\n", "x", "a", "lost@2"},
		{"k02", "$x = 'a'\n$h = @{a=1 <#\nSet-Variable x b\n#>}\n", "x", "a", "a@1"},
		{"k04", "$x = 'a'\nWrite-Output a$(1 <#\nSet-Variable x b\n#>)\n", "x", "a", "a@1"},
		{"k05", "$x = 'a'\nWrite-Output -- #c; Set-Variable x b\n", "x", "a", "a@1"},
		{"k06", "$x = 'a'\nWrite-Output a, #c; Set-Variable x b\n", "x", "", "a@1"},
		{"k07", "$x = 'a'\nWrite-Output \"$(1 <#\nSet-Variable x b\n#>)\"\n", "x", "a", "a@1"},
		{"k08", "$x = 'a'\nWrite-Output a | #c; Set-Variable x b\n", "x", "", "a@1"},
		{"p01", "$x = 'a'\nWrite-Output a`).<#\nSet-Variable x b\n#>\n", "x", "b", "refused@2"},
		{"p02", "$x = 'a'\nWrite-Output a`}.<#\nSet-Variable x b\n#>\n", "x", "b", "refused@2"},
		{"p03", "$x = 'a'\nWrite-Output a` $o.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p04", "$x = 'a'\nWrite-Output a${o}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p05", "$x = 'a'\nWrite-Output a$(1).<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p06", "$x = 'a'\nWrite-Output $o\u00ac.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p07", "$x = 'a'\nWrite-Output (1).<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p07b", "$x = 'a'\nWrite-Output (1).<#\nSet-Variable x b\n#>ToString()\n", "x", "a", "lost@2"},
		{"p08", "$x = 'a'\nWrite-Output {}.<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p09", "$x = 'a'\n$a = 's'\nWrite-Output $a.Trim().<#\nSet-Variable x b\n#>\n", "x", "", "lost@3"},
		{"p10", "$x = 'a'\nWrite-Output @().<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p11", "$x = 'a'\nWrite-Output \"$(1).<#\"\nSet-Variable x b\n#>\n", "x", "b", "~'a'@1"},
		{"p12", "$x = 'a'\nWrite-Output a(1).<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p13", "$x = 'a'\nWrite-Output a$o.b().<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p14", "$x = 'a'\nWrite-Output a@(1).<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p15", "$x = 'a'\nWrite-Output $o\u00a0.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p16", "$x = 'a'\nif (1) {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p17", "$x = 'a'\ndo {} until (1).<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p18", "$x = 'a'\nfunction f {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p19", "$x = 'a'\ntry {} finally {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p20", "$x = 'a'\nforeach ($i in 1) {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p21", "$x = 'a'\nswitch (1) {}.<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p22", "$x = 'a'\nWrite-Output a{}.<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p24", "$x = 'a'\n$y = @\"\n$(1).<#\n\"@\nSet-Variable x b\n#>\n", "x", "b", "~'a'@1"},
		{"p26", "$x = 'a'\nWrite-Output a,(1).<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p27", "$x = 'a'\nWrite-Output -InputObject:(1).<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p28", "$x = 'a'\nclass C {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p29", "$x = 'a'\nwhile (0) {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p31", "$x = 'a'\n& {}.<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p36", "$x = 'a'\nWrite-Output $(1).<#\nSet-Variable x b\n#>ToString()\n", "x", "a", "lost@2"},
		{"p38", "param().<#\nSet-Variable x b\n#>\n", "x", "b", "lost@1"},
		{"p39", "$x = 'a'\nfilter f {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p40", "$x = 'a'\nenum E { A }.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p41", "$x = 'a'\ntrap {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p42", "$x = 'a'\nif (0) {} else {}.<#\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"p43", "$x = 'a'\nWrite-Output a$o?.Trim().<#\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"p44", "$x = 'a'\n$o = ' s'\nWrite-Output $o.<#\nSet-Variable x b\n#>Trim\n", "x", "a", "lost@3"},
		{"q01", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n${v}?.ForEach('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q02", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n${v}?.'ForEach'('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q03", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.<#c#>'ForEach'('Set', 'x', 'b')\n", "x", "b", "lost@3"},
		{"q03u", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.<#c#>ForEach('Set', 'x', 'b')\n", "x", "b", "lost@3"},
		{"q04", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.`\n'ForEach'('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q04u", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.`\nForEach('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q05", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.\"ForEach\"('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q07", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.@'\nForEach\n'@('Set', 'x', 'b')\n", "x", "b", "refused@3"},
		{"q07d", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.@\"\nForEach\n\"@('Set', 'x', 'b')\n", "x", "b", "refused@3"},
		{"q09", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.\"For`Each\"('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q10", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.ForEach('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q13", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.\u2018ForEach\u2019('Set', 'x', 'b')\n", "x", "b", "refused@3"},
		{"q14", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'ForEach'<#c#>('Set', 'x', 'b')\n", "x", "", "lost@3"},
		{"q14u", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.ForEach<#c#>('Set', 'x', 'b')\n", "x", "", "lost@3"},
		{"q17", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n\\Write-Output $v.'ForEach'('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q18", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'ForEach'.Invoke('Set', 'x', 'b')\n", "x", "a", "~'a'@1"},
		{"q19", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v . 'ForEach'('Set', 'x', 'b')\n", "x", "", "~'a'@1"},
		{"q20", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.\"$('ForEach')\"('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q21", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n($v).'ForEach'('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q22", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v?.'ForEach'('Set', 'x', 'b')\n", "x", "a", "~'a'@1"},
		{"q23", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'Where'('Set')\n", "x", "a", "~'a'@1"},
		{"q24", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'ForEach'(\"Set\", 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q25", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'foreach'('Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"q26", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.\"ForEach\"`\n('Set', 'x', 'b')\n", "x", "", "~'a'@1"},
		{"q27", "$x = 'a'\n$v = $ExecutionContext.SessionState.PSVariable\n$v.'ForEach'(\n'Set', 'x', 'b')\n", "x", "b", "~'a'@1"},
		{"r01", "$x = 'a'\n$ss = $ExecutionContext.SessionState\n$ss | Add-Member -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "a", "~'a'@1"},
		{"r02", "$x = 'a'\n$ss = $ExecutionContext.SessionState\n& 'Add-Member' -InputObject $ss -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "a", "~'a'@1"},
		{"r03", "$x = 'a'\n$ss = $ExecutionContext.SessionState\n$ss | Add\u2013Member -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "a", "a@1"},
		{"r04", "$x = 'a'\n$ss = $ExecutionContext.SessionState\n$ss | Microsoft.PowerShell.Utility\\Add-Member -MemberType AliasProperty -Name Foo -Value ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "a", "~'a'@1"},
		{"r05", "$x = 'a'\nUpdate-TypeData -TypeName System.String -MemberType ScriptMethod -MemberName Trim -Value { Set-Variable x b -Scope Global } -Force\n$y = 's'.Trim()\n", "x", "b", "~'a'@1"},
		{"r06", "$x = 'a'\n$s = 's'\n$s | Add-Member -MemberType ScriptMethod -Name Trim -Value { Set-Variable x b -Scope Global } -Force\n$y = $s.Trim()\n", "x", "a", "~'a'@1"},
		{"r07", "$x = 'a'\n$ss = $ExecutionContext.SessionState\n$ss | Add-Member AliasProperty Foo ('PSVar'+'iable')\n$ss.Foo.ToString()\n", "x", "a", "~'a'@1"},
		{"t01", "$x = 'a'\nWrite-Output a`\n#c; Set-Variable x b\n", "x", "b", "lost@3"},
		{"t02", "$x = 'a'\nWrite-Output a`\r\n#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"t03", "$x = 'a'\nWrite-Output a`\t#c; Set-Variable x b\n", "x", "b", "lost@2"},
		{"t04", "$x = 'a'\nWrite-Output a`` #c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"t05", "$x = 'a'\nWrite-Output a`\r#c; Set-Variable x b\n", "x", "b", "lost@3"},
		{"t06", "$x = 'a'\nWrite-Output a`\n<#\nSet-Variable x b\n#>\n", "x", "b", "lost@3"},
		{"t07", "$x = 'a'\n# see `foo`\n#c; Set-Variable x b\n", "x", "a", "lost@3"},
		{"h1", "$x = 'a'\nfunction f@'\n' { }; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"h2", "$x = 'a'\nWrite-Output 1 > a@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"h3", "$x = 'a'\n$h = @{ a@'\n'= 1 }; Set-Variable x b #\n'@ #'\n", "x", "", "refused@2"},
		{"h4", "$x = 'a'\nWrite-Output -a:b@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"h5", "$x = 'a'\nfilter f@'\n' { }; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"h6", "$x = 'a'\nWrite-Output 1 2>&1 | Out-Null; foo@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"h7", "$x = 'a'\nWrite-Output a@\"\n\"; Set-Variable x b #\n\"@ #\"\n", "x", "b", "refused@2"},
		{"h8", "$x = 'a'\nWrite-Output a‘@'\n'; Set-Variable x b #\n'@ #'\n", "x", "", "~'a'@1"},
		{"h9", "$x = 'a'\nWrite-Output a`@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "~'a'@1"},
		{"w01", "$x = 'a'\nif ($false) { $t = [string, #c] }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w02", "$x = 'a'\n$t = [string, #c]; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w03", "$x = 'a'\nif ($false) { $t = [string, <#c] }\nSet-Variable x b\n#>\n", "x", "b", "lost@2"},
		{"w04", "$x = 'a'\nif ($false) { $t = [System.Collections.Generic.List[string], #c] }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w05", "$x = 'a'\nif ($false) { $t = [string,\t#c] }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w06", "$x = 'a'\nif ($false) { $t = [string, a, Version= #c] }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w07", "$x = 'a'\nif ($false) { $t = [string, a;#c] }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w08", "$x = 'a'\nif ($false) { $t = [System.Collections.Generic.Dictionary[string, #c]] }; Set-Variable x b\n", "x", "", "lost@2"},
		{"w09", "$x = 'a'\nfunction f { param([string, #c] $p) }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w10", "$x = 'a'\nif ($false) { $t = [string,\n#c] }; Set-Variable x b\n", "x", "", "lost@3"},
		{"w11", "$x = 'a'\nif ($false) { [string, #c]::new() }; Set-Variable x b\n", "x", "b", "lost@2"},
		{"w12", "$x = 'a'\nWrite-Output a@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"w13", "$x = 'a'\nWrite-Output a@\"\n\"; Set-Variable x b #\n\"@ #\"\n", "x", "b", "refused@2"},
		{"w14", "$x = 'a'\nWrite-Output -a:@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"w15", "$x = 'a'\nWrite-Output a,@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"w16", "$x = 'a'\n$y = @'\nfoo\r'@\nSet-Variable x b\n$z = @'\n'@\n", "x", "b", "~'a'@1"},
		{"w17", "$x = 'a'\n$y = @\"\nfoo\r\"@\nSet-Variable x b\n$z = @\"\n\"@\n", "x", "b", "~'a'@1"},
		{"w18", "$x = 'a'\n$y = @'\r'@\nSet-Variable x b\n$z = @'\n'@\n", "x", "b", "~'a'@1"},
		{"w19", "$x = 'a'\n$y = @'\u00a0\n'@\nSet-Variable x b\n$z = @'\n'@\n", "x", "b", "refused@2"},
		{"w20", "$x = 'a'\n$y = @'\v\n'@\nSet-Variable x b\n$z = @'\n'@\n", "x", "b", "~'a'@1"},
		{"w21", "$x = 'a'\n$y = @'\u0085\n'@\nSet-Variable x b\n$z = @'\n'@\n", "x", "b", "refused@2"},
		{"w22", "$x = 'a'\nWrite-Output \"$( #c )\"\nSet-Variable x b\n)\"\n", "x", "", "~'a'@1"},
		{"w23", "$x = 'a'\n$y = \"a`\"#\"; Set-Variable x b #\"\n", "x", "b", "~'a'@1"},
		{"w24", "$x = 'a'\n$y = 'a`'; Set-Variable x b #'\n", "x", "b", "~'a'@1"},
		{"w25", "$x = 'a'\n$y = \"$(\")\")\"; Set-Variable x b #\"\n", "x", "", "~'a'@1"},
		{"w26", "$x = 'a'\n$y = @\"\n$(\"\n\"@\nSet-Variable x b\n\")\n\"@\n", "x", "", "refused@2"},
		{"w27", "$x = 'a'\n$y = 'a''#'; Set-Variable x b #'\n", "x", "b", "~'a'@1"},
		{"w28", "$x = 'a'\n$y = \"a\"\"#\"; Set-Variable x b #\"\n", "x", "b", "~'a'@1"},
		{"w29", "$x = 'a'\nWrite-Output a\u00a0#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"w30", "$x = 'a'\nWrite-Output a\u2028#c; Set-Variable x b\n", "x", "a", "lost@2"},
		{"w31", "$x = 'a'\n${y #c} = 1; Set-Variable x b\n", "x", "b", "~'a'@1"},
		{"w32", "$x = 'a'\n$y = \"`$( #c\"; Set-Variable x b #\"\n", "x", "b", "~'a'@1"},
		{"w33", "$x = 'a'\n$y = \"$y #c\"; Set-Variable x b\n", "x", "b", "~'a'@1"},
		{"w34", "$x = 'a'\nWrite-Output a'b #c'; Set-Variable x b\n", "x", "b", "~'a'@1"},
		{"w35", "$x = 'a'\n$y = @'\n'@ #c\nSet-Variable x b\n", "x", "b", "~'a'@1"},
		{"w36", "$x = 'a'\n$y = @'\n'@;#c; Set-Variable x b\n", "x", "a", "a@1"},
		{"w37", "$x = 'a'\nif ($false) { $t = [string, <#c] }\nSet-Variable x b\n#>] }\n", "x", "b", "lost@2"},
		{"w38", "$x = 'a'\n$t = [string, <#c]\nSet-Variable x b\n#>]\n", "x", "b", "lost@2"},
		{"w39", "$x = 'a'\n$null = Write-Output a@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"w40", "$x = 'a'\nfunction f { param([string, <#c] $p) }\nSet-Variable x b\n#>] }\n", "x", "b", "lost@2"},
		{"w41", "$x = 'a'\nif ($false) { [string, <#c]::new() }\nSet-Variable x b\n#>]::new() }\n", "x", "b", "lost@2"},
		{"w42", "$x = 'a'\nif ($false) { $t = [string, a;<#c] }\nSet-Variable x b\n#>] }\n", "x", "b", "lost@2"},
		{"m01", "$x = 'a'\nWrite-Output a @'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m02", "$x = 'a'\nWrite-Output a\t@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m03", "$x = 'a'\nWrite-Output a;@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m04", "$x = 'a'\nWrite-Output a(@'\n'; Set-Variable x b #\n'@ #'\n)\n", "x", "a", "a@1"},
		{"m05", "$x = 'a'\nWrite-Output a{@'\n'; Set-Variable x b #\n'@ #'\n}\n", "x", "a", "a@1"},
		{"m06", "$x = 'a'\n$null = 1|@'\n'; Set-Variable x b #\n'@ #'\n", "x", "", "refused@2"},
		{"m07", "$x = 'a'\n$null = &@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "~'a'@1"},
		{"m08", "$x = 'a'\nWrite-Output a=@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m09", "$x = 'a'\n$y=@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"m10", "$x = 'a'\nWrite-Output =@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m11", "$x = 'a'\nWrite-Output a\r@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m12", "$x = 'a'\nWrite-Output a:@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m13", "$x = 'a'\n$y = 1+@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"m14", "$x = 'a'\nWrite-Output a+@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m15", "$x = 'a'\nWrite-Output a$(1)@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m16", "$x = 'a'\nWrite-Output a${o}@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m17", "$x = 'a'\nWrite-Output a` @'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m18", "$x = 'a'\nWrite-Output a[@'\n'; Set-Variable x b #\n'@ #'\n", "x", "b", "refused@2"},
		{"m19", "$x = 'a'\nWrite-Output a\v@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m20", "$x = 'a'\nWrite-Output a\f@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m21", "$x = 'a'\n$y = (@'\n'; Set-Variable x b #\n'@ #'\n)\n", "x", "a", "a@1"},
		{"m22", "$x = 'a'\n$y = 1,@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "a@1"},
		{"m23", "$x = 'a'\nif ($true) {@'\n'; Set-Variable x b #\n'@ #'\n}\n", "x", "a", "a@1"},
		{"m24", "$x = 'a'\nWrite-Output a;@\"\n\"; Set-Variable x b #\n\"@ #\"\n", "x", "a", "a@1"},
		{"m25", "$x = 'a'\nWrite-Output a|@'\n'; Set-Variable x b #\n'@ #'\n", "x", "", "refused@2"},
		{"m26", "$x = 'a'\nWrite-Output 'a'@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"m27", "$x = 'a'\nWrite-Output a&@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "~'a'@1"},
		{"m28", "$x = 'a'\n$y = @{a=@'\n'; Set-Variable x b #\n'@ #'\n}\n", "x", "a", "refused@2"},
		{"m29", "$x = 'a'\n$y = 1 -f@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"m30", "$x = 'a'\nWrite-Output -a:@'\n'; Set-Variable x b #\n'@ #'\n", "x", "a", "refused@2"},
		{"n01", "$x = 'a'\n$t = @(1)[(0 <#c\nSet-Variable x b\n#>)]\n", "x", "a", "a@1"},
		{"n02", "$x = 'a'\nif ($false) { $t = [a[(1 <#c\nSet-Variable x b\n#>)]] }\n", "x", "", "a@1"},
		{"n03", "$x = 'a'\nif ($false) { $t = [a[(1 #c)]] }; Set-Variable x b\n", "x", "", "refused@2"},
		{"n04", "$x = 'a'\n$h = @{}; $t = $h[']' <#c\nSet-Variable x b\n#>]\n", "x", "a", "lost@2"},
		{"n05", "$x = 'a'\n$t = ('[' <#c\nSet-Variable x b\n#>)\n", "x", "a", "a@1"},
		{"n06", "$x = 'a'\n$h = @{}; $t = $h[ @'\n]\n'@ <#c\nSet-Variable x b\n#>]\n", "x", "a", "lost@4"},
		{"n07", "$x = 'a'\n$a = 1,2; $t = $a[(0 <# ] #>) <#c\nSet-Variable x b\n#>]\n", "x", "a", "lost@2"},
		{"n08", "$x = 'a'\n$a = 1,2; $t = $a[0] <#c\nSet-Variable x b\n#>\n", "x", "a", "a@1"},
		{"n09", "$x = 'a'\n$t = [System.Version]::new(1, <#c\nSet-Variable x b\n#>2)\n", "x", "a", "a@1"},
		{"n10", "$x = 'a'\nfunction f { param([Parameter(Position = 0, <#c\nSet-Variable x b\n#>Mandatory)][string]$p) }\nSet-Variable y 1\n", "x", "a", "~'a'@1"},
		{"n11", "$x = 'a'\nif ($false) { $t = [string, a'b] }\nSet-Variable x b #'\n", "x", "b", "refused@2"},
		{"n12", "$x = 'a'\nif ($false) { $t = [string, 'b] }\nSet-Variable x b #'\n", "x", "b", "refused@2"},
		{"n13", "$x = 'a'\nif ($false) { $t = [string, a\"b] }\nSet-Variable x b #\"\n", "x", "b", "refused@2"},
		{"n14", "$x = 'a'\nif ($false) { $t = [string, a(<#c] }\nSet-Variable x b\n#>] }\n", "x", "b", "lost@2"},
		{"n15", "$x = 'a'\nif ($false) { $t = [string, ${a] }\nSet-Variable x b #}\n", "x", "b", "refused@2"},
		{"n16", "$x = 'a'\n$a = 1,2; $t = $a[0, '1']\n", "x", "a", "refused@2"},
		{"n17", "$x = 'a'\nif ($false) { $t = [System.Collections.Generic.List[[string, a'b]]] }\nSet-Variable x b #'\n", "x", "b", "refused@2"},
		{"n18", "$x = 'a'\n$a = 1,2; $t = $a[\"$( <#c\nSet-Variable x b\n#> 1)\"]\n", "x", "a", "a@1"},
		{"n19", "$x = 'a'\nif ($false) { $t = [string, \"$( <#c] }\nSet-Variable x b\n#>)\"] }\n", "x", "", "refused@2"},
		{"n20", "$x = 'a'\n$a = 1,2; $t = $a[0 #c\n]; Set-Variable x b\n", "x", "b", "lost@2"},
		{"n21", "$x = 'a'\n$t = [System.Collections.Generic.Dictionary[string, int]]::new() <#c\nSet-Variable x b\n#>\n", "x", "a", "~'a'@1"},
		{"vp13/c01", "$x = 'a'\nclass C : System.Collections.Generic.List[int], <#c {}\nSet-Variable x b\n#>\n", "x", "", "a@1"},
		{"vp13/c02", "$x = 'a'\nclass C : System.Object[], <#c {}\nSet-Variable x b\n#>\n", "x", "", "a@1"},
		{"vp13/c03", "$x = 'a'\nclass C : System.Collections.Generic.List[int], a'b {}\nSet-Variable x b #'\n", "x", "", "~'a'@1"},
		{"vp13/c04", "$x = 'a'\nclass C : System.Collections.Generic.List[int], System.Private.CoreLib {}\nSet-Variable x b\n", "x", "", "~'a'@1"},
		{"vp13/c05", "$x = 'a'\nclass C : System.Collections.Generic.List[int] {}\nSet-Variable x b\n", "x", "b", "~'a'@1"},
		{"vp13/c06", "$x = 'a'\nenum E : int[], <#c { A }\nSet-Variable x b\n#>\n", "x", "", "a@1"},
		{"vp13/c07", "$x = 'a'\nif ($false) { class C : System.Collections.Generic.List[int], <#c {} }\nSet-Variable x b\n#>\n", "x", "", "refused@2"},
		{"vp13/c08", "$x = 'a'\nclass C : System.Collections.Generic.List[int], System.Private.CoreLib, <#c {}\nSet-Variable x b\n#>\n", "x", "", "a@1"},
		{"vp13/c09", "$x = 'a'\nclass C : System.Collections.Generic.List[int], System.Private.CoreLib, Version=<#c {}\nSet-Variable x b\n#>\n", "x", "", "lost@2"},
		{"vp13/e01", "$x = 'a'\n$a = 1,2\n$t = $a[0 `] <#c\nSet-Variable x b\n#> ]\n", "x", "", "lost@3"},
		{"vp13/e02", "$x = 'a'\n$t = [string`], <#c\nSet-Variable x b\n#>]\n", "x", "", "lost@2"},
		{"vp13/e03", "$x = 'a'\n$t = [`], <#c\nSet-Variable x b\n#>]\n", "x", "", "lost@2"},
		{"vp13/e04", "$x = 'a'\n$a = 1,2\n$t = $a[`]\n<#c\nSet-Variable x b\n#> ]\n", "x", "", "lost@4"},
		{"vp13/e05", "$x = 'a'\n$t = [System.Collections.Generic.List[int`]], <#c\nSet-Variable x b\n#>]\n", "x", "", "lost@2"},
		{"vp13/e06", "$x = 'a'\n$t = [System.Collections.Generic.List[[int, a`]]], <#c\nSet-Variable x b\n#>]\n", "x", "", "lost@2"},
		{"vp13/e07", "$x = 'a'\n$t = [string, a`]b, <#c\nSet-Variable x b\n#>]\n", "x", "", "lost@2"},
		{"vp13/s01", "$x = 'a'\n$y = \"${a'b}\"; Set-Variable x b; '}\"' #'\n", "x", "b", "~'a'@1"},
		{"vp13/s02", "$x = 'a'\n$y = \"${a<#b}\"; Set-Variable x b; '#>}\"' #'\n", "x", "b", "~'a'@1"},
		{"vp13/s03", "$x = 'a'\n$y = @\"\n${a'b}\n\"@; Set-Variable x b; '}\n\"@' #'\n", "x", "b", "~'a'@1"},
		{"vp13/s04", "$x = 'a'\n$y = \"${'b}\"; Set-Variable x b; '}\"' #'\n", "x", "b", "~'a'@1"},
		{"vp13/s05", "$x = 'a'\n$y = \"${{b}\"; Set-Variable x b; \"}\"\n", "x", "", "~'a'@1"},
		{"vp13/s06", "$x = 'a'\n$y = \"${ <#b}\"; Set-Variable x b; \"#>}\"\n", "x", "b", "~'a'@1"},
		{"vp13/s07", "$x = 'a'\n$y = \"${{b}\"; Set-Variable x b; '}\"' #'\n", "x", "", "~'a'@1"},
		{"vp13/s08", "$x = 'a'\n$y = \"a${ <#b}\" + \"#>}\"; Set-Variable x b\n", "x", "b", "~'a'@1"},
		{"vp13/s09", "$x = 'a'\n$y = @\"\n${'b}\n\"@\nSet-Variable x b\n'}\n\"@' | Out-Null\n", "x", "b", "~'a'@1"},
		{"vp13/s10", "$x = 'a'\n$y = \"${\"\"b}\"; Set-Variable x b; \"}\"\n", "x", "b", "~'a'@1"},
		{"vp13/s11", "$x = 'a'\n$y = \"${(b}\"; Set-Variable x b; \")}\"\n", "x", "b", "~'a'@1"},
		{"vp13/v01", "$x = 'a'\nWrite-Output '--%' ' | Out-Null; Set-Variable x b #'\n", "x", "a", "a@1"},
		{"vp13/v02", "$x = 'a'\nWrite-Output \"--%\" ' | Out-Null; Set-Variable x b #'\n", "x", "a", "a@1"},
		{"vp13/v03", "$x = 'a'\nWrite-Output --`% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v04", "$x = 'a'\nWrite-Output `--% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v05", "$x = 'a'\nWrite-Output '--%' (@'\nSet-Variable x b\n'@ #'\n", "x", "", "refused@2"},
		{"vp13/v06", "$x = 'a'\nWrite-Output --% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v07", "$x = 'a'\nWrite-Output '--%' <# | Out-Null; Set-Variable x b #>\n", "x", "a", "a@1"},
		{"vp13/v08", "$x = 'a'\nWrite-Output -`-% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v09", "$x = 'a'\nWrite-Output --`% <# | Out-Null; Set-Variable x b #>\n", "x", "b", "refused@2"},
		{"vp13/v10", "$x = 'a'\nWrite-Output --''% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v11", "$x = 'a'\nWrite-Output --\"\"% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v12", "$x = 'a'\nWrite-Output ''--% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v13", "$x = 'a'\nWrite-Output --%'' ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v14", "$x = 'a'\nWrite-Output -''-% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v15", "$x = 'a'\nWrite-Output `-`-`% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v16", "$x = 'a'\n& Write-Output --`% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v17", "$x = 'a'\nWrite-Output a --`% \"x | Set-Variable x b\" ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v18", "$x = 'a'\nWrite-Output --`% ' && Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v19", "$x = 'a'\nWrite-Output --\u2018\u2019% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp13/v20", "$x = 'a'\n$y = Write-Output --`% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"fix14/u01", "$x = 'a'\nWrite-Output -\u2013`% ' | Out-Null; Set-Variable x b #'\n", "x", "a", "refused@2"},
		{"fix14/u02", "$x = 'a'\nWrite-Output a-`% ' | Out-Null; Set-Variable x b #'\n", "x", "a", "refused@2"},
		{"fix14/u03", "$x = 'a'\nWrite-Output -``-% ' | Out-Null; Set-Variable x b #'\n", "x", "a", "refused@2"},
		{"fix14/u04", "$x = 'a'\nWrite-Output --\"\"''`% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"fix14/t09", "$x = 'a'\n$y = \"${a\"b}\"; Set-Variable x b; \"}\"\n", "x", "b", "~'a'@1"},
		{"fix14/t10", "$x = 'a'\n$y = \"${a$(Set-Variable x b)}\"\n", "x", "a", "a@1"},
		{"fix14/t11", "$x = 'a'\n$y = \"${a`\"b}\"; Set-Variable x b; \"}\"\n", "x", "b", "~'a'@1"},
		{"vp14/p01", "$x = 'a'\nWrite-Output -'-'% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp14/p03", "$x = 'a'\nWrite-Output --'%' ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp14/p04", "$x = 'a'\nWrite-Output -\"-\"% ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp14/p06", "$x = 'a'\nWrite-Output --\"%\" ' | Out-Null; Set-Variable x b #'\n", "x", "b", "refused@2"},
		{"vp14/q01", "$x = 'a'\n$y = \"$${a\"; Set-Variable x b; \"}\"\n", "x", "b", "refused@2"},
		{"vp14/q12", "$x = 'a'\n$y = \"$${a$(Set-Variable x b)}\"\n", "x", "b", "refused@2"},
		{"vp14/q13", "$x = 'a'\n$y = @\"\n$${a$(Set-Variable x b)}\n\"@\n", "x", "b", "refused@2"},
		{"vp14/q15", "$x = 'a'\n$y = \"`$${a\"; Set-Variable x b; \"}\"\n", "x", "a", "a@1"},
	} {
		got := read(t, "powershell", c.src, c.path)
		if !readAs(got, c.want) {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.name, c.src, c.path, got, c.want)
		}
		ran := c.path == "x" && c.pwsh == "b" || c.path == "b" && c.pwsh == ""
		value, _, literal := strings.Cut(got, "@")
		literal = literal && !strings.HasPrefix(got, "~") && !strings.HasPrefix(got, "error")
		if ran && literal || literal && c.pwsh != "" && value != c.pwsh {
			t.Errorf("%s: pwsh left %s=%q, errata reads %s", c.name, c.path, c.pwsh, got)
		}
	}
}

// readAs reports whether got is the read want names: lost@n, the lexer's
// refusal at line n, refused@n, any refusal there, or the read itself.
func readAs(got, want string) bool {
	if n, ok := strings.CutPrefix(want, "lost@"); ok {
		return got == "error: f: line "+n+commentLost
	}
	if n, ok := strings.CutPrefix(want, "refused@"); ok {
		return strings.HasPrefix(got, "error: f: line "+n+": ")
	}
	return got == want
}

// An item cmdlet on a drive the file makes may set a variable or define a
// command under any name, so a drive cmdlet or a session state's Drive
// member makes every name of the file not literal, as a Definer does.
// pwsh 7.7.0 ends each row but the last with x=b. Planted breaks:
// New-PSDrive, ndr or the Drive member left out of Definers; a member
// Definer matched as a command word.
func TestDrivesTheFileMakes(t *testing.T) {
	for _, c := range []struct{ src, path, want string }{
		{"New-PSDrive q Alias '' | Out-Null\nSet-Item q:s Set-Variable\n$x = 'a'\ns x 'b'\n", "x", "~'a'@3"},
		{"$x = 'a'\nNew-PSDrive v Variable '' | Out-Null\nSet-Item v:x b\n", "x", "~'a'@1"},
		{"$y = 'b'\n$x = 'a'\nNew-PSDrive v Variable '' | Out-Null\nCopy-Item v:y v:x\n", "x", "~'a'@2"},
		{"$y = 'b'\n$x = 'a'\nNew-PSDrive v Variable '' | Out-Null\nCopy-Item -Path v:y -Destination v:x\n", "x", "~'a'@2"},
		{"$x = 'a'\n$ExecutionContext.SessionState.Drive.New([System.Management.Automation.PSDriveInfo]::new('v', (Get-PSProvider Variable), '', '', $null), 'Local') | Out-Null\nSet-Item v:x b\n", "x", "~'a'@1"},
		{"New-PSDrive v Variable '' | Out-Null\n$x = 'a'\nSet-Item v:x b\n", "x", "~'a'@2"},
		{"ndr v Variable '' | Out-Null\n$x = 'a'\nsi v:x b\n", "x", "~'a'@2"},
		{"$x = 'a'\nmount v Variable ''\nSet-Item v:x b\n", "x", "~'a'@1"},
		{"$x = 'a'\nWrite-Output drive\n", "x", "a@1"},
	} {
		if got := read(t, "powershell", c.src, c.path); got != c.want {
			t.Errorf("%q at %s:\n got %s\nwant %s", c.src, c.path, got, c.want)
		}
	}
}
