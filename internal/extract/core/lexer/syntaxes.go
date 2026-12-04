package lexer

// The syntax of each row the literal reader reads (Syntax).

// list, tuple and mapping brackets several rows share.
var (
	squareItems   = Bracket{Open: '[', Close: ']', Items: true}
	squareEither  = Bracket{Open: '[', Close: ']', Items: true, Entries: true}
	parenItems    = Bracket{Open: '(', Close: ')', Items: true}
	braceEntries  = Bracket{Open: '{', Close: '}', Entries: true, Map: true}
	trueFalseNull = struct{ t, f, n []string }{[]string{"true"}, []string{"false"}, []string{"null"}}
)

var python = Syntax{
	Keywords: []string{"if", "elif", "else", "for", "while", "def", "class", "import", "from", "try", "except",
		"finally", "with", "return", "raise", "pass", "del", "global", "nonlocal", "assert", "async", "await",
		"lambda", "yield", "break", "continue", "match", "case", "type"},
	Rebind:   []string{"def", "class", "import", "from", "for", "as", "global", "nonlocal", "del", "case"},
	Annotate: true,
	Entry:    []string{":"},
	Keyword:  []string{"="},
	True:     []string{"True"}, False: []string{"False"}, Null: []string{"None"},
	Brackets: []Bracket{squareItems, parenItems, {Open: '{', Close: '}', Items: true, Entries: true, Map: true}},
	Adjacent: true,
	Prefixes: []Prefix{{Word: "r", Fold: true, Raw: true}, {Word: "b", Fold: true, Bytes: true}, {Word: "u", Fold: true},
		{Word: "rb", Fold: true, Raw: true, Bytes: true}, {Word: "br", Fold: true, Raw: true, Bytes: true}},
	// An f-string is a form of its own in the row, whose code the lexer walks.
	Indent:      true,
	Classes:     []string{"class"},
	Annotations: true,
	Escapes:     "\\'\"abfnrtv0xuU\n",
	Selves:      []string{"self", "cls"},
	Methods:     []string{"append", "extend", "insert", "remove", "pop", "popitem", "clear", "update", "setdefault", "sort", "reverse", "add", "discard"},
	Exits:       []string{"exit", "quit", "raise", "assert", "sys.exit", "os._exit"},
}

var ruby = Syntax{
	Keywords: []string{"if", "unless", "while", "until", "for", "case", "when", "def", "class", "module", "begin",
		"rescue", "ensure", "return", "yield", "alias", "undef", "then", "else", "elsif", "do", "end", "break",
		"next", "redo", "retry", "and", "or", "not", "BEGIN", "END"},
	Rebind:   []string{"def", "class", "module", "for", "alias"},
	Entry:    []string{"=>", ":"},
	NameKeys: []string{":"},
	Keyword:  []string{":"},
	True:     []string{"true"}, False: []string{"false"}, Null: []string{"nil"},
	Brackets: []Bracket{squareItems, braceEntries},
	Command:  true,
	Symbols:  true,
	Adjacent: true,
	Blocks:   []string{"do", "def", "class", "module", "begin", "case", "for"},
	Lead:     []string{"if", "unless", "while", "until"},
	Loops:    []string{"while", "until", "for"},
	Do:       "do", End: "end",
	Classes: []string{"class", "module"},
	Escapes: "\\'\"abefnrstv0xu{#\n",
	Selves:  []string{"self"},
	Frozen:  "freeze",
	Methods: []string{"push", "pop", "shift", "unshift", "concat", "insert", "delete", "clear", "replace", "merge!", "update", "store", "sort!", "map!", "reverse!"},
	Exits:   []string{"exit", "exit!", "abort", "return", "raise", "fail", "throw", "Kernel.exit", "Kernel.abort", "Process.exit"},
}

var javascript = Syntax{
	Declare: []string{"export", "const", "let", "var"},
	Keywords: []string{"if", "else", "for", "while", "do", "switch", "function", "class", "import", "return",
		"throw", "try", "catch", "finally", "async", "await", "new", "delete", "typeof", "void", "yield", "break",
		"continue", "with"},
	Rebind:   []string{"function", "class", "import", "const", "let", "var", "of", "in", "as", "catch"},
	Entry:    []string{":"},
	NameKeys: []string{":"},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: []string{"null", "undefined"},
	Brackets:  []Bracket{squareItems, braceEntries},
	Default:   "default",
	Classes:   []string{"class"},
	Modifiers: []string{"static"},
	Constants: []string{"const"},
	Escapes:   "\\'\"bfnrtv0xu{`$\n",
	Selves:    []string{"this"},
	Methods:   []string{"push", "pop", "shift", "unshift", "splice", "sort", "reverse", "fill", "copyWithin", "set", "delete", "add", "clear"},
	Exits:     []string{"return", "throw", "process.exit"},
}

