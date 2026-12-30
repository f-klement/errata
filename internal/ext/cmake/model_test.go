package cmake

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A value is literal only when every call before it, and the call that
// gives it, is one of the model in a form it takes. A call outside it
// ends the reading; a call CMake 3.31.6 or 4.5.1 may refuse makes the
// whole file not literal, before it too. Each row is a form both CMakes
// were seen to accept, refuse, or read otherwise in a pod. Planted
// breaks, each failing its row: judge passing a command the kind does not
// model; judge passing a command CMake does not have; admit recording no
// failure; policyVersionWhy passing a range whose maximum is before its
// minimum; policyVersionWhy passing a version after 3.31.6; policyForm
// passing OLD; messageForm passing SEND_ERROR; languagesForm passing a
// language no pod measured; cacheAt passing FORCE without CACHE;
// conditionSteps taking two operands in a row; loopForm passing break()
// outside a loop; close passing a definition whose name errata cannot
// read; known passing a wrapped builtin the file does not define;
// minimumForm passing a second VERSION; policyPlace passing a policy call
// inside a block.
func TestModel(t *testing.T) {
	head := "cmake_minimum_required(VERSION 3.20)\n"
	checkRules(t, map[string]rule{
		"modelled forms": {setX, "cmake_minimum_required(FATAL_ERROR VERSION 3.5...4.0)\ncmake_policy(SET CMP0180 NEW)\ncmake_policy(VERSION 3.31.6)\n" +
			"if(NOT DEFINED A AND B STREQUAL \"c\" OR IS_DIRECTORY d)\nelseif(E)\nelse()\nendif()\nmessage(CHECK_START x)\n" +
			"set(X a)\n", []string{"c:9=a [VALUE]"}},
		"minimum inverted":          {setX, "cmake_minimum_required(VERSION 3.20...3.5)\nset(X a)\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 1 may fail the configure: a range whose maximum is not a version from its minimum on, which CMake refuses) not literal"}},
		"minimum trailing dots":     {setX, "cmake_minimum_required(VERSION 3.20...)\nset(X a)\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 1 may fail the configure: a range whose maximum is not a version from its minimum on, which CMake refuses) not literal"}},
		"minimum extra argument":    {setX, "cmake_minimum_required(VERSION 3.20 3.21)\nset(X a)\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 1 may fail the configure: a form other than VERSION and one version, which the model does not take) not literal"}},
		"minimum given twice":       {setX, "cmake_minimum_required(VERSION 3.20 VERSION 2.8)\nset(X a)\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 1 may fail the configure: a form other than VERSION and one version, which the model does not take) not literal"}},
		"minimum after 3.31.6":      {setX, "cmake_minimum_required(VERSION 4.0)\nset(X a)\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 1 may fail the configure: a version after 3.31.6, which CMake 3.31.6 refuses) not literal"}},
		"old minimum in a block":    {setX, head + "block(SCOPE_FOR POLICIES)\ncmake_minimum_required(VERSION 2.8)\nendblock()\nset(X a)\n", []string{"c:5=a [VALUE] (the cmake_minimum_required() at line 3 may fail the configure: a version before 3.5, which CMake 4 refuses) not literal"}},
		"minimum in a block":        {setX, head + "block(SCOPE_FOR VARIABLES)\ncmake_minimum_required(VERSION 3.20)\nendblock()\nset(X a)\n", []string{"c:5=a [VALUE] (after the cmake_minimum_required() at line 3, inside a block without a policy scope, where the walk does not follow the policies it sets) not literal"}},
		"minimum in a policy scope": {setX, head + "block()\ncmake_minimum_required(VERSION 3.20)\nendblock()\nset(X a)\n", []string{"c:5=a [VALUE]"}},
		"old policy version":        {setX, head + "cmake_policy(VERSION 2.8)\nset(X a)\n", []string{"c:3=a [VALUE] (the cmake_policy() at line 2 may fail the configure: a version before 3.5, which CMake 4 refuses) not literal"}},
		"policy set OLD":            {setX, head + "cmake_policy(SET CMP0048 OLD)\nset(X a)\n", []string{"c:3=a [VALUE] (the cmake_policy() at line 2 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"policy 3.31.6 lacks":       {setX, head + "cmake_policy(SET CMP0181 NEW)\nset(X a)\n", []string{"c:3=a [VALUE] (the cmake_policy() at line 2 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"policy push":               {setX, head + "cmake_policy(PUSH)\ncmake_policy(POP)\nset(X a)\n", []string{"c:4=a [VALUE] (the cmake_policy() at line 2 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"send error":                {setX, head + "message(SEND_ERROR stop)\nset(X a)\n", []string{"c:3=a [VALUE] (the message() at line 2 may fail the configure: SEND_ERROR, which fails it) not literal"}},
		"send error after":          {setX, head + "set(X a)\nmessage(SEND_ERROR stop)\n", []string{"c:2=a [VALUE] (the message() at line 3 may fail the configure: SEND_ERROR, which fails it) not literal"}},
		"fatal error in a body":     {setX, head + "set(X a)\nfunction(f)\n  message(FATAL_ERROR stop)\nendfunction()\n", []string{"c:2=a [VALUE]"}},
		"no message":                {setX, head + "set(X a)\nmessage()\n", []string{"c:2=a [VALUE] (the message() at line 3 may fail the configure: no argument, which CMake refuses) not literal"}},
		"option after OBJCXX": {`{"command": "option", "arg": "VALUE", "name": "extension"}`,
			head + "project(p NONE)\nenable_language(OBJCXX)\noption(extension \"help\" ON)\n", []string{"c:4=ON [VALUE] (CMake or a call before may have set the variable, which option() then leaves as it is) not literal"}},
		"after CUDA":              {setX, head + "project(p NONE)\nenable_language(CUDA)\nset(X a)\n", []string{"c:4=a [VALUE] (after the enable_language() at line 3, the language CUDA, whose variables no pod could measure) not literal"}},
		"project of Swift":        {version, head + "project(p VERSION 1.2 LANGUAGES Swift)\n", []string{"c:2=1.2 [VERSION] (after the project() at line 2, the language Swift, whose variables no pod could measure) not literal"}},
		"unknown language":        {setX, head + "set(X a)\nproject(p FOO)\n", []string{"c:2=a [VALUE] (the project() at line 3 may fail the configure: the language \"FOO\", which CMake 3.31.6 or 4.5.1 does not have) not literal"}},
		"newer language":          {setX, head + "project(p NONE)\nset(X a)\nenable_language(Rust)\n", []string{"c:3=a [VALUE] (the enable_language() at line 4 may fail the configure: the language \"Rust\", which CMake 3.31.6 or 4.5.1 does not have) not literal"}},
		"language before project": {setX, head + "set(X a)\nenable_language(C OPTIONAL)\nproject(p NONE)\n", []string{"c:2=a [VALUE] (the enable_language() at line 3 may fail the configure: enable_language() before any project(), which CMake refuses) not literal"}},
		"unmodelled command":      {setX, head + "list(APPEND V a)\nset(X a)\n", []string{"c:3=a [VALUE] (after the list() at line 2, a command the kind does not model) not literal"}},
		"unknown command":         {setX, head + "set(X a)\nfoo()\n", []string{"c:2=a [VALUE] (the foo() at line 3 may fail the configure: a command CMake does not have) not literal"}},
		"disallowed command":      {setX, head + "set(X a)\nbuild_name(n)\n", []string{"c:2=a [VALUE] (the build_name() at line 3 may fail the configure: disallowed by policy CMP0036, which every minimum of 3.5 or later sets NEW) not literal"}},
		"command of ctest":        {setX, head + "set(X a)\nctest_sleep(0)\n", []string{"c:2=a [VALUE] (the ctest_sleep() at line 3 may fail the configure: a command of ctest's scripts, which cmake does not have) not literal"}},
		"newer command":           {setX, head + "set(X a)\ncmake_diagnostic(x)\n", []string{"c:2=a [VALUE] (the cmake_diagnostic() at line 3 may fail the configure: a command CMake 4.5.1 has and 3.31.6 does not) not literal"}},
		"FetchContent unseen":     {setX, head + "set(X a)\nFetchContent_Declare(x)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 3 may fail the configure: a command CMake does not have) not literal"}},
		"wrapped builtin call": {setX, head + "function(add_executable)\n  _add_executable(${ARGV})\nendfunction()\nset(X a)\n" +
			"add_executable(x y.c)\n", []string{"c:5=a [VALUE]"}},
		"policy range backwards":       {setX, head + "set(X a)\ncmake_policy(VERSION 3.20...3.10)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 3 may fail the configure: a range whose maximum is not a version from its minimum on, which CMake refuses) not literal"}},
		"wrapped builtin unseen":       {setX, head + "set(X a)\n_add_executable(x y.c)\n", []string{"c:2=a [VALUE] (the _add_executable() at line 3 may fail the configure: a command CMake does not have) not literal"}},
		"condition two operands":       {setX, head + "set(X a)\nif(a STREQUAL)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 3 may fail the configure: a condition that ends without its operand, which CMake refuses) not literal"}},
		"condition matches":            {setX, head + "set(X a)\nif(a MATCHES \"(\")\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 3 may fail the configure: a condition other than terms joined by AND and OR, or with MATCHES or parentheses, which the model does not take) not literal"}},
		"quoted keyword":               {setX, head + "set(X a)\nif(a \"STREQUAL\" b)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 3 may fail the configure: a condition other than terms joined by AND and OR, or with MATCHES or parentheses, which the model does not take) not literal"}},
		"break outside a loop":         {setX, head + "set(X a)\nbreak()\n", []string{"c:2=a [VALUE] (the break() at line 3 may fail the configure: outside a loop, which CMake refuses) not literal"}},
		"else outside an if":           {setX, head + "set(X a)\nelse()\n", []string{"error: c:3: else() outside an if() or after its else(), which CMake refuses"}},
		"range of a word":              {setX, head + "set(X a)\nforeach(i RANGE x)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: RANGE of other than numbers, which CMake refuses) not literal"}},
		"cache without a type":         {setX, head + "set(X a)\nset(Y b CACHE STRING)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: CACHE without a type and a docstring, or FORCE without CACHE, which CMake refuses) not literal"}},
		"force without cache":          {setX, head + "set(X a)\nset(Y b c d FORCE)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: CACHE without a type and a docstring, or FORCE without CACHE, which CMake refuses) not literal"}},
		"cache among values":           {setX, head + "set(X a CACHE STRING doc FORCE extra)\n", []string{"c:2=a [VALUE] (after the set() at line 2, a CACHE among the values, which the kind would take for the cache's) not literal"}},
		"cache of a bad type":          {setX, head + "set(X a CACHE BOGUS doc)\n", []string{"c:2=a [VALUE] (after the set() at line 2, a cache type CMake converts to STRING) not literal"}},
		"option of four":               {setX, head + "set(X a)\noption(O h ON x)\n", []string{"c:2=a [VALUE] (the option() at line 3 may fail the configure: other than two or three arguments, which CMake refuses) not literal"}},
		"unset of two":                 {setX, head + "set(X a)\nunset(Y Z)\n", []string{"c:2=a [VALUE] (the unset() at line 3 may fail the configure: a form other than a name with CACHE or PARENT_SCOPE, which CMake refuses) not literal"}},
		"project version twice":        {setX, head + "set(X a)\nproject(p VERSION 1 VERSION 2 LANGUAGES NONE)\n", []string{"c:2=a [VALUE] (the project() at line 3 may fail the configure: an argument or a keyword given twice where project() takes a keyword, which CMake refuses) not literal"}},
		"language before VERSION":      {setX, head + "set(X a)\nproject(p C VERSION 1)\n", []string{"c:2=a [VALUE] (the project() at line 3 may fail the configure: an argument or a keyword given twice where project() takes a keyword, which CMake refuses) not literal"}},
		"definition of an unread name": {setX, head + "function(\"${N}\")\nendfunction()\nset(X a)\n", []string{"c:4=a [VALUE] (after a definition at line 3 whose name errata cannot read, which may replace a command the kind reads) not literal"}},
		"definition of no name":        {setX, head + "set(X a)\nfunction(${N})\nendfunction()\n", []string{"c:2=a [VALUE] (the function() at line 3 may fail the configure: no name, or one errata cannot count, which CMake refuses when it is none) not literal"}},
		"function without a name":      {setX, head + "set(X a)\nfunction()\nendfunction()\n", []string{"c:2=a [VALUE] (the function() at line 3 may fail the configure: no name, or one errata cannot count, which CMake refuses when it is none) not literal"}},
		"block propagate":              {setX, head + "block(SCOPE_FOR VARIABLES PROPAGATE Y)\nendblock()\nset(X a)\n", []string{"c:4=a [VALUE]"}},
		"block of a word":              {setX, head + "set(X a)\nblock(FOO)\nendblock()\n", []string{"c:2=a [VALUE] (the block() at line 3 may fail the configure: a form other than SCOPE_FOR and PROPAGATE, which CMake refuses) not literal"}},
		"block of a reference":         {setX, head + "set(X a)\nblock(${V})\nendblock()\n", []string{"c:2=a [VALUE] (the block() at line 3 may fail the configure: an argument errata cannot read, which may stand for any number of arguments) not literal"}},
		"block scope of nothing":       {setX, head + "set(X a)\nblock(SCOPE_FOR)\nendblock()\n", []string{"c:2=a [VALUE] (the block() at line 3 may fail the configure: SCOPE_FOR without POLICIES or VARIABLES, which CMake refuses) not literal"}},
		"include of a file":            {setX, head + "include(x.cmake OPTIONAL)\nset(X a)\n", []string{"c:3=a [VALUE] (after the include() at line 2, which runs a file errata does not read) not literal"}},
		"find_package ends":            {setX, head + "find_package(Zed)\nset(X a)\n", []string{"c:3=a [VALUE] (after the find_package() at line 2, which runs a find module errata does not read) not literal"}},
		"find_package refused":         {setX, head + "set(X a)\nfind_package(Zed 1.0 STRAY)\n", []string{"c:2=a [VALUE] (the find_package() at line 3 may fail the configure: an argument find_package() does not take, which CMake refuses) not literal"}},
	})
}

