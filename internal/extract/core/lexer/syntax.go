package lexer

// Syntax is how a language writes literal data: the words and the
// punctuation the literal reader reads a file's statements and values by.
// The lexer reads none of it; it sits in the row so that adding a language
// is one row. Each field is a fact of the language, not a rule of the
// reader.
type Syntax struct {
	// Declare are the words that may stand before an assigned name, such
	// as const, let, val or local.
	Declare []string
	// Keywords are the words that start a statement which assigns no name
	// and calls nothing: if, def, class, import, and the like.
	Keywords []string
	// Rebind are the words after which a name is bound anew, such as def,
	// class, import or for: a name that follows one is computed.
	Rebind []string
	// Mutators are the functions that change the name they are handed
	// first, as Lua's table.insert(deps, x) changes deps.
	Mutators []string
	// Assign are the operators that assign a value to a name; = when none.
	Assign []string
	// Annotate reads a type between a name and its = (name: Type = value).
	Annotate bool
	// Sigil is the byte a variable's name starts with, which the name read
	// leaves out: PHP's $.
	Sigil byte
	// Entry are what separates a mapping entry's key from its value, such
	// as : or =>.
	Entry []string
	// NameKeys are the entry separators after which a bare name is the key
	// itself, as in JavaScript's {a: 1} or Lua's {a = 1}, rather than a
	// variable.
	NameKeys []string
	// Keyword are what separates a keyword argument's name from its value
	// in a call, such as = in Python or : in Swift.
	Keyword []string
	// True, False and Null are the words of those values.
	True, False, Null []string
	// FoldWords reads True, False and Null in any case, as PHP does.
	FoldWords bool
	// Brackets are the pairs that hold a list or a mapping.
	Brackets []Bracket
	// ArrayCall is a word followed by ( that is a bracket of Brackets'
	// first pair, as PHP's array(...).
	ArrayCall string
	// Command reads a call without parentheses, as Ruby's gem "rails".
	Command bool
	// Symbols reads :name as the literal name, as Ruby and Elixir write
	// symbols and atoms.
	Symbols bool
	// Aliases reads a capitalised dotted name as literal text, as Elixir's
	// MyApp.Repo is an atom.
	Aliases bool
	// Members reads .name as literal text, as Swift's implicit member
	// .v13 names a case of the type the context gives.
	Members bool
	// Sigils are the letters of a Tag form whose body is a string; any
	// other letter's is computed, as Elixir's ~r is a regular expression.
	Sigils string
	// Adjacent joins two strings that stand next to each other into one,
	// as Python and Ruby do.
	Adjacent bool
	// Prefixes are the words a string may be written straight after.
	Prefixes []Prefix
	// Escapes are the bytes after a backslash that the language's strings
	// decode: the control characters' letters, the quotes, 0 alone, x, u
	// for four hex digits, U for eight, { for \u{...}, s for a space, z for
	// Lua's skip, and a line feed for a joined line. Any other escape makes
	// a string computed.
	Escapes string
	// Indent makes a statement that starts further in than the line's
	// first column part of a block, as Python's indentation does.
	Indent bool
	// Blocks are the words that open a block that End closes, as Ruby's do
	// and Lua's function; Loops open one and take the next Do on their
	// line as theirs; Lead open one only where a statement or an
	// expression starts, as Ruby's if, which after a value is a modifier.
	Blocks, Loops, Lead []string
	Do, End             string
	// Until closes a block Repeat opens, as Lua's repeat ... until.
	Repeat, Until string
	// Return is the word that makes a file's value, as PHP's return [...].
	Return string
	// Semicolons ends a statement only at ;, as PHP does; otherwise a line
	// end does too, unless the next line goes on with an operator.
	Semicolons bool
	// Casts are the words after a value that start a type the value is
	// read as, as TypeScript's as const.
	Casts []string
	// Default is the word after Declare that names a value, as export
	// default does in JavaScript.
	Default string
	// Frozen is a method that, called on a string literal, returns that
	// string, as Ruby's freeze: "1.2".freeze is the string 1.2.
	Frozen string
	// Folds makes the language's words and names the same in any case of
	// their ASCII letters, as PowerShell's If is if and $Port is $port: a
	// name takes the spelling it is first written with. A name written with
	// a byte past ASCII is not literal, since the language's folding of
	// such a letter is not Go's.
	Folds bool
	// Commands makes a name before ( a command, whose arguments the reader
	// does not read, as PowerShell's f('a', 'b') hands f one array: no call
	// is read, and a value that calls is computed. A statement that starts
	// with a name without the Sigil is a command too, as PowerShell's
	// x = 'b' runs x, and so is a = on a line of its own. A line that starts
	// with an operator other than a pipe starts a statement, as PowerShell's
	// . ./b.ps1 or -not $x does after a line end; one that starts with |,
	// || or && goes on with the pipeline before it.
	Commands bool
	// Dashes reads the typographic dashes – — ― each as -, as PowerShell
	// does (IsDash): $x–– is $x-- and –= is -=.
	Dashes bool
	// Scoped lets a name hold a scope or a drive before a colon, as
	// PowerShell's $script:a, ${variable:a} and $env:Path do. The reader
	// sets no such name, and a change to it changes the name after the
	// colon.
	Scoped bool
	// Automatic are the names the language sets itself, as PowerShell's
	// $Matches after -match and $LASTEXITCODE after a program: none is
	// literal.
	Automatic []string
	// Setters are the commands that set a variable an argument names, as
	// PowerShell's Set-Variable a 1, and, written with a leading -, the
	// parameters that do, as -OutVariable a; a * after one matches any
	// word that starts with it. One written with a trailing : is a drive:
	// any word or string that starts with it names a variable, as
	// PowerShell's Set-Item variable:a 1. A statement that holds one may
	// change any name assigned before it, and one inside a block, which
	// may run after any statement, may change any name of the file.
	Setters []string
	// Processed makes a word glued before a string process it, as Scala's
	// foo"${x}": every ${...} in it is code, which the reader does not read,
	// so a statement that holds one may set any name.
	Processed bool
	// Definers are the commands and types that define code a later
	// command runs under a name the reader cannot see, or run a string as
	// code: PowerShell's Set-Alias s Set-Variable, a script block made
	// from a string, Invoke-Expression. A string that names one counts, as
	// & 'Set-Alias' does; a type constraint does not, as [scriptblock]$a,
	// which makes no block from a string. Written with a trailing :, the
	// alias and function drives match a variable on the drive, as $alias:s,
	// too; written after ::, a static member matches when it is the word
	// or a string, as ::'Create'; written after ., a member of that name
	// matches, as .Drive; written with the row's Sigil, a variable of that
	// name matches in any scope, as $global:PSDefaultParameterValues. Once
	// a file holds one anywhere, any command may be a setter, so no name is
	// literal.
	Definers []string
	// Items are the commands that reach a variable through a path on the
	// variable drive, as PowerShell's Set-Item and Get-Item, and Locations
	// those that move the location a relative path starts from, as
	// Set-Location. A statement that holds one of Items may change any name
	// assigned before it when it also holds anything but a word, a string,
	// a number or the marks of a path or a parameter, as Set-Item $p 'b'
	// with $p 'variable:x', or when one of Locations stands before it in
	// the file.
	Items, Locations []string
	// Writers are the Items that write an item, which on the alias or the
	// function drive defines a command, as PowerShell's New-Item and
	// Set-Content: where an Items statement may set any name, one that
	// holds one of them may define any command, as a Definer does.
	Writers []string
	// Lookups are the commands that reach a command or a member by a name
	// an argument gives, as PowerShell's Get-Command and ForEach-Object
	// Name, and written after a ., the members that do, as .ForEach('Name'):
	// one given a name the reader cannot read, anything but a plain
	// argument or a block in its own arguments, may reach any command or
	// member, as a Definer does. A mark or a keyword among them, as % or
	// foreach, names the command only after a |. A parameter among them,
	// written with its dash, as Select-Object's -ExpandProperty, starts a
	// lookup of the member its value names; a * inside it ends the shortest
	// prefix a file may write, as -exp*andproperty for -exp to the whole.
	Lookups []string
	// Invokes is the word that a member's name, a string, or a word given
	// to one of Lookups holds when it runs code the reader cannot see, in
	// any case and anywhere in the name, as PowerShell's .Invoke(),
	// .DynamicInvoke(), .InvokeScript() or ForEach-Object Invoke, with
	// which a file runs a method found by reflection, a delegate or a nested
	// pipeline. A row with it reads a member named at run time, a . or a
	// :: before a variable, a bracket or a string that is not plain, as
	// $o.$n() or $o.('Invoke'+'Script')(), as such a member too.
	Invokes string
	// Pure are the members a row with Invokes lets a file call, as
	// PowerShell's .Trim() or .Add(1), whatever value they are called on.
	// PureTypes maps each type whose type object, as [string].Name, a file
	// may reach to the static members of it a file may reach, as string to
	// join for [string]::Join; a type is written in lower case, without
	// System. and without [], and a member in lower case. A pure member
	// hands back no engine object and looks up no type by name, and so
	// does a pure type's static member, which takes no delegate either. A
	// member of Pure is matched by its name alone, so it may name another
	// type's member that takes a delegate, which a file can give as a
	// method group, as $o.M, with no call written. Two do: a regex's
	// Replace takes a MatchEvaluator, and no engine method takes a Match;
	// List<T>'s ForEach takes an Action<T>, which PSVariableIntrinsics'
	// Remove(string) fits, so ForEach is one of the Lookups, quoted or
	// not, and an argument of it that is not plain or a block counts. Any other
	// call, as .GetType() or .Set('x', 'b'), any other static member or
	// type object, as [string]::Create, [delegate]::CreateDelegate or
	// [AppDomain]::CurrentDomain, a static member reached through a value,
	// as $t::M, and the PSObject member, which names members by strings,
	// may reach the engine, as a Definer does.
	Pure      []string
	PureTypes map[string][]string
	// Calls are the Lookups that call the member a plain name gives, as
	// ForEach-Object Trim or .ForEach('Trim'): that name must be one of
	// Pure, as a member called with a ( must.
	Calls []string
	// Compilers are the commands that compile and load code an argument
	// gives, as PowerShell's Add-Type, and Loads the parameters, written as
	// Setters are, with which one only loads an assembly it names, as
	// -AssemblyName. A Compilers command with anything but a Loads parameter
	// and plain names after it defines code, as a Definer does.
	Compilers, Loads []string
	// Exits are the words that end the file's run when it reaches them, as
	// PowerShell's exit and Ruby's return: what the file assigns after one
	// may never run, so none of it is literal. In a row with a Source one
	// counts anywhere in a statement at the top of the file, a function's
	// body included, since a call of the function ends the run too, and
	// the file that dot sources the run keeps what it set. In any other
	// row one counts only at its statement's own level, outside any
	// bracket or block, as x or sys.exit(), or in a statement a control
	// rules, and none in a statement that starts with def, function, fun,
	// sub or fn: a run such a word ends raises or ends the process, and
	// hands no name to whoever loaded the file. A return counts only where
	// it starts such a statement or stands in one that a condition, a loop
	// or a handler starts, as if ($c) { return }, since in a function's
	// body it ends only the function. A break or a continue in a
	// statement that a loop or a switch starts leaves only that statement,
	// unless a block no control opens holds it.
	Exits []string
	// Decimal reads a number as literal only when it is decimal digits,
	// with a point and an exponent, as PowerShell reads 010 as ten,
	// 0xFFFFFFFF as -1 and 1kb as 1024: any other number is computed.
	Decimal bool
	// Dollars makes a $ before any byte but a blank open code in a string
	// that interpolates, as PowerShell's "$?", "$1" and "$$" do.
	Dollars bool
	// RawLines keeps a string's line ends as the file writes them, as
	// PowerShell's strings keep a CRLF.
	RawLines bool
	// Source is the mark that, with a blank after it, runs another file or
	// a script block in the file's own scope, which may set any name, as
	// PowerShell's . ./more.ps1 and $y =. ./more.ps1 do, at the top or
	// inside any block; glued to a variable, a string or a bracket after
	// it, it runs that unless an operand stands glued before it, as $h.$k.
	Source string

	// The fields below are read only by the code reader, which reads the
	// members of a class as well as the statements at the top.

	// Classes are the words that open a class, an object or a module whose
	// body's assignments are its members, as Python's class or Kotlin's
	// object.
	Classes []string
	// Modifiers are the words that may stand before a member's name or a
	// class's word besides Declare, as Java's public static final.
	Modifiers []string
	// ConstantBodies are the words of Classes whose members are all
	// constants, as a Java interface's fields are.
	ConstantBodies []string
	// Selves are the names a method reaches its class's members through,
	// as this or self: this.x = 1 in a method changes the member x.
	Selves []string
	// Methods are the methods that change the value they are called on,
	// as Python's append: self.items.append(1) changes the member items,
	// while self.HOST.rstrip('/') only reads HOST.
	Methods []string
	// Constants are the words of Declare or Modifiers that make the name
	// after them a constant, which the program cannot assign again, as
	// JavaScript's const or Java's final.
	Constants []string
	// Typed reads a member whose type stands before its name, as Java's
	// int X = 1: the name is the word before the =.
	Typed bool
	// Annotations skips an @Name, and its arguments in parentheses, before
	// a member or a class, as Java's @Deprecated.
	Annotations bool
	// InClasses marks a language that writes every value inside a class,
	// as Java does, so only the code reader reads it.
	InClasses bool
}

// Bracket is a pair of brackets that holds a list, a mapping, or either.
type Bracket struct {
	Open, Close byte
	// Pre is a byte the opener is written after, as Elixir's %{.
	Pre byte
	// Items and Entries are whether the pair holds a list and a mapping.
	Items, Entries bool
	// Map makes an empty pair a mapping; otherwise it is a list.
	Map bool
}

// Prefix is a word a string may be written straight after, such as
// Python's r or f.
type Prefix struct {
	Word string
	// Fold reads the word in any case.
	Fold bool
	// Raw reads the body with no escape.
	Raw bool
	// Interp opens code inside the body, as Form.Interp does.
	Interp string
	// Bytes makes the string a bytes literal, which decodes no \u or \U.
	Bytes bool
}