// typescript is javascript with type annotations, the words of types, and
// as and satisfies after a value.
var typescript = func() Syntax {
	s := javascript
	s.Declare = []string{"export", "const", "let", "var", "declare"}
	s.Keywords = append([]string{"interface", "type", "enum", "namespace", "abstract"}, javascript.Keywords...)
	s.Rebind = append([]string{"interface", "type", "enum", "namespace"}, javascript.Rebind...)
	s.Annotate = true
	s.Casts = []string{"as", "satisfies"}
	s.Modifiers = []string{"static", "readonly", "public", "private", "protected", "override", "abstract"}
	s.Constants = []string{"const", "readonly"}
	s.Annotations = true
	return s
}()

var php = Syntax{
	Declare: []string{"const"},
	Keywords: []string{"if", "else", "elseif", "for", "foreach", "while", "do", "switch", "match", "function", "fn",
		"class", "interface", "trait", "enum", "namespace", "use", "echo", "print", "require", "require_once",
		"include", "include_once", "declare", "abstract", "return", "final", "static", "public", "private", "protected",
		"new", "throw", "try", "catch", "finally", "global", "unset", "goto", "break", "continue"},
	Rebind:  []string{"function", "fn", "class", "interface", "trait", "enum", "as", "global", "static", "use", "catch"},
	Sigil:   '$',
	Entry:   []string{"=>"},
	Keyword: []string{":"},
	True:    trueFalseNull.t, False: trueFalseNull.f, Null: trueFalseNull.n,
	FoldWords:  true,
	Brackets:   []Bracket{squareEither},
	ArrayCall:  "array",
	Return:     "return",
	Semicolons: true,
	Escapes:    "\\\"$efnrtv0x{",
	Classes:    []string{"class", "interface", "trait", "enum"},
	Modifiers:  []string{"public", "private", "protected", "static", "final", "readonly", "var", "abstract"},
	Constants:  []string{"const"},
	Typed:      true,
	Selves:     []string{"this", "self", "static"},
	Methods:    []string{"append", "offsetSet", "offsetUnset", "exchangeArray"},
	Exits:      []string{"return", "exit", "die", "throw"},
}

var groovy = Syntax{
	Declare: []string{"def", "final", "static", "public", "private", "protected"},
	Keywords: []string{"if", "else", "for", "while", "do", "switch", "class", "interface", "trait", "enum",
		"import", "package", "return", "try", "catch", "finally", "throw", "new", "assert", "break", "continue"},
	Rebind:   []string{"def", "class", "interface", "trait", "enum", "import", "for", "in", "catch"},
	Entry:    []string{":"},
	NameKeys: []string{":"},
	Keyword:  []string{":"},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: trueFalseNull.n,
	Brackets:    []Bracket{squareEither},
	Command:     true,
	Escapes:     "\\'\"bfnrt$u",
	Classes:     []string{"class", "interface", "enum", "trait"},
	Modifiers:   []string{"abstract"},
	Constants:   []string{"final"},
	Typed:       true,
	Annotations: true,
	Selves:      []string{"this"},
	Methods:     []string{"add", "addAll", "put", "putAll", "remove", "removeAll", "retainAll", "clear", "set", "sort", "push", "pop", "leftShift"},
	Exits:       []string{"return", "throw", "System.exit"},
}

var kotlin = Syntax{
	Declare: []string{"val", "var", "const", "private", "internal", "public", "lateinit"},
	Keywords: []string{"fun", "class", "object", "interface", "if", "else", "when", "for", "while", "do", "import",
		"package", "return", "try", "catch", "finally", "throw", "typealias", "enum", "data", "sealed", "annotation",
		"abstract", "open", "override", "break", "continue"},
	Rebind:   []string{"fun", "class", "object", "interface", "for", "import", "val", "var", "typealias", "catch"},
	Annotate: true,
	Keyword:  []string{"="},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: trueFalseNull.n,
	Brackets: []Bracket{squareItems},
	Escapes:  "\\'\"bnrt$u",
	Classes:  []string{"object", "class", "interface"},
	Modifiers: []string{"companion", "data", "enum", "sealed", "abstract", "open", "override", "protected",
		"annotation", "inner", "final"},
	Constants:   []string{"const", "val"},
	Annotations: true,
	Selves:      []string{"this"},
	Methods:     []string{"add", "addAll", "put", "putAll", "remove", "removeAll", "removeAt", "retainAll", "clear", "set", "sort", "append"},
}