// Each form of a call of the model is in it only when CMake 3.31.6 and
// 4.5.1 both take it the same, under the policies the walk tracks; a
// form either refuses makes the whole file not literal. Each row is a
// form both CMakes were seen to accept or refuse in a pod
// (policy-dependent forms, the structure of if() and foreach(), the
// arguments of break(), continue() and return(), warnings a variable
// turns into errors, set() of arguments errata cannot read, and
// FetchContent_Declare() and block() forms). Planted breaks, each failing
// its row: needs passing a lost policy state; behaviour ignoring a SET;
// policyVersionOf taking a range's minimum; close keeping the policies of
// a policy scope; policyLoops marking no loop; loopForm passing an
// argument; elseForm passing a second else(); inMode passing a word
// before LISTS; inModeWhy passing two variables for LISTS; switchWrite
// passing ON; messageForm passing DEPRECATION after a write;
// unknownSetForm passing an unknown last argument; declareWhy passing
// URL last; propagateForm passing SCOPE_FOR POLICIES; returnForm passing
// an argument under NEW; policySet refusing OLD of CMP0066.
func TestModelForms(t *testing.T) {
	checkRules(t, map[string]rule{
		"path equal under OLD":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 3 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"path equal under NEW":                {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"path equal of a range":               {setX, "cmake_minimum_required(VERSION 3.20...3.24)\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"path equal after a lower version":    {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\ncmake_policy(VERSION 3.20)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 4 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"path equal set OLD":                  {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\ncmake_policy(SET CMP0139 OLD)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 4 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"path equal set NEW":                  {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ncmake_policy(SET CMP0139 NEW)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"path equal without a minimum":        {setX, "set(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:1=a [VALUE] (the if() at line 2 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"return argument under NEW":           {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nreturn(x)\n", []string{"c:2=a [VALUE] (the return() at line 3 may fail the configure: return() with an argument other than PROPAGATE under the behaviour policy CMP0140 has here, which CMake refuses) not literal"}},
		"return argument under OLD":           {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nreturn(x)\n", []string{"c:2=a [VALUE]"}},
		"return propagate under NEW":          {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nreturn(PROPAGATE V)\n", []string{"c:2=a [VALUE]"}},
		"return argument set NEW":             {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ncmake_policy(SET CMP0140 NEW)\nreturn(x)\n", []string{"c:2=a [VALUE] (the return() at line 4 may fail the configure: return() with an argument other than PROPAGATE under the behaviour policy CMP0140 has here, which CMake refuses) not literal"}},
		"policy scope restores":               {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nblock(SCOPE_FOR POLICIES)\ncmake_policy(SET CMP0139 OLD)\nendblock()\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"variable scope keeps":                {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nblock(SCOPE_FOR VARIABLES)\ncmake_policy(SET CMP0139 OLD)\nendblock()\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"policy in a loop":                    {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nforeach(i a b)\nif(a PATH_EQUAL b)\nendif()\ncmake_policy(SET CMP0139 OLD)\nendforeach()\n", []string{"c:2=a [VALUE] (the if() at line 4 may fail the configure: PATH_EQUAL, which CMake refuses under one behaviour of policy CMP0139, and a loop at line 3 whose body sets policies, which may run again after them) not literal"}},
		"policy in an if":                     {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nif(1)\ncmake_policy(SET CMP0139 OLD)\nendif()\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"two dots read the first":             {setX, "cmake_minimum_required(VERSION 3.24..3.10)\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"two dots, policy before":             {setX, "cmake_minimum_required(VERSION 3.10..3.24)\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE] (the if() at line 3 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"policy in a body":                    {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nfunction(f)\ncmake_policy(SET CMP0139 NEW)\nif(a PATH_EQUAL b)\nendif()\nendfunction()\n", []string{"c:2=a [VALUE]"}},
		"compiler module name":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(src_in 1)\nproject(p C)\n", []string{"c:2=a [VALUE] (the project() at line 4 may fail the configure: project() of a language after a write of src_in, a name CMake's compiler modules may read) not literal"}},
		"measured name before project":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(BUILD_TESTING ON)\nproject(p C)\n", []string{"c:2=a [VALUE]"}},
		"unread name before project":          {version, "cmake_minimum_required(VERSION 3.20)\nset(HELLO_VERSION 1.2.3)\nproject(hello VERSION ${HELLO_VERSION} LANGUAGES C)\n", []string{"c:2=1.2.3 [VERSION]"}},
		"language name before project":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(COMPILER_C_X 1)\nproject(p C)\n", []string{"c:2=a [VALUE] (the project() at line 4 may fail the configure: project() of a language after a write of COMPILER_C_X, a name CMake's compiler modules may read) not literal"}},
		"guarded policy":                      {setX, "cmake_minimum_required(VERSION 3.20)\nif(POLICY CMP0139)\n  cmake_policy(SET CMP0139 NEW)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:5=a [VALUE]"}},
		"guarded policy, elseif":              {setX, "cmake_minimum_required(VERSION 3.20)\nif(POLICY CMP0139)\nelseif(1)\n  cmake_policy(SET CMP0139 NEW)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:6=a [VALUE] (after the cmake_policy() at line 4, inside a block without a policy scope, where the walk does not follow the policies it sets) not literal"}},
		"guarded policy, then elseif":         {setX, "cmake_minimum_required(VERSION 3.20)\nif(POLICY CMP0139)\n  cmake_policy(SET CMP0139 NEW)\nelseif(1)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:6=a [VALUE]"}},
		"guarded policy, else":                {setX, "cmake_minimum_required(VERSION 3.20)\nif(POLICY CMP0139)\nelse()\n  cmake_policy(SET CMP0139 NEW)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:6=a [VALUE] (after the cmake_policy() at line 4, inside a block without a policy scope, where the walk does not follow the policies it sets) not literal"}},
		"quoted operands":                     {setX, "cmake_minimum_required(VERSION 3.20)\nset(V a)\nif(\"${V}\" STREQUAL \"a\")\nendif()\nset(X a)\n", []string{"c:5=a [VALUE]"}},
		"quoted unended reference":            {setX, "cmake_minimum_required(VERSION 3.20)\nset(V a)\nif(\"${V\" STREQUAL \"a\")\nendif()\nset(X a)\n", []string{"c:5=a [VALUE] (the if() at line 3 may fail the configure: a quoted argument with an escape or a reference that does not end, which CMake may refuse) not literal"}},
		"directory word":                      {setX, "cmake_minimum_required(VERSION 3.20)\nset(X ${CMAKE_CURRENT_SOURCE_DIR}/n)\n", []string{"c:2=${CMAKE_CURRENT_SOURCE_DIR}/n [VALUE] (a directory CMake sets, which errata does not read) not literal"}},
		"unknown word":                        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X ${U}/n)\n", []string{"c:2=${U}/n [VALUE] (the variable \"U\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"unclosed after the end":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nadd_custom_target(t)\nif(1)\n", []string{"error: c:4: a if() that no endif() closes, which CMake refuses"}},
		"closer after the end":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nadd_custom_target(t)\nendif()\n", []string{"error: c:4: endif() closes other than the innermost open block, which CMake refuses"}},
		"else twice after the end":            {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nadd_custom_target(t)\nif(1)\nelse()\nelse()\nendif()\n", []string{"error: c:6: else() outside an if() or after its else(), which CMake refuses"}},
		"definition after the end":            {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nadd_custom_target(t)\nfunction(project)\nendfunction()\n", []string{"c:2=a [VALUE]"}},
		"body keeps its policies":             {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nfunction(f)\nif(a PATH_EQUAL b)\nendif()\nendfunction()\n", []string{"c:2=a [VALUE]"}},
		"exec_program removed":                {setX, "cmake_minimum_required(VERSION 3.28)\nset(X a)\nexec_program(true)\n", []string{"c:2=a [VALUE] (the exec_program() at line 3 may fail the configure: a command the policy removes under the behaviour policy CMP0153 has here, which CMake refuses) not literal"}},
		"exec_program kept":                   {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nexec_program(true)\n", []string{"c:2=a [VALUE]"}},
		"policy OLD from CMP0066":             {setX, "cmake_minimum_required(VERSION 3.20)\ncmake_policy(SET CMP0066 OLD)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"policy OLD before CMP0066":           {setX, "cmake_minimum_required(VERSION 3.20)\ncmake_policy(SET CMP0065 OLD)\nset(X a)\n", []string{"c:3=a [VALUE] (the cmake_policy() at line 2 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"break of an argument":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(i a)\nbreak(x)\nendforeach()\n", []string{"c:2=a [VALUE] (the break() at line 4 may fail the configure: an argument, which CMake refuses) not literal"}},
		"continue of an argument":             {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(i a)\ncontinue(\"\")\nendforeach()\n", []string{"c:2=a [VALUE] (the continue() at line 4 may fail the configure: an argument, which CMake refuses) not literal"}},
		"else twice":                          {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nif(1)\nelse()\nelse()\nendif()\n", []string{"error: c:5: else() outside an if() or after its else(), which CMake refuses"}},
		"elseif after else":                   {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nif(1)\nelse()\nelseif(1)\nendif()\n", []string{"error: c:5: elseif() outside an if() or after its else(), which CMake refuses"}},
		"else of a nested if":                 {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nif(0)\nelse()\nif(1)\nelse()\nendif()\nendif()\n", []string{"c:2=a [VALUE]"}},
		"foreach in of a word":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(i IN BOGUS)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a word after IN that is not LISTS, ITEMS or ZIP_LISTS, which CMake refuses) not literal"}},
		"foreach lists of two variables":      {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(a b IN LISTS l)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: more than one variable for LISTS or ITEMS, which CMake refuses) not literal"}},
		"foreach zip of other counts":         {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(a b c IN ZIP_LISTS l m)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a count of variables other than the lists of ZIP_LISTS, which CMake refuses) not literal"}},
		"foreach zip beside items":            {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(a IN ZIP_LISTS l ITEMS x)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: ZIP_LISTS beside LISTS or ITEMS, which CMake refuses) not literal"}},
		"foreach in without a variable":       {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(IN LISTS l)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: IN without a variable before it, which CMake refuses) not literal"}},
		"foreach range after in":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(i IN RANGE 3)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a word after IN that is not LISTS, ITEMS or ZIP_LISTS, which CMake refuses) not literal"}},
		"foreach forms both take":             {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(a b IN ZIP_LISTS l m)\nendforeach()\nforeach(i IN ITEMS a LISTS b)\nendforeach()\nforeach(i IN)\nendforeach()\nforeach(a b c)\nendforeach()\n", []string{"c:2=a [VALUE]"}},
		"deprecation errors on":               {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(CMAKE_ERROR_DEPRECATED ON)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of CMAKE_ERROR_DEPRECATED, a variable CMake reads, which the model does not follow) not literal"}},
		"deprecation errors off":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(CMAKE_ERROR_DEPRECATED x)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"deprecation after a write":           {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(CMAKE_ERROR_DEPRECATED OFF)\nmessage(DEPRECATION d)\n", []string{"c:2=a [VALUE] (the message() at line 4 may fail the configure: DEPRECATION after a call that may have set CMAKE_ERROR_DEPRECATED, which turns it into an error) not literal"}},
		"deprecation alone":                   {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nmessage(DEPRECATION d)\n", []string{"c:2=a [VALUE]"}},
		"developer errors on":                 {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(CMAKE_SUPPRESS_DEVELOPER_ERRORS OFF)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of CMAKE_SUPPRESS_DEVELOPER_ERRORS, a variable CMake reads, which the model does not follow) not literal"}},
		"developer errors empty":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(CMAKE_SUPPRESS_DEVELOPER_ERRORS \"\")\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"author warning after an unread name": {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\noption(\"${U}\" h ON)\nmessage(AUTHOR_WARNING w)\n", []string{"c:2=a [VALUE] (the message() at line 4 may fail the configure: AUTHOR_WARNING after a call that may have set CMAKE_SUPPRESS_DEVELOPER_ERRORS, which turns it into an error) not literal"}},
		"deprecation errors by option":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\noption(CMAKE_ERROR_DEPRECATED \"\" ON)\n", []string{"c:2=a [VALUE] (the option() at line 3 may fail the configure: a write of CMAKE_ERROR_DEPRECATED, a variable CMake reads, which the model does not follow) not literal"}},
		"deprecation errors by a loop":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nforeach(CMAKE_ERROR_DEPRECATED ON)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a write of CMAKE_ERROR_DEPRECATED, a variable CMake reads, which the model does not follow) not literal"}},
		"deprecation errors by a policy":      {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ncmake_policy(GET CMP0001 CMAKE_ERROR_DEPRECATED)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 3 may fail the configure: a write of CMAKE_ERROR_DEPRECATED, a variable CMake reads, which the model does not follow) not literal"}},
		"bad cache type after an unread name": {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\noption(\"${U}\" h ON)\nset(V a CACHE BOGUS d)\n", []string{"c:2=a [VALUE] (the set() at line 4 may fail the configure: a cache type CMake converts to STRING with a warning, which a call before may have turned into an error) not literal"}},
		"declare both find_package keywords":  {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d URL u OVERRIDE_FIND_PACKAGE FIND_PACKAGE_ARGS)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: both OVERRIDE_FIND_PACKAGE and FIND_PACKAGE_ARGS, which FetchContent refuses) not literal"}},
		"declare both in one argument":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d URL u \"OVERRIDE_FIND_PACKAGE;FIND_PACKAGE_ARGS\")\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: both OVERRIDE_FIND_PACKAGE and FIND_PACKAGE_ARGS, which FetchContent refuses) not literal"}},
		"declare an empty name":               {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(\"\" URL u)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: an empty name, which FetchContent refuses) not literal"}},
		"declare URL last":                    {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d URL)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: URL last, without the URL it needs, which FetchContent refuses) not literal"}},
		"declare a closing bracket":           {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d URL \"a]==]b\")\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: an argument that holds ]==], which ends the bracket FetchContent passes it on in) not literal"}},
		"declare a listed svn":                {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d SVN_REPOSITORY \"a;b\")\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: a ; in the value of SVN_REPOSITORY, which FetchContent passes on unquoted) not literal"}},
		"declare a relative git":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(d GIT_REPOSITORY ../x)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 4 may fail the configure: a relative GIT_REPOSITORY, which FetchContent resolves against the project's own git remote) not literal"}},
		"declare URL after a switch":          {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(CMAKE_SUPPRESS_DEVELOPER_ERRORS ON)\ninclude(FetchContent)\nFetchContent_Declare(d URL u)\n", []string{"c:2=a [VALUE] (the FetchContent_Declare() at line 5 may fail the configure: URL without DOWNLOAD_EXTRACT_TIMESTAMP after a call that may have turned the warning FetchContent then gives into an error) not literal"}},
		"declare a listed name":               {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\ninclude(FetchContent)\nFetchContent_Declare(\"a;b\" URL u DOWNLOAD_EXTRACT_TIMESTAMP ON)\n", []string{"c:2=a [VALUE]"}},
		"set of an unknown last":              {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V ${U})\n", []string{"c:2=a [VALUE]"}},
		"set of two literals last":            {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V ${U} a b)\n", []string{"c:2=a [VALUE]"}},
		"set forced after an unknown":         {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V a ${U} STRING doc FORCE)\n", []string{"c:2=a [VALUE]"}},
		"set of an unknown to the parent":     {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V ${U} PARENT_SCOPE)\n", []string{"c:2=a [VALUE]"}},
		"set of a quoted unknown last":        {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V a \"${U}\")\n", []string{"c:2=a [VALUE]"}},
		"set cache after an unknown":          {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nset(V ${U} CACHE STRING doc)\n", []string{"c:2=a [VALUE]"}},
		"set of an unknown before a type":     {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\noption(\"${U}\" h ON)\nset(V ${U} BOGUS doc)\n", []string{"c:2=a [VALUE]"}},
		"propagate without variables":         {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nblock(SCOPE_FOR POLICIES PROPAGATE V)\nendblock()\n", []string{"c:2=a [VALUE] (the block() at line 3 may fail the configure: PROPAGATE without a scope for variables, which CMake refuses) not literal"}},
		"propagate in a default scope":        {setX, "cmake_minimum_required(VERSION 3.20)\nblock(PROPAGATE V)\nendblock()\nset(X a)\n", []string{"c:4=a [VALUE]"}},
	})
}

// A file below a CMakeLists.txt the request carries is not its project's
// top: that file adds it through add_subdirectory() or include(), and may
// set a variable, a policy or FetchContent's content before it (both
// CMakes gave a parent's set(BUILD_X OFF) over the sub's option() in a
// pod). Among them may be a variable CMake reads, which makes a call of
// the model in the file fail, such as a policy version minimum CMake 4.5.1
// refuses at cmake_minimum_required(), so no value of such a file is
// literal. A file with no such file above it in the request is read as
// its project's top.
// Planted breaks, each failing its row: parentWhy passing a CMakeLists.txt
// in a directory above; parentWhy taking the file itself for its parent.
func TestParent(t *testing.T) {
	root := accepttest.File("CMakeLists.txt", "cmake_minimum_required(VERSION 3.20)\nproject(r NONE)\nset(BUILD_X OFF)\nadd_subdirectory(sub)\n")
	sub := "cmake_minimum_required(VERSION 3.20)\nproject(s NONE)\noption(BUILD_X \"h\" ON)\nset(Y a CACHE STRING \"\")\nset(Z z)\n" +
		"include(FetchContent)\nFetchContent_Declare(dep GIT_REPOSITORY https://e.org/d.git GIT_TAG v1)\n"
	opt := `{"command": "option", "arg": "VALUE", "name": "BUILD_X"}`
	below := "(below CMakeLists.txt, which may set the variable, a policy or the content before CMake reads this file) not literal"
	for name, c := range map[string]struct {
		spec  string
		files []wire.File
		want  string
	}{
		"option below the root":     {opt, []wire.File{root, accepttest.File("sub/CMakeLists.txt", sub)}, "sub/CMakeLists.txt:3=ON [VALUE] " + below},
		"option alone":              {opt, []wire.File{accepttest.File("sub/CMakeLists.txt", sub)}, "sub/CMakeLists.txt:3=ON [VALUE]"},
		"cache below the root":      {`{"command": "set", "name": "Y"}`, []wire.File{root, accepttest.File("sub/CMakeLists.txt", sub)}, "sub/CMakeLists.txt:4=a [VALUE] " + below},
		"normal set below the root": {`{"command": "set", "name": "Z"}`, []wire.File{root, accepttest.File("sub/CMakeLists.txt", sub)}, "sub/CMakeLists.txt:5=z [VALUE] " + below},
		"declare below the root": {`{"command": "FetchContent_Declare", "arg": "GIT_TAG", "name": "dep"}`, []wire.File{root, accepttest.File("sub/CMakeLists.txt", sub)},
			"sub/CMakeLists.txt:7=v1 [GIT_TAG] " + below},
		"root beside its sub":    {`{"command": "set", "name": "BUILD_X"}`, []wire.File{root, accepttest.File("sub/CMakeLists.txt", sub)}, "CMakeLists.txt:3=OFF [VALUE]"},
		"module beside the root": {opt, []wire.File{root, accepttest.File("x.cmake", "cmake_minimum_required(VERSION 3.20)\noption(BUILD_X \"h\" ON)\n")}, "x.cmake:2=ON [VALUE] " + below},
		"sibling directories":    {opt, []wire.File{accepttest.File("a/CMakeLists.txt", "add_subdirectory(../b b)\n"), accepttest.File("b/CMakeLists.txt", sub)}, "b/CMakeLists.txt:3=ON [VALUE]"},
		"policy form before the minimum below": {`{"command": "set", "name": "Z"}`, []wire.File{root, accepttest.File("sub/CMakeLists.txt", "set(Z z)\nif(a PATH_EQUAL b)\nendif()\ncmake_minimum_required(VERSION 3.25)\n")},
			"sub/CMakeLists.txt:1=z [VALUE] " + below},
	} {
		if got := strings.Join(cells(ext.Extract(t, c.spec, c.files...)), "\n"); got != c.want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, got, c.want)
		}
	}
}

// CMake reads variables that decide what a later call of the model does:
// policy defaults and the policy version minimum, project() hooks, the
// toolchain and compilers, package switches, FetchContent's switches,
// the environment and the warning switches. A call of the model that
// writes one fails the file, unless allowedWrites holds it; one that
// writes a name errata cannot read, the end of the reading, and a
// function or macro body leave them unknown, and every form that reads
// one then fails the file. A definition of a command of the model ends
// the reading, and so does a call of a definition, whose body the walk
// does not follow; after the end no block restores policies. CMake warns
// at a policy version before 3.10, at SET to OLD, and at option() under
// the OLD behaviour of CMP0077; after a write of the switch that turns the
// warning into an error, each fails the file. A while() errata cannot show
// false may never end. Each row is a form both CMakes were seen to accept,
// refuse or read otherwise in a pod (testdata/oracle.txtar, the r5-
// cases, and the fifth round's probes). Planted breaks, each failing its
// row: cmakeReads passing ENV{}; writeWhy passing every name; written
// leaving out option(), cmake_policy(GET) or project(); loopVariables
// leaving out the zipped names; unknownVariables passing a body;
// readsVariables passing; close passing a definition of a command of the
// model; close restoring policies after the end; apply setting policies
// after the end; stop keeping the variables; deprecatedForm passing; deprecatedBefore 3.5; optionForm
// passing CMP0077 OLD; whileForm passing any condition; falseConstant
// passing 1.
func TestReadVariables(t *testing.T) {
	head := "cmake_minimum_required(VERSION 3.20)\nset(X a)\n"
	unread := "option(\"${U}\" h ON)\n"
	checkRules(t, map[string]rule{
		"project hook":                  {setX, head + "set(CMAKE_PROJECT_INCLUDE nope.cmake)\nproject(q NONE)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of CMAKE_PROJECT_INCLUDE, a variable CMake reads, which the model does not follow) not literal"}},
		"policy default":                {setX, head + "set(CMAKE_POLICY_DEFAULT_CMP0140 NEW)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of CMAKE_POLICY_DEFAULT_CMP0140, a variable CMake reads, which the model does not follow) not literal"}},
		"package switch by option":      {setX, head + "option(CMAKE_DISABLE_FIND_PACKAGE_Zed \"h\" ON)\n", []string{"c:2=a [VALUE] (the option() at line 3 may fail the configure: a write of CMAKE_DISABLE_FIND_PACKAGE_Zed, a variable CMake reads, which the model does not follow) not literal"}},
		"toolchain unset":               {setX, head + "unset(CMAKE_TOOLCHAIN_FILE)\n", []string{"c:2=a [VALUE] (the unset() at line 3 may fail the configure: a write of CMAKE_TOOLCHAIN_FILE, a variable CMake reads, which the model does not follow) not literal"}},
		"environment":                   {setX, head + "set(ENV{CC} /nonexistent/cc)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of ENV{CC}, a variable CMake reads, which the model does not follow) not literal"}},
		"FetchContent switch":           {setX, head + "set(FETCHCONTENT_TRY_FIND_PACKAGE_MODE BOGUS)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of FETCHCONTENT_TRY_FIND_PACKAGE_MODE, a variable CMake reads, which the model does not follow) not literal"}},
		"loop variable":                 {setX, head + "foreach(CMAKE_C_COMPILER a)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a write of CMAKE_C_COMPILER, a variable CMake reads, which the model does not follow) not literal"}},
		"zipped loop variables":         {setX, head + "foreach(CMAKE IN ZIP_LISTS l m)\nendforeach()\n", []string{"c:2=a [VALUE] (the foreach() at line 3 may fail the configure: a write of CMAKE_0, a variable CMake reads, which the model does not follow) not literal"}},
		"policy into a variable":        {setX, head + "cmake_policy(GET CMP0001 CMAKE_X)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 3 may fail the configure: a write of CMAKE_X, a variable CMake reads, which the model does not follow) not literal"}},
		"project of CMake's prefix":     {setX, head + "project(CMAKE NONE)\n", []string{"c:2=a [VALUE] (the project() at line 3 may fail the configure: a write of CMAKE_VERSION, a variable CMake reads, which the model does not follow) not literal"}},
		"allowed names":                 {setX, head + "set(CMAKE_CXX_STANDARD 17)\nset(CMAKE_EXPORT_COMPILE_COMMANDS ON)\nproject(q C)\n", []string{"c:2=a [VALUE]"}},
		"unread name, project":          {setX, head + unread + "project(q NONE)\n", []string{"c:2=a [VALUE] (the project() at line 4 may fail the configure: project(), which runs the hooks, the toolchain and the compilers variables name, after a call that may have written a variable CMake reads, which errata cannot name) not literal"}},
		"unread name, language":         {setX, head + unread + "enable_language(C)\n", []string{"c:2=a [VALUE] (the enable_language() at line 4 may fail the configure: enable_language(), which runs the compilers and the files variables name, after a call that may have written a variable CMake reads, which errata cannot name) not literal"}},
		"unread name, package":          {setX, head + unread + "find_package(Zed)\n", []string{"c:2=a [VALUE] (the find_package() at line 4 may fail the configure: find_package(), which variables such as CMAKE_DISABLE_FIND_PACKAGE_<name> decide, after a call that may have written a variable CMake reads, which errata cannot name) not literal"}},
		"unread name, policy version":   {setX, head + unread + "cmake_policy(VERSION 3.20)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 4 may fail the configure: a policy version, which a policy default or CMAKE_POLICY_VERSION_MINIMUM changes, after a call that may have written a variable CMake reads, which errata cannot name) not literal"}},
		"end, then project":             {setX, head + "list(APPEND L a)\nproject(q NONE)\n", []string{"c:2=a [VALUE]"}},
		"end, then declare":             {setX, head + "list(APPEND L a)\ninclude(FetchContent)\nFetchContent_Declare(d GIT_TAG v1)\n", []string{"c:2=a [VALUE]"}},
		"package in a body":             {setX, head + "function(f)\nfind_package(Zed)\nendfunction()\n", []string{"c:2=a [VALUE]"}},
		"redefined cmake_policy":        {setX, head + "macro(cmake_policy)\nendmacro()\ncmake_policy(SET CMP0139 NEW)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"version by a redefined policy": {setX, "cmake_minimum_required(VERSION 3.20)\nset(X a)\nmacro(cmake_policy)\nendmacro()\ncmake_policy(VERSION 3.25)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"redefined message":             {setX, "cmake_minimum_required(VERSION 3.20)\nfunction(message)\nendfunction()\nset(X a)\n", []string{"c:4=a [VALUE] (after a definition at line 3 of message(), a command of the model, whose calls then run the file's body) not literal"}},
		"called function":               {setX, head + "function(f)\ncmake_policy(SET CMP0140 NEW)\nendfunction()\nf()\nreturn(x)\n", []string{"c:2=a [VALUE]"}},
		"set after the end":             {setX, head + "include(x.cmake)\nset(V STATUS)\nmessage(${V} x)\n", []string{"c:2=a [VALUE]"}},
		"no scope after the end":        {setX, "cmake_minimum_required(VERSION 3.25)\nset(X a)\nblock()\ninclude(x.cmake)\nendblock()\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"old minimum after a switch":    {setX, head + "set(CMAKE_ERROR_DEPRECATED OFF)\ncmake_policy(VERSION 3.9)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 4 may fail the configure: a policy version before 3.10, at which CMake gives a deprecation warning, after a call that may have set CMAKE_ERROR_DEPRECATED, which turns it into an error) not literal"}},
		"old range after a switch":      {setX, head + "set(CMAKE_ERROR_DEPRECATED OFF)\ncmake_policy(VERSION 3.5...3.10)\n", []string{"c:2=a [VALUE]"}},
		"set OLD after a switch":        {setX, head + "set(CMAKE_ERROR_DEPRECATED OFF)\ncmake_policy(SET CMP0100 OLD)\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 4 may fail the configure: SET to OLD, at which CMake gives a deprecation warning, after a call that may have set CMAKE_ERROR_DEPRECATED, which turns it into an error) not literal"}},
		"option under OLD CMP0077":      {setX, head + "set(CMAKE_SUPPRESS_DEVELOPER_ERRORS ON)\ncmake_policy(VERSION 3.12)\noption(O h ON)\n", []string{"c:2=a [VALUE] (the option() at line 5 may fail the configure: an option() CMake may warn at under the OLD behaviour of policy CMP0077, after a call that may have set CMAKE_SUPPRESS_DEVELOPER_ERRORS, which turns the warning into an error) not literal"}},
		"option under NEW CMP0077":      {setX, head + "set(CMAKE_SUPPRESS_DEVELOPER_ERRORS ON)\ncmake_policy(VERSION 3.13)\noption(O h ON)\n", []string{"c:2=a [VALUE]"}},
		"endless while":                 {setX, head + "while(1)\nendwhile()\n", []string{"c:2=a [VALUE] (the while() at line 3 may fail the configure: a while() whose condition errata cannot show false, which may never end) not literal"}},
		"false whiles":                  {setX, head + "while(FALSE)\nendwhile()\nwhile(x-NOTFOUND)\nendwhile()\nwhile(\"\")\nendwhile()\n", []string{"c:2=a [VALUE]"}},
	})
}

// A form at the edge of what CMake takes reads as CMake reads it: a
// cmake_policy(SET) inside its if(POLICY) counts only for NEW or OLD, and
// OLD of a policy before CMP0066 fails there as at the top level; a count
// of arguments, numbers or blocks at its bound is taken, one past it is
// not; a file that ends a form early, or a call before its definition,
// is refused as CMake refuses it. Planted breaks, each failing its row:
// guardedSet taking a value other than NEW or OLD; guardedSetForm
// failing NEW, or OLD of CMP0066, or passing OLD of CMP0048; policyForm
// refusing GET; judge reading a later definition at the top level;
// cacheAt taking FORCE fourth for the cache's; set binding a set() of no
// value; setValue keeping PARENT_SCOPE in the value; raisesNowhere
// false for a set() or unset() to PARENT_SCOPE at the top level, which
// sets nothing there, or true inside a block, whose parent it sets, or
// for set(PARENT_SCOPE), which unsets a variable of that name, or for a
// name starting ENV{, which CMake reads before PARENT_SCOPE;
// setForm or unsetForm passing a name starting CACHE{, which CMake 4.5.1
// reads as a cache entry's and 3.31.6 as a variable's; setForm going on
// past a name errata cannot read that may start CACHE{, or
// mayStartCacheEntry missing CACHE{ in a bracket, after a quote, in part
// or with more after it, or taking cache{ or a literal name;
// namesCacheEntry reading the name of an unset() of none;
// parentScopeForm passing it after a call that may
// have set the developer warning switch; settled taking four
// literal arguments after an unknown one for fewer; isForced missing
// FORCE; literalTail taking no argument; cacheWordLast reading CACHE
// where it is not; unset refusing a literal CACHE; writes taking a
// literal name for an unknown one; optionForm refusing three arguments;
// option() dropping the help text of two; minimumForm reading past no
// argument; policyVersionWhy refusing a range of one version or four
// numbers; minimumRequired reading past VERSION last; policyScope
// reading PROPAGATE as a SCOPE_FOR; foreachForm reading past one
// argument; rangeWhy refusing three numbers; loopForm missing the
// outermost loop or walking out of the blocks; track skipping the loop
// variable; validName refusing a /;
// project() reading past VERSION last or taking a keyword for its value,
// refusing LANGUAGES with no language or reading it as the default ones;
// isNumber refusing nine digits; findPackageVersion skipping a call of
// two arguments; nameWhy reading a find_package() as a declaration;
// fetchValues counting a keyword down; declare taking a literal name for
// an unknown one; declareWhy reading past GIT_REPOSITORY last.
func TestFormsAtTheirEdges(t *testing.T) {
	h := "cmake_minimum_required(VERSION 3.20)\n"
	fc := "include(FetchContent)\n"
	setY := `{"command": "set", "name": "Y"}`
	gitTag := `{"command": "FetchContent_Declare", "arg": "GIT_TAG"}`
	findVersion := `{"command": "find_package", "arg": "VERSION"}`
	findName := `{"command": "find_package", "arg": "NAME"}`
	optionHelp := `{"command": "option", "arg": "HELP", "name": "O"}`
	minimum := `{"command": "cmake_minimum_required", "arg": "VERSION"}`
	checkRules(t, map[string]rule{
		"guarded SET of another value":         {setX, h + "if(POLICY CMP0139)\n  cmake_policy(SET CMP0139 FOO)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:5=a [VALUE] (the cmake_policy() at line 3 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"guarded SET OLD":                      {setX, h + "if(POLICY CMP0139)\n  cmake_policy(SET CMP0139 OLD)\nendif()\nset(X a)\nif(a PATH_EQUAL b)\nendif()\n", []string{"c:5=a [VALUE] (the if() at line 6 may fail the configure: PATH_EQUAL under the behaviour policy CMP0139 has here, which CMake refuses) not literal"}},
		"guarded OLD before CMP0066":           {setX, h + "set(X a)\nif(POLICY CMP0048)\n  cmake_policy(SET CMP0048 OLD)\nendif()\n", []string{"c:2=a [VALUE] (the cmake_policy() at line 4 may fail the configure: SET to OLD of a policy before CMP0066, which CMake 4 refuses) not literal"}},
		"guarded NEW before CMP0066":           {setX, h + "set(X a)\nif(POLICY CMP0048)\n  cmake_policy(SET CMP0048 NEW)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"guarded OLD of CMP0066":               {setX, h + "set(X a)\nif(POLICY CMP0066)\n  cmake_policy(SET CMP0066 OLD)\nendif()\n", []string{"c:2=a [VALUE]"}},
		"policy GET":                           {setX, h + "cmake_policy(GET CMP0139 V)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"policy GET without a variable":        {setY, h + "set(X a)\ncmake_policy(GET CMP0139)\nset(Y ${X})\n", []string{"c:2=${X} [VALUE] (the cmake_policy() at line 3 may fail the configure: a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take) not literal"}},
		"call before its definition":           {setX, h + "set(X a)\nfoo()\nfunction(foo)\nendfunction()\n", []string{"c:2=a [VALUE] (the foo() at line 3 may fail the configure: a command CMake does not have) not literal"}},
		"call in a body of a later definition": {setX, h + "function(f)\n  g()\nendfunction()\nset(X a)\nfunction(g)\nendfunction()\n", []string{"c:5=a [VALUE]"}},
		"FORCE fourth":                         {setX, h + "set(X a b FORCE)\n", []string{"c:2=a;b;FORCE [VALUE]"}},
		"set of no value":                      {setX, h + "set(X)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"reference after a set of no value":    {setY, h + "set(X)\nset(Y \"${X}\")\n", []string{"c:3=\"${X}\" [VALUE] (the variable \"X\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"set to the parent":                    {setX, h + "set(X a PARENT_SCOPE)\n", []string{"no value: no call of set for \"X\" in c gives a value of its VALUE argument"}},
		"set to the parent in a block":         {setX, h + "block()\n  set(X a PARENT_SCOPE)\nendblock()\n", []string{"c:3=a [VALUE] (inside block()) not literal"}},
		"reference after a block's set to it":  {setY, h + "set(X b)\nblock()\n  set(X a PARENT_SCOPE)\nendblock()\nset(Y ${X})\n", []string{"c:6=${X} [VALUE] (the variable \"X\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"set of a variable PARENT_SCOPE":       {setY, h + "set(PARENT_SCOPE a)\nset(PARENT_SCOPE)\nset(Y ${PARENT_SCOPE})\n", []string{"c:4=${PARENT_SCOPE} [VALUE] (the variable \"PARENT_SCOPE\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"set to the parent after a set":        {setY, h + "set(X b)\nset(X a PARENT_SCOPE)\nset(Y ${X})\n", []string{"c:2=b [VALUE]"}},
		"unset to the parent":                  {setY, h + "set(X b)\nunset(X PARENT_SCOPE)\nset(Y ${X})\n", []string{"c:2=b [VALUE]"}},
		"CMake's variable to the parent":       {setX, h + "set(CMAKE_CXX_FLAGS -bogus PARENT_SCOPE)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"set to the parent after a switch":     {setX, h + "set(X a)\noption(\"${U}\" h ON)\nset(Y b PARENT_SCOPE)\n", []string{"c:2=a [VALUE] (the set() at line 4 may fail the configure: PARENT_SCOPE, at which CMake warns when the current scope has no parent, after a call that may have set CMAKE_SUPPRESS_DEVELOPER_ERRORS, which turns the warning into an error) not literal"}},
		"unset to the parent after a switch":   {setX, h + "set(X a)\noption(\"${U}\" h ON)\nunset(Y PARENT_SCOPE)\n", []string{"c:2=a [VALUE] (the unset() at line 4 may fail the configure: PARENT_SCOPE, at which CMake warns when the current scope has no parent, after a call that may have set CMAKE_SUPPRESS_DEVELOPER_ERRORS, which turns the warning into an error) not literal"}},
		"environment to the parent":            {setX, h + "set(X a)\nset(ENV{CC} /bogus PARENT_SCOPE)\nproject(p C)\nset(X b)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of ENV{CC}, a variable CMake reads, which the model does not follow) not literal", "c:5=b [VALUE] (the set() at line 3 may fail the configure: a write of ENV{CC}, a variable CMake reads, which the model does not follow) not literal"}},
		"environment of PARENT_SCOPE":          {setX, h + "set(X a)\nset(ENV{CC} PARENT_SCOPE)\nproject(p C)\nset(X b)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a write of ENV{CC}, a variable CMake reads, which the model does not follow) not literal", "c:5=b [VALUE] (the set() at line 3 may fail the configure: a write of ENV{CC}, a variable CMake reads, which the model does not follow) not literal"}},
		"environment unset to the parent":      {setY, h + "set(X a)\nunset(ENV{Q} PARENT_SCOPE)\nset(Y ${X})\n", []string{"c:2=${X} [VALUE] (the unset() at line 3 may fail the configure: a write of ENV{Q}, a variable CMake reads, which the model does not follow) not literal"}},
		"environment set to the parent":        {setY, h + "set(X a)\nset(ENV{Q} a PARENT_SCOPE)\nset(Y b)\n", []string{"c:4=b [VALUE] (the set() at line 3 may fail the configure: a write of ENV{Q}, a variable CMake reads, which the model does not follow) not literal"}},
		"cache entry by name":                  {setX, h + "set(X a)\nset(CACHE{Z} a)\nset(Y b)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"cache entry by name to the parent":    {setX, h + "set(X a)\nset(CACHE{Z} a PARENT_SCOPE)\nset(Y b)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"cache entry by name with VALUE":       {setX, h + "set(X a)\nset(CACHE{Z} VALUE a)\nset(Y b)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"compiler by name with VALUE":          {setX, h + "set(X a)\nset(CACHE{CMAKE_C_COMPILER} VALUE /bogus)\nproject(p C)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"cache entry's own set to the parent":  {`{"command": "set", "name": "CACHE{Z}"}`, h + "set(CACHE{Z} a PARENT_SCOPE)\n", []string{"c:2=a [VALUE] (the set() at line 2 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"unset of nothing":                     {setX, h + "set(X a)\nunset()\n", []string{"c:2=a [VALUE] (the unset() at line 3 may fail the configure: a form other than a name with CACHE or PARENT_SCOPE, which CMake refuses) not literal"}},
		"cache entry unset by name":            {setX, h + "set(X a)\nunset(CACHE{Z})\nset(Y b)\n", []string{"c:2=a [VALUE] (the unset() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"cache entry unset by name to parent":  {setX, h + "set(X a)\nunset(CACHE{Z} PARENT_SCOPE)\nset(Y b)\n", []string{"c:2=a [VALUE] (the unset() at line 3 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"cache entry by a variable's name":     {setX, h + "set(X a)\nset(N CACHE{Z})\nset(${N} a)\n", []string{"c:2=a [VALUE] (the set() at line 4 may fail the configure: a name starting CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"unknown name":                         {setX, h + "set(X a)\nset(${U} a b c)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=a b c [VALUE] (an argument errata cannot read, which may stand for any number of arguments) not literal", "c:4=b [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"unknown name starting CACHE{":         {setX, h + "set(X a)\nset(CA${U} a b c)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=a b c [VALUE] (an argument errata cannot read, which may stand for any number of arguments) not literal", "c:4=b [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"quoted unknown name":                  {setX, h + "set(X a)\nset(\"${U}\" VALUE a PARENT_SCOPE)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=VALUE a [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal", "c:4=b [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"unknown name of another start":        {setX, h + "set(X a)\nset(CB${U} a b c)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=a b c [VALUE] (an argument errata cannot read, which may stand for any number of arguments) not literal", "c:4=b [VALUE]"}},
		"unknown name longer than CACHE{":      {setX, h + "set(X a)\nset(CACHE{Z${U} a b c)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=a b c [VALUE] (an argument errata cannot read, which may stand for any number of arguments) not literal", "c:4=b [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"bracket name starting CACHE{":         {setX, h + "set(X a)\nset([[CACHE{$<0:x>}]] a b c)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:3=a b c [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal", "c:4=b [VALUE] (after the set() at line 3, a name errata cannot read that may start CACHE{, which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's) not literal"}},
		"literal name of CACHE{'s start":       {setX, h + "set(CA a)\nset(X ${CA})\n", []string{"c:2=a [VALUE]"}},
		"names CMake reads as a variable's":    {setX, h + "set(X a)\nset(cache{Z} a)\nset(Env{Q} b)\nset(X b)\n", []string{"c:2=a [VALUE]", "c:5=b [VALUE]"}},
		"CACHE last after an unknown":          {setX, h + "set(X a)\nset(Y ${V} CACHE a b CACHE)\n", []string{"c:2=a [VALUE] (the set() at line 3 may fail the configure: CACHE without a type and a docstring, or FORCE without CACHE, which CMake refuses) not literal"}},
		"forced cache after a write":           {setX, h + "set(X 1)\nset(X a CACHE STRING doc FORCE)\n", []string{"c:2=1 [VALUE]", "c:3=a [VALUE]"}},
		"three literal after an unknown":       {setX, h + "set(Y ${U} a b c)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"two literal after an unknown":         {setX, h + "set(Y ${U} a b)\nset(X a)\n", []string{"c:3=a [VALUE]"}},
		"unset of CACHE":                       {setX, h + "set(X a)\nunset(Y CACHE)\n", []string{"c:2=a [VALUE]"}},
		"unset of a literal name":              {setX, h + "set(V 1)\nunset(Y)\nset(X ${V})\n", []string{"c:2=1 [VALUE]"}},
		"option of three":                      {setX, h + "set(X a)\noption(O h ON)\n", []string{"c:2=a [VALUE]"}},
		"option of two":                        {optionHelp, h + "option(O h)\n", []string{"c:2=h [HELP]"}},
		"minimum of nothing":                   {setX, h + "set(X a)\ncmake_minimum_required()\n", []string{"c:2=a [VALUE] (the cmake_minimum_required() at line 3 may fail the configure: a form other than VERSION and one version, which the model does not take) not literal"}},
		"minimum range of one version":         {setX, "cmake_minimum_required(VERSION 3.20...3.20)\nset(X a)\n", []string{"c:2=a [VALUE]"}},
		"minimum of four numbers":              {setX, "cmake_minimum_required(VERSION 3.20.1.2)\nset(X a)\n", []string{"c:2=a [VALUE]"}},
		"minimum VERSION last":                 {minimum, "cmake_minimum_required(VERSION)\n", []string{"no value: no call of cmake_minimum_required in c gives a value of its VERSION argument"}},
		"block PROPAGATE alone":                {setX, h + "block(PROPAGATE Y)\ncmake_minimum_required(VERSION 3.20)\nendblock()\nset(X a)\n", []string{"c:5=a [VALUE]"}},
		"foreach of no items":                  {setX, h + "set(X a)\nforeach(i)\nendforeach()\n", []string{"c:2=a [VALUE]"}},
		"RANGE of three numbers":               {setX, h + "set(X a)\nforeach(i RANGE 0 10 2)\nendforeach()\n", []string{"c:2=a [VALUE]"}},
		"break in a loop":                      {setX, h + "set(X a)\nforeach(i a)\n  break()\nendforeach()\n", []string{"c:2=a [VALUE]"}},
		"break in an if in a loop":             {setX, h + "set(X a)\nforeach(i a)\n  if(1)\n    break()\n  endif()\nendforeach()\n", []string{"c:2=a [VALUE]"}},
		"loop variable":                        {setX, h + "set(V 1)\nforeach(V a)\nendforeach()\nset(X ${V})\n", []string{"c:5=${V} [VALUE] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"name with a slash":                    {setX, h + "set(A/B 1)\nset(X ${A/B})\n", []string{"c:2=1 [VALUE]"}},
		"project VERSION last":                 {version, h + "project(p VERSION)\n", []string{"no value: no call of project in c gives a value of its VERSION argument"}},
		"project VERSION before a keyword":     {version, h + "project(p VERSION LANGUAGES C)\n", []string{"no value: no call of project in c gives a value of its VERSION argument"}},
		"project of no language":               {setX, h + "set(X a)\nproject(p LANGUAGES)\n", []string{"c:2=a [VALUE]"}},
		"project version, then no language":    {version, h + "project(p VERSION 1 LANGUAGES)\n", []string{"c:2=1.0.0 [VERSION]"}},
		"project of no language, then version": {version, h + "project(p LANGUAGES VERSION 1)\n", []string{"c:2=1.0.0 [VERSION]"}},
		"no language after a foreign write":    {setX, h + "set(__COMPILER_GNU 1)\nset(X a)\nproject(p LANGUAGES)\n", []string{"c:3=a [VALUE]"}},
		"project version of nine digits":       {version, h + "project(p VERSION 123456789)\n", []string{"c:2=123456789.0.0 [VERSION]"}},
		"find_package version":                 {findVersion, h + "find_package(Foo 1.2)\n", []string{"c:2=1.2 [VERSION]"}},
		"find_package after a declaration":     {findName, h + fc + "FetchContent_Declare(foo GIT_TAG a)\nfind_package(foo)\n", []string{"c:4=foo [NAME]"}},
		"GIT_TAG twice":                        {gitTag, h + fc + "FetchContent_Declare(x GIT_TAG a GIT_TAG b)\n", []string{"c:3=a [GIT_TAG] (GIT_TAG given twice) not literal", "c:3=b [GIT_TAG] (GIT_TAG given twice) not literal"}},
		"second declaration":                   {gitTag, h + fc + "FetchContent_Declare(a GIT_REPOSITORY x)\nFetchContent_Declare(b GIT_TAG t)\n", []string{"c:4=t [GIT_TAG]"}},
		"GIT_REPOSITORY last":                  {setX, h + "set(X a)\n" + fc + "FetchContent_Declare(d GIT_REPOSITORY)\n", []string{"c:2=a [VALUE]"}},
		"SVN_REPOSITORY last":                  {setX, h + "set(X a)\n" + fc + "FetchContent_Declare(d SVN_REPOSITORY)\n", []string{"c:2=a [VALUE]"}},
	})
}
