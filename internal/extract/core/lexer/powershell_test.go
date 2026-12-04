package lexer

import "testing"

// PowerShell's comments, as its tokenizer reads them (tokenizer.cs and
// CharTraits.cs in PowerShell/PowerShell). pwsh starts a token by parser
// state, which the lexer does not follow, so a # or <# opens a comment only
// at a line's start, or after a space, a tab, a lone CR or a ;, none of them
// escaped by a backtick. Glued to any other byte it may be a word's, as in
// a#b, a$(1)#c, a${o}<#, if (1) {}.<# and $o.<#c#>M, so the lexer refuses
// the file there; so it does after a` #c, a`;#c, and a` with #c on the next
// line, each of which pwsh 7.7.0 reads as one word. A backtick before a CRLF
// takes the CR alone, and the LF starts a line.
// Inside [...] pwsh may read a # as a byte of a type literal's assembly name,
// as in [string, <#c], so one whose innermost open bracket in code is a [
// refuses the file, in an index too; one inside (...) or {...} within the
// [...] is read. A bracket inside a string or a comment is none.
// A block comment ends at the first #> and does not nest (ScanBlockComment).
// A lone CR ends a line comment, as a LF does (ScanToEndOfCommentLine).
// Planted breaks: the After of # left out; the lost # left out; the block
// comment nested; the line comment's Stop at a CR left out; ) read as a
// token's start; the AfterEscape left out; NotIn left out; a ) read as
// closing a [; the brackets not kept inside a string's code.
func TestPowerShellComments(t *testing.T) {
	check(t, []pinned{
		{"powershell", "# a\n$x = 1 # b\n", []string{"comment  a", "comment  b"}},
		{"powershell", "# a\r$x = 1 # b\r\n# c", []string{"comment  a", "comment  b", "comment  c"}},
		{"powershell", "f;# a\n\t# b\nf\t<# c #>\r# d\n", []string{"comment  a", "comment  b", "comment  c ", "comment  d"}},
		{"powershell", "<# a <# b #> c #>", []string{"comment  a <# b ", "comment >"}},
		{"powershell", "<# a\n# b\n#>\n$x = 1", []string{"comment  a\n# b\n"}},
		{"powershell", "a`\r\n# c", []string{"comment  c"}},
		// Glued to any byte but those, or after an escaped one, the
		// opener may be a word's, and the lexer refuses the file.
		{"powershell", "Get-Thing a#b\n# c", []string{"comment  (runs off)"}},
		{"powershell", "$x=<# a #>1", []string{"comment  (runs off)"}},
		{"powershell", "(1)# b", []string{"comment  (runs off)"}},
		{"powershell", "{# c\n}", []string{"comment  (runs off)"}},
		{"powershell", "a|# d", []string{"comment  (runs off)"}},
		{"powershell", "&# e", []string{"comment  (runs off)"}},
		{"powershell", "a,# f", []string{"comment  (runs off)"}},
		{"powershell", "a\v# g", []string{"comment  (runs off)"}},
		{"powershell", "if (1) {}.<#\nSet-Variable x b\n#>", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a$(1)<#\nSet-Variable x b\n#>", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a${o}#c; Set-Variable x b", []string{"name o", "comment  (runs off)"}},
		{"powershell", "$o.<#c#>M", []string{"comment  (runs off)"}},
		{"powershell", "(1).<#c#>M", []string{"comment  (runs off)"}},
		{"powershell", "$o?.<#c#>M", []string{"comment  (runs off)"}},
		{"powershell", "f ($p::<#e#>M)", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a.<#c#>b", []string{"comment  (runs off)"}},
		{"powershell", "[t]::<#c#>M", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a` #c; Set-Variable x b", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a`\t#c", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a`;<#\nSet-Variable x b\n#>", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a`\n#c; Set-Variable x b", []string{"comment  (runs off)"}},
		{"powershell", "Write-Output a`\r#c; Set-Variable x b", []string{"comment  (runs off)"}},
		// An escaped backtick escapes nothing, but the lexer refuses it
		// too.
		{"powershell", "Write-Output a`` #c", []string{"comment  (runs off)"}},
		{"powershell", "<# never closed", []string{"comment  never closed (runs off)"}},
		// The innermost bracket open in code is a [: an assembly name's
		// byte or an index's comment, refused either way.
		{"powershell", "$a[0 #c\n]", []string{"comment  (runs off)"}},
		{"powershell", "if ($false) { $t = [string, <#c] }\nSet-Variable x b\n#>] }", []string{"comment  (runs off)"}},
		{"powershell", "[a[(1)] #c]", []string{"comment  (runs off)"}},
		{"powershell", "[a) #c", []string{"comment  (runs off)"}},
		{"powershell", "$h[']' #c", []string{"string ]", "comment  (runs off)"}},
		{"powershell", "$h[\"]\" #c", []string{"string ]", "comment  (runs off)"}},
		{"powershell", "$h[ @'\n]\n'@ <#c", []string{"string ]", "comment  (runs off)"}},
		{"powershell", "$a[(0 <# ] #>) #c", []string{"comment  ] ", "comment  (runs off)"}},
		{"powershell", "\"$( $a[0 #c] )\"", []string{"string $( $a[0 #c] )\" (runs off)"}},
		{"powershell", "\"$( $a[0 <#c#> 1] )\" # d", []string{"string $( $a[0 <#c#> 1] )\" # d (runs off)"}},
		// Inside (...) or {...} within it, or once it closes, a comment is
		// read; so is one after an escaped [, which is a word's.
		{"powershell", "[a[(1 #c)]]", []string{"comment c)]]"}},
		{"powershell", "[a[(1 <#c#>)]] # d", []string{"comment c", "comment  d"}},
		{"powershell", "[Parameter(Mandatory, # c\n)]", []string{"comment  c"}},
		{"powershell", "$a[{ # c\n}]", []string{"comment  c"}},
		{"powershell", "$h[']'] # c", []string{"string ]", "comment  c"}},
		{"powershell", "$h[(']' # c\n)]", []string{"string ]", "comment  c"}},
		{"powershell", "$a[(0 <# ] #>)] # c", []string{"comment  ] ", "comment  c"}},
		{"powershell", "$a[ \"$( 0 #c\n)\" ] # d", []string{"string $( 0 #c\n)", "comment  d"}},
		{"powershell", "Write-Output a`[ # c", []string{"comment  c"}},
		// A backtick makes the byte after it plain: `# is a #, `' no quote.
		{"powershell", "echo `# `' # c", []string{"comment  c"}},
	})
}

// PowerShell's quoted strings (ScanStringLiteral, ScanStringExpandable): a
// single quoted string takes no escape and writes a quote twice for one; a
// double quoted one takes a backtick escape and a doubled quote, and its
// $(...) is code, whose quotes and comments are their own. Both
// run over lines. A typographic quote opens a string as the ASCII one does
// (IsSingleQuote, IsDoubleQuote) and the ASCII one closes it; one inside a
// body may close it, which the lexer does not model, so it refuses the file.
// Planted breaks: Doubled left out; the double quote's escape left out; its
// code left out; the typographic openers left out; Refuse ignored.
func TestPowerShellStrings(t *testing.T) {
	check(t, []pinned{
		{"powershell", "'it''s # no' # yes", []string{"string it''s # no", "comment  yes"}},
		{"powershell", "'a `' # yes", []string{"string a `", "comment  yes"}},
		{"powershell", "\"a `\" # no\" # yes", []string{"string a `\" # no", "comment  yes"}},
		{"powershell", "\"a \"\" # no\" # yes", []string{"string a \"\" # no", "comment  yes"}},
		{"powershell", "\"$(f \")\" <# ) \" #>) # no\" # yes", []string{"string $(f \")\" <# ) \" #>) # no", "comment  yes"}},
		{"powershell", "'a\n# no\n' # yes", []string{"string a\n# no\n", "comment  yes"}},
		{"powershell", "\u2018a # no' # yes", []string{"string a # no", "comment  yes"}},
		{"powershell", "\u201ca # no\" # yes", []string{"string a # no", "comment  yes"}},
		{"powershell", "\u201ba\u2019 # no'", []string{"string a\u2019 # no' (runs off)"}},
		{"powershell", "'it\u2019s' # c", []string{"string it\u2019s' # c (runs off)"}},
		{"powershell", "\"a\u201d # c\"", []string{"string a\u201d # c\" (runs off)"}},
		// An escaped typographic quote is the quote itself, no closer.
		{"powershell", "\"a`\u201d # no\" # yes", []string{"string a`\u201d # no", "comment  yes"}},
		// A double quoted string's typographic single quote closes nothing.
		{"powershell", "\"it\u2019s # no\" # yes", []string{"string it\u2019s # no", "comment  yes"}},
		// A braced variable's name holds any byte up to its }.
		{"powershell", "${a #b} = 1 # c", []string{"name a #b", "comment  c"}},
		{"powershell", "${a`}#b} # c", []string{"name a`}#b", "comment  c"}},
	})
}

// Inside a double quoted string or here string, ${ opens a braced name, as
// at the top level, which holds no code: pwsh 7.7.0 reads "${a"b}" as the
// variable a"b and "${a`}b}" as a}b, so the name ends at the first } no
// backtick takes, and a quote, a comment's opener or a $( inside it opens
// nothing. A line end inside it refuses the file, since the lexer does not
// know whether a here string's closer there ends the string. pwsh reads
// $$ before a { as a variable, so $${ opens no braced name and the file is
// refused, in a here string anywhere on a line (pwsh-vp14-pod2.out, q12
// and q13); `$${ is a $ and a braced name. Planted breaks: Braced left out
// of the forms; the escape not taken; the line end read as part of the
// name; Unread held to a line's start in a here string.
func TestPowerShellBracedNamesInStrings(t *testing.T) {
	check(t, []pinned{
		{"powershell", "\"${'b}\"; Set-Variable x b; '}\"' #'", []string{"string ${'b}", "string }\"", "comment '"}},
		{"powershell", "\"${ <#b}\"; Set-Variable x b; \"#>}\"", []string{"string ${ <#b}", "string #>}"}},
		{"powershell", "\"${a\"b}\" # c", []string{"string ${a\"b}", "comment  c"}},
		{"powershell", "\"${a`}b}\" # c", []string{"string ${a`}b}", "comment  c"}},
		{"powershell", "\"${a`}\"b}\" # c", []string{"string ${a`}\"b}", "comment  c"}},
		{"powershell", "\"${a``}b}\" # c", []string{"string ${a``}b}", "comment  c"}},
		{"powershell", "\"${a$(b}\" # c", []string{"string ${a$(b}", "comment  c"}},
		{"powershell", "@\"\n${a\"@}\n\"@ # c", []string{"string ${a\"@}", "comment  c"}},
		{"powershell", "\"${a\nb}\" # c", []string{"string ${a\nb}\" # c (runs off)"}},
		{"powershell", "\"${a`\nb}\" # c", []string{"string ${a`\nb}\" # c (runs off)"}},
		{"powershell", "@\"\n${a\n\"@}\n\"@ # c", []string{"string ${a\n\"@}\n\"@ # c (runs off)"}},
		{"powershell", "\"${a # c", []string{"string ${a # c (runs off)"}},
		{"powershell", "\"`${'b}\" # c'", []string{"string `${'b}", "comment  c'"}},
		{"powershell", "\"$${a\" # c", []string{"string $${a\" # c (runs off)"}},
		{"powershell", "@\"\na $${a\"@}\n\"@ # c", []string{"string a $${a\"@}\n\"@ # c (runs off)"}},
		{"powershell", "\"`$${a\"} # c\"", []string{"string `$${a\"} # c"}},
		{"powershell", "\"$a ${env:A} $(1) # no\" # yes", []string{"string $a ${env:A} $(1) # no", "comment  yes"}},
	})
}

// Past a , inside [...], up to its ], pwsh reads an assembly name byte for
// byte (ScanAssemblyNameSpecToken), so a quote or a ${ there opens nothing;
// pwsh 7.7.0 runs the line after [string, a'b] as code. Every opener there
// refuses the file, in a bracket nested in it too, and in an index such as
// $a[0, 'b']. A , inside (...) within [...] starts no list. Planted breaks:
// RawList ignored; a , in (...) read as one in [...]; a list not closed by
// its ].
func TestPowerShellAssemblyNames(t *testing.T) {
	check(t, []pinned{
		{"powershell", "[string, a'b]\nSet-Variable x b #'", []string{"string  (runs off)"}},
		{"powershell", "[string, \"b]\nSet-Variable x b #\"", []string{"string  (runs off)"}},
		{"powershell", "[string, ${a]\nSet-Variable x b #}", []string{"name  (runs off)"}},
		{"powershell", "[string, a(<#c]", []string{"comment  (runs off)"}},
		{"powershell", "[List[[string, a'b]]]", []string{"string  (runs off)"}},
		{"powershell", "$a[0, 'b']", []string{"string  (runs off)"}},
		{"powershell", "[string, @'\na\n'@]", []string{"string  (runs off)"}},
		{"powershell", "\"$( [string, 'b] )\"", []string{"string $( [string, 'b] )\" (runs off)"}},
		{"powershell", "[ValidateSet('a', 'b')] # c", []string{"string a", "string b", "comment  c"}},
		{"powershell", "[Dictionary[string, int]] 'b' # c", []string{"string b", "comment  c"}},
		{"powershell", "[string, a] 'b' # c", []string{"string b", "comment  c"}},
	})
}

// PowerShell's here strings (ScanHereStringLiteral, ScanHereStringExpandable,
// ScanAfterHereStringHeader, ScanPossibleHereStringFooter): the opener @' or
// @" ends its line, after blanks alone, and text after it is an error; the
// closer '@ or "@ stands first on its line, with no blank before it, and the
// body leaves out the line end before it, a LF, a CR or a CRLF. A quote
// anywhere else in the body closes nothing. The opener and the closer's quote
// may be typographic; the lexer reads the closer's ASCII quote and refuses a
// typographic one where it would close. The opener opens one only at a line's
// start or after a blank, a lone CR, ; ( { , or &, none taken by a backtick: pwsh 7.7.0 reads a@' as the word
// a@ and a string, and a=@' so too in a command, so the lexer refuses the
// file at any other. Planted breaks: Header ignored; CloseFirst ignored; the
// line end kept in the body; the escape of a line end ignored; After left out;
// the lost here strings left out; = read as a token's start.
func TestPowerShellHereStrings(t *testing.T) {
	check(t, []pinned{
		{"powershell", "@'\n# no\n'@ # yes", []string{"string # no", "comment  yes"}},
		{"powershell", "@' \t\r\na'\n '@\n\"@\n'@ # yes", []string{"string a'\n '@\n\"@", "comment  yes"}},
		{"powershell", "@'\r\n'@ # yes", []string{"string ", "comment  yes"}},
		{"powershell", "@'\ra\r'@ # yes", []string{"string a", "comment  yes"}},
		{"powershell", "@\"\na \"@ # no\n\"@ # yes", []string{"string a \"@ # no", "comment  yes"}},
		{"powershell", "@\"\n$('\n\"@\n')\n\"@ # yes", []string{"string $('\n\"@\n')", "comment  yes"}},
		// A backtick before the line end takes it: the closer after it is text.
		{"powershell", "@\"\na`\n\"@ # no\n\"@ # yes", []string{"string a`\n\"@ # no", "comment  yes"}},
		{"powershell", "@\"\n`\n\"@ # no\n\"@ # yes", []string{"string `\n\"@ # no", "comment  yes"}},
		// One before a CRLF takes the CR: the LF ends the line, and the CR
		// stays in the body.
		{"powershell", "@\"\r\na`\r\n\"@ # yes", []string{"string a`\r", "comment  yes"}},
		{"powershell", "@'\r\na\r\n'@ # yes", []string{"string a", "comment  yes"}},
		{"powershell", "@'\r\na\r\n\n'@ # yes", []string{"string a\r\n", "comment  yes"}},
		{"powershell", "@' # c\n'@", []string{"string  (runs off)"}},
		{"powershell", "@'", []string{"string  (runs off)"}},
		{"powershell", "@'\r", []string{"string  (runs off)"}},
		{"powershell", "@'\na\n'@", []string{"string a"}},
		{"powershell", "@\u2018\na\n'@ # yes", []string{"string a", "comment  yes"}},
		{"powershell", "@'\na\u2019\n'@ # yes", []string{"string a\u2019", "comment  yes"}},
		{"powershell", "@'\na\n\u2019@ # c\n'@", []string{"string a\n\u2019@ # c\n'@ (runs off)"}},
		{"powershell", "@\"\na\n\u201e@ # c\n\"@", []string{"string a\n\u201e@ # c\n\"@ (runs off)"}},
		{"powershell", "a @'\nb\n'@ # c", []string{"string b", "comment  c"}},
		{"powershell", "a\t@'\nb\n'@;a\v@'\nb\n'@;a\f@'\nb\n'@;a\r@'\nb\n'@", []string{"string b", "string b", "string b", "string b"}},
		{"powershell", "a;@'\nb\n'@;a(@'\nb\n'@)", []string{"string b", "string b"}},
		{"powershell", "a{@'\nb\n'@};a,@'\nb\n'@;a&@\"\nb\n\"@", []string{"string b", "string b", "string b"}},
		{"powershell", "Write-Output a@'\n'; Set-Variable x b #\n'@ #'", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a@\"\n\"; Set-Variable x b #\n\"@ #\"", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a@\u2018\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a=@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a:@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a+@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a|@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a[@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output a$(1)@'\n'@", []string{"string  (runs off)"}},
		{"powershell", "Write-Output 'a'@'\n'@", []string{"string a", "string  (runs off)"}},
		{"powershell", "Write-Output a` @'\n'@", []string{"string  (runs off)"}},
		{"powershell", "\"$(a@'\n'@)\"", []string{"string $(a@'\n'@)\" (runs off)"}},
	})
}

// After a word whose value is --% the rest of the line is passed on as it
// stands (GetVerbatimCommandArgument): no quote or # there is read. pwsh
// builds the value without the word's backticks and empty strings
// (ScanGenericToken), so pwsh 7.7.0 stops parsing at --`%, `--%, an empty
// string between the dashes and the %, as in --""%, and a mix of them. The lexer refuses the file, at text that runs off, from
// any of PowerShell's dashes (IsDash), or a backtick and one, with a %
// after it past backticks and empty strings, which refuses -% and a-`% as
// well. A quoted '--%' or "--%" is a string, after which pwsh reads on.
// pwsh adds a quoted part's text to the word too, so --'%' and --"%" stop
// parsing (pwsh-vp14-pod.out, p03 and p06): any string straight after a
// dash refuses the file, --'a'% as well. Planted breaks: the dash forms
// left out; the forms after a backtick left out; Dropped left out; Ends
// ignored; the escape taking the byte before a form that opens at it; the
// forms of a dash and a quote left out.
func TestPowerShellStopParsing(t *testing.T) {
	check(t, []pinned{
		{"powershell", "icacls --% a 'b\n# c", []string{"text  (runs off)"}},
		{"powershell", "icacls \u2013\u2014% a\n", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --`% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output `--% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output -`-% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output `-`-`% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --''% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output -''-% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --\"\"''`% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --\u2018\u2019% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output -\u2018'-% ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --'%' ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output --\"%\" ' # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output \u2014\u201c-%\" ' # c", []string{"text  (runs off)"}},
		{"powershell", "\"$(Write-Output --`% ' # c)\"", []string{"string $(Write-Output --`% ' # c)\" (runs off)"}},
		{"powershell", "'--%' # c", []string{"string --%", "comment  c"}},
		{"powershell", "\"--%\" # c", []string{"string --%", "comment  c"}},
		{"powershell", "Write-Output --'a'% # c", []string{"text  (runs off)"}},
		{"powershell", "Write-Output -x'a' # c", []string{"string a", "comment  c"}},
		{"powershell", "Write-Output --x% # c", []string{"comment  c"}},
		{"powershell", "Write-Output `-x # c", []string{"comment  c"}},
	})
}