var scala = Syntax{
	Declare: []string{"val", "var", "lazy", "final", "private", "protected", "implicit", "override"},
	Keywords: []string{"def", "class", "object", "trait", "if", "else", "match", "for", "while", "do", "import",
		"package", "return", "try", "catch", "finally", "throw", "new", "case", "type", "given", "using",
		"extension", "enum", "abstract", "sealed"},
	Rebind:   []string{"def", "class", "object", "trait", "for", "import", "val", "var", "type", "given", "case"},
	Assign:   []string{"=", ":="},
	Annotate: true,
	Keyword:  []string{"="},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: trueFalseNull.n,
	Brackets: []Bracket{parenItems},
	// s, f and raw are forms of the row, whose code the lexer walks.
	Escapes:     "\\'\"bfnrtu",
	Classes:     []string{"object", "class", "trait"},
	Modifiers:   []string{"case", "sealed", "abstract"},
	Constants:   []string{"val"},
	Annotations: true,
	Selves:      []string{"this"},
	Methods:     []string{"append", "prepend", "update", "clear", "remove", "insert", "addOne", "subtractOne", "put"},
	Processed:   true,
}

var swift = Syntax{
	Declare: []string{"let", "var", "public", "private", "internal", "fileprivate", "static"},
	Keywords: []string{"func", "class", "struct", "enum", "protocol", "extension", "import", "if", "guard", "else",
		"for", "while", "switch", "return", "repeat", "do", "throw", "defer", "typealias", "init", "break",
		"continue"},
	Rebind:   []string{"func", "class", "struct", "enum", "protocol", "for", "import", "let", "var", "typealias", "catch"},
	Annotate: true,
	Entry:    []string{":"},
	Keyword:  []string{":"},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: []string{"nil"},
	Brackets:    []Bracket{squareEither, parenItems},
	Members:     true,
	Escapes:     "\\'\"0nrt{",
	Classes:     []string{"class", "struct", "enum"},
	Modifiers:   []string{"final", "open"},
	Constants:   []string{"let"},
	Annotations: true,
	Selves:      []string{"self"},
	Methods:     []string{"append", "insert", "remove", "removeAll", "removeFirst", "removeLast", "sort", "reverse", "updateValue", "removeValue"},
}

var elixir = Syntax{
	Keywords: []string{"def", "defp", "defmodule", "defmacro", "defmacrop", "defstruct", "defprotocol", "defimpl",
		"import", "alias", "require", "use", "if", "unless", "case", "cond", "with", "for", "fn", "quote",
		"receive", "try", "do", "end", "else", "after", "rescue", "catch"},
	Rebind:   []string{"def", "defp", "defmodule", "defmacro", "defmacrop", "for", "alias", "import", "fn"},
	Entry:    []string{"=>", ":"},
	NameKeys: []string{":"},
	Keyword:  []string{":"},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: []string{"nil"},
	Brackets: []Bracket{squareEither, {Open: '{', Close: '}', Items: true}, {Open: '{', Close: '}', Pre: '%', Entries: true, Map: true}},
	Command:  true,
	Symbols:  true,
	Aliases:  true,
	Sigils:   "sS",
	Blocks:   []string{"do", "fn"},
	End:      "end",
	Escapes:  "\\'\"abefnrstv0xu{#",
}

var lua = Syntax{
	Declare: []string{"local"},
	Keywords: []string{"if", "for", "while", "repeat", "function", "do", "end", "then", "else", "elseif", "until",
		"break", "goto", "not", "and", "or", "in", "return"},
	Rebind:   []string{"function", "for", "local", "in"},
	Mutators: []string{"table.insert", "table.remove", "table.sort", "rawset"},
	Entry:    []string{"="},
	NameKeys: []string{"="},
	True:     trueFalseNull.t, False: trueFalseNull.f, Null: []string{"nil"},
	Brackets: []Bracket{{Open: '{', Close: '}', Items: true, Entries: true}},
	Command:  true,
	Blocks:   []string{"function", "do", "if"},
	Loops:    []string{"while", "for"},
	Do:       "do", End: "end",
	Repeat: "repeat", Until: "until",
	Return:  "return",
	Escapes: "\\'\"abfnrtvxz{",
	Exits:   []string{"return", "error", "os.exit"},
}

// java writes every value in a class: a field, whose type stands before its
// name. Only the code reader reads it.
var java = Syntax{
	Keywords: []string{"if", "else", "for", "while", "do", "switch", "class", "interface", "enum", "record",
		"import", "package", "return", "try", "catch", "finally", "throw", "new", "assert", "break", "continue",
		"synchronized"},
	Rebind:  []string{"class", "interface", "enum", "record", "import", "for", "catch"},
	Keyword: []string{"="},
	True:    trueFalseNull.t, False: trueFalseNull.f, Null: trueFalseNull.n,
	Brackets:       []Bracket{{Open: '{', Close: '}', Items: true}},
	Semicolons:     true,
	Escapes:        "\\'\"bfnrts0u",
	Classes:        []string{"class", "interface", "enum", "record"},
	Modifiers:      []string{"public", "private", "protected", "static", "final", "transient", "volatile", "abstract", "sealed"},
	Constants:      []string{"final"},
	Typed:          true,
	Annotations:    true,
	InClasses:      true,
	Selves:         []string{"this"},
	ConstantBodies: []string{"interface"},
	Methods:        []string{"add", "addAll", "put", "putAll", "putIfAbsent", "remove", "removeAll", "retainAll", "clear", "set", "sort", "replaceAll", "push", "pop", "offer", "poll", "append", "insert", "delete", "setLength", "compute", "merge"},
}

// powershell writes $name = value, a string in quotes or a here string.
// Its words and names are the same in any case. The reader reads no
// hashtable, array or [type], and no $true, $false or $null, whose text is
// no value core compares: each of them is computed.
var powershell = Syntax{
	Keywords: []string{"begin", "break", "catch", "class", "clean", "configuration", "continue", "data", "do",
		"dynamicparam", "else", "elseif", "end", "enum", "exit", "filter", "finally", "for", "foreach", "function",
		"hidden", "if", "in", "param", "process", "return", "static", "switch", "throw", "trap", "try", "until",
		"using", "while", "workflow"},
	Rebind:   []string{"foreach", "for", "function", "filter", "param", "workflow", "configuration", "class", "enum"},
	Sigil:    '$',
	Folds:    true,
	Commands: true,
	Decimal:  true,
	Dollars:  true,
	RawLines: true,
	Source:   ".",
	Dashes:   true,
	Scoped:   true,
	// The automatic variables PowerShell sets or resets itself
	// (about_Automatic_Variables), and $true, $false and $null, which no
	// assignment changes.
	Automatic: []string{"_", "args", "ConsoleFileName", "EnabledExperimentalFeatures", "Error", "Event", "EventArgs",
		"EventSubscriber", "ExecutionContext", "false", "foreach", "HOME", "Host", "input", "IsCoreCLR", "IsLinux",
		"IsMacOS", "IsWindows", "LASTEXITCODE", "Matches", "MyInvocation", "NestedPromptLevel", "null", "PID",
		"PROFILE", "PSBoundParameters", "PSCmdlet", "PSCommandPath", "PSCulture", "PSDebugContext", "PSEdition",
		"PSHOME", "PSItem", "PSScriptRoot", "PSSenderInfo", "PSStyle", "PSUICulture", "PSVersionTable", "PWD", "Sender",
		"ShellId", "StackTrace", "switch", "this", "true"},
	// The variable cmdlets and their aliases, Get-Variable among them,
	// since (Get-Variable a).Value = 1 sets a; the PSVariable member of a
	// session state, as $ExecutionContext.SessionState.PSVariable.Set('a',
	// 1); Tee-Object, which -Variable sets a name with; the common
	// parameters that name a variable, with their aliases; Invoke-Command's
	// -NoNewScope, which runs a block held in a variable in the file's own
	// scope; and the variable drive, which Set-Item, New-Item and the other
	// item cmdlets set a variable through. A common parameter may be
	// shortened to any prefix no other common parameter starts with
	// (OutBuffer, ErrorAction, WarningAction, InformationAction,
	// ProgressAction). A reference, [ref]$a or a PSReference, sets the
	// name it wraps wherever it travels.
	Setters: []string{"set-variable", "sv", "new-variable", "nv", "clear-variable", "clv", "remove-variable", "rv",
		"get-variable", "gv", "psvariable", "tee-object", "tee", "-ov", "-ev", "-wv", "-iv", "-pv", "-outv*",
		"-errorv*", "-warningv*", "-informationv*", "-pi*", "-nonewscope", "variable:", "ref", "psreference"},
	// The alias cmdlets, their aliases and the alias and function drives;
	// the drive cmdlets and a session state's Drive member, since a drive
	// the file makes may serve the alias, the function or the variable
	// provider under any name; a script block made from a string, by
	// [scriptblock]::Create, NewScriptBlock, the parser's GetScriptBlock
	// or a static Create reached through any value, as $sb::Create or
	// {}::'Create' (a runspace's [powershell]::Create is a static Create
	// too, so AddCommand needs no word of its own); and Invoke-Expression,
	// which runs a string; and $PSDefaultParameterValues, the variable or
	// its name, since a default it gives, as '*:OutVariable' = 'x', makes
	// every later command a setter. Reflection, InvokeScript,
	// InvokeProvider and GetCommand, which $ExecutionContext.InvokeCommand
	// reaches, count through Invokes. Each may run anywhere the block or
	// the string travels.
	Definers: []string{"set-alias", "sal", "new-alias", "nal", "import-alias", "ipal", "alias:", "function:",
		"new-psdrive", "ndr", "mount", ".drive", "scriptblock", "newscriptblock", "getscriptblock", "::create",
		"invoke-expression", "iex", "$psdefaultparametervalues", "psdefaultparametervalues"},
	// The item and content cmdlets the variable provider serves, with
	// their aliases, and the cmdlets that move the location.
	Items: []string{"set-item", "si", "new-item", "ni", "clear-item", "cli", "copy-item", "copy", "cp", "cpi",
		"rename-item", "ren", "rni", "remove-item", "ri", "rm", "rmdir", "del", "erase", "rd", "move-item", "mi",
		"mv", "move", "get-item", "gi", "get-childitem", "gci", "ls", "dir", "set-content", "add-content", "ac",
		"clear-content", "clc"},
	Locations: []string{"set-location", "sl", "cd", "chdir", "push-location", "pushd"},
	// The item and content cmdlets that write an item the alias or the
	// function provider serves; pwsh 7.7 serves neither Move-Item nor
	// Add-Content there.
	Writers: []string{"set-item", "si", "new-item", "ni", "copy-item", "copy", "cp", "cpi", "rename-item", "ren",
		"rni", "set-content"},
	// Get-Command, and ForEach-Object and .ForEach and .Where, which call
	// the member a name gives; Select-Object and Group-Object, which hand
	// back the property a name gives, through -Property, a calculated
	// property's expression or a splat; Add-Member and Update-TypeData,
	// which give a member a name, as an AliasProperty whose -Value names
	// the member it reads; and -ExpandProperty, which does for any command
	// that takes it.
	Lookups: []string{"get-command", "gcm", "foreach-object", "%", "foreach", ".foreach", ".where", "select-object",
		"select", "group-object", "group", "add-member", "update-typedata", "-exp*andproperty"},
	Calls:   []string{"foreach-object", "%", "foreach", ".foreach"},
	Invokes: "invoke",
	// Each of Pure works on the value it is called on and the values
	// given to it, and hands back a string, a number, a bool, an array,
	// an enumerator, nothing or the value itself: the string members, the
	// collection members that add, read or copy values, and ForEach and
	// Where, whose names Calls holds and whose blocks the reader reads.
	// Remove is not among them: a session state's PSVariable.Remove('x')
	// removes a variable, and a file may reach PSVariable by a name it
	// computes.
	Pure: []string{"tostring", "trim", "trimstart", "trimend", "split", "replace", "contains", "startswith",
		"endswith", "substring", "tolower", "toupper", "tolowerinvariant", "toupperinvariant", "indexof",
		"lastindexof", "padleft", "padright", "join", "format", "add", "containskey", "equals", "clone",
		"insert", "clear", "toarray", "getenumerator", "isnullorempty", "isnullorwhitespace", "foreach", "where"},
	PureTypes: psPureTypes(),
	Compilers: []string{"add-type"},
	Loads:     []string{"-a*"}, // -AssemblyName, -AN: no other parameter of Add-Type starts with a
	// A break or a continue outside a loop or a switch ends a dot sourced
	// file, as exit does, and so does one in a function the file calls
	// outside a loop. [Environment]::Exit ends the process.
	Exits: []string{"exit", "return", "throw", "break", "continue", "environment]::exit", "system.environment]::exit"},
	// A backtick escape is ` and the letter; any other byte after a
	// backtick is itself (tokenizer.cs, Backtick). `e and `u{...} are left
	// out, since Windows PowerShell 5.1 reads them as e and u.
	Escapes: "0abfnrtv'\"`$#/\\",
}

// psPureTypes are PowerShell's PureTypes: the value types, the static
// classes that compute on values, and StringComparison, an enum whose
// members are constants, each with the static members that parse,
// convert, compute or name a constant, and new. Array is not among them,
// since its ConvertAll, Find and Sort take a delegate, which a method
// group read with no call supplies; nor is Environment, whose FailFast
// ends the process where Exits does not read it. Regex's Replace takes a
// MatchEvaluator and string's Create a SpanAction, so neither is listed.
func psPureTypes() map[string][]string {
	numbers := []string{"new", "parse", "tryparse", "maxvalue", "minvalue"}
	floats := []string{"new", "parse", "tryparse", "maxvalue", "minvalue", "nan", "positiveinfinity",
		"negativeinfinity", "epsilon", "isnan", "isinfinity"}
	regex := []string{"new", "escape", "unescape", "ismatch", "match", "matches", "split"}
	types := map[string][]string{
		"string": {"new", "empty", "join", "format", "concat", "compare", "compareordinal", "equals", "isnullorempty",
			"isnullorwhitespace"},
		"char": {"new", "parse", "tryparse", "maxvalue", "minvalue", "isdigit", "isletter", "isletterordigit",
			"iswhitespace", "isupper", "islower", "ispunctuation", "toupper", "tolower", "convertfromutf32",
			"converttoutf32"},
		"bool":    {"new", "parse", "tryparse", "truestring", "falsestring"},
		"boolean": {"new", "parse", "tryparse", "truestring", "falsestring"},
		"math": {"abs", "ceiling", "floor", "round", "truncate", "max", "min", "pow", "sqrt", "log", "log10", "exp",
			"sign", "clamp", "pi", "e"},
		"convert": {"tobase64string", "frombase64string", "tohexstring", "fromhexstring", "toboolean", "tobyte",
			"tochar", "todecimal", "todouble", "toint16", "toint32", "toint64", "tosingle", "tostring", "touint16",
			"touint32", "touint64"},
		"datetime": {"new", "now", "utcnow", "today", "parse", "parseexact", "tryparse", "tryparseexact", "minvalue",
			"maxvalue", "unixepoch", "daysinmonth", "isleapyear", "specifykind", "fromfiletime", "fromfiletimeutc",
			"compare"},
		"timespan": {"new", "zero", "minvalue", "maxvalue", "fromdays", "fromhours", "fromminutes", "fromseconds",
			"frommilliseconds", "fromticks", "parse", "parseexact", "tryparse", "tryparseexact"},
		"guid":    {"new", "empty", "newguid", "parse", "tryparse"},
		"version": {"new", "parse", "tryparse"},
		"io.path": {"combine", "join", "directoryseparatorchar", "altdirectoryseparatorchar", "pathseparator",
			"volumeseparatorchar", "getdirectoryname", "getextension", "getfilename", "getfilenamewithoutextension",
			"getfullpath", "getpathroot", "getrandomfilename", "getrelativepath", "gettemppath", "hasextension",
			"changeextension", "ispathrooted", "ispathfullyqualified", "getinvalidfilenamechars",
			"getinvalidpathchars"},
		"text.encoding": {"utf8", "ascii", "unicode", "utf32", "bigendianunicode", "latin1", "default", "getencoding"},
		"stringcomparison": {"ordinal", "ordinalignorecase", "currentculture", "currentcultureignorecase",
			"invariantculture", "invariantcultureignorecase"},
		"regex":                         regex,
		"text.regularexpressions.regex": regex,
	}
	for _, n := range []string{"byte", "int", "int16", "int32", "int64", "long", "uint16", "uint32", "uint64"} {
		types[n] = numbers
	}
	for _, n := range []string{"double", "float", "single", "decimal"} {
		types[n] = floats
	}
	return types
}
