package cmake

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// handLists is a CMakeLists.txt that prints what a configure preset set,
// for the hand-written presets files. It declares V2 a PATH and V3 a
// FILEPATH, as a project may declare any variable in a line the kind does
// not read.
const handLists = `cmake_minimum_required(VERSION 3.20)
project(p NONE)
message(STATUS "ERRATA generator=${CMAKE_GENERATOR}")
message(STATUS "ERRATA toolchainFile=${CMAKE_TOOLCHAIN_FILE}")
message(STATUS "ERRATA installDir=${CMAKE_INSTALL_PREFIX}")
message(STATUS "ERRATA cacheVariables.CMAKE_INSTALL_PREFIX=${CMAKE_INSTALL_PREFIX}")
message(STATUS "ERRATA cacheVariables.CMAKE_TOOLCHAIN_FILE=${CMAKE_TOOLCHAIN_FILE}")
set(V2 "" CACHE PATH "")
set(V3 "" CACHE FILEPATH "")
foreach(v V0 V1 V2 V3)
  if(DEFINED CACHE{${v}})
    message(STATUS "ERRATA cacheVariables.${v}=$CACHE{${v}}")
  endif()
endforeach()
if(DEFINED ENV{E0})
  message(STATUS "ERRATA environment.E0=$ENV{E0}")
endif()
`

// handPresets is a hand-written case: the project's presets file, the
// user's or "", the preset to configure and the fields to compare.
type handPresets struct {
	project, user string
	preset        string
	fields        []string
}

// pv is a presets file of version v whose configure presets are body.
func pv(v, body string) string { return `{"version": ` + v + `, "configurePresets": [` + body + `]}` }

// handPresetCases are the presets files the review of #83 wrote by hand:
// hidden and disabled presets, fields of each version, files CMake refuses
// as a whole, and inheritance across the user's and the project's files.
var handPresetCases = map[string]handPresets{
	"hidden":                    {pv("6", `{"name": "h", "hidden": true, "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "h", []string{"cacheVariables.V0", "generator"}},
	"condition_false":           {pv("6", `{"name": "c", "generator": "Ninja", "condition": {"type": "equals", "lhs": "a", "rhs": "b"}, "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"condition_inherited":       {pv("6", `{"name": "b", "hidden": true, "condition": {"type": "equals", "lhs": "a", "rhs": "b"}, "cacheVariables": {"V0": "a"}}, {"name": "c", "generator": "Ninja", "inherits": "b"}`), "", "c", []string{"cacheVariables.V0"}},
	"condition_child_true":      {pv("6", `{"name": "b", "hidden": true, "condition": {"type": "equals", "lhs": "a", "rhs": "b"}, "cacheVariables": {"V0": "a"}}, {"name": "c", "generator": "Ninja", "inherits": "b", "condition": true}`), "", "c", []string{"cacheVariables.V0"}},
	"v2_installDir":             {pv("2", `{"name": "c", "generator": "Ninja", "binaryDir": "b", "installDir": "/opt/x", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"installDir", "cacheVariables.V0"}},
	"v2_toolchain":              {pv("2", `{"name": "c", "generator": "Ninja", "binaryDir": "b", "toolchainFile": "/t.cmake"}`), "", "c", []string{"toolchainFile"}},
	"v2_no_generator":           {pv("2", `{"name": "c", "binaryDir": "b", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"v2_no_binarydir":           {pv("2", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"no_version":                {`{"configurePresets": [{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}]}`, "", "c", []string{"cacheVariables.V0"}},
	"version_99":                {pv("99", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"unknown_key":               {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariabels": {}, "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"unknown_top":               {`{"version": 6, "bogus": 1, "configurePresets": [{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}]}`, "", "c", []string{"cacheVariables.V0"}},
	"min_required_99":           {`{"version": 6, "cmakeMinimumRequired": {"major": 99}, "configurePresets": [{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}]}`, "", "c", []string{"cacheVariables.V0"}},
	"filepath_rel":              {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "FILEPATH", "value": "rel/x"}, "V1": {"type": "PATH", "value": "rel"}}}`), "", "c", []string{"cacheVariables.V0", "cacheVariables.V1"}},
	"bool_on":                   {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "BOOL", "value": "ON"}, "V1": {"value": "x"}}}`), "", "c", []string{"cacheVariables.V0", "cacheVariables.V1"}},
	"cache_obj_extra":           {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "STRING", "value": "a", "extra": 1}}}`), "", "c", []string{"cacheVariables.V0"}},
	"bool_v1":                   {pv("1", `{"name": "c", "generator": "Ninja", "binaryDir": "b", "cacheVariables": {"V0": true}}`), "", "c", []string{"cacheVariables.V0"}},
	"cache_number":              {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": 1}}`), "", "c", []string{"cacheVariables.V0"}},
	"include_v3":                {`{"version": 3, "include": ["other.json"], "configurePresets": [{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": "a"}}]}`, "", "c", []string{"cacheVariables.V0"}},
	"comment_v4":                {pv("4", `{"name": "c", "$comment": "x", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"comment_v5":                {pv("5", `{"name": "c", "$comment": "x", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "c", []string{"cacheVariables.V0"}},
	"project_inherits_user":     {pv("6", `{"name": "c", "generator": "Ninja", "inherits": "u"}`), pv("6", `{"name": "u", "hidden": true, "cacheVariables": {"V0": "a"}}`), "c", []string{"cacheVariables.V0"}},
	"user_inherits_project":     {pv("6", `{"name": "c", "hidden": true, "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), pv("6", `{"name": "u", "inherits": "c", "cacheVariables": {"V1": "b"}}`), "u", []string{"cacheVariables.V0", "cacheVariables.V1"}},
	"user_older_version":        {pv("6", `{"name": "c", "hidden": true, "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), pv("3", `{"name": "u", "inherits": "c"}`), "u", []string{"cacheVariables.V0"}},
	"diamond_order":             {pv("6", `{"name": "d", "hidden": true, "cacheVariables": {"V0": "d"}}, {"name": "b", "hidden": true, "inherits": "d"}, {"name": "c2", "hidden": true, "cacheVariables": {"V0": "c"}}, {"name": "x", "generator": "Ninja", "inherits": ["b", "c2"]}`), "", "x", []string{"cacheVariables.V0"}},
	"env_null_parent":           {pv("6", `{"name": "b", "hidden": true, "environment": {"E0": "p"}}, {"name": "x", "generator": "Ninja", "inherits": "b", "environment": {"E0": null}}`), "", "x", []string{"environment.E0"}},
	"env_ref_other":             {pv("6", `{"name": "x", "generator": "Ninja", "environment": {"E0": "a"}, "cacheVariables": {"V0": "$env{E0}"}}`), "", "x", []string{"cacheVariables.V0"}},
	"escaped_dollar":            {pv("6", `{"name": "x", "generator": "Ninja", "cacheVariables": {"V0": "${presetName}"}}`), "", "x", []string{"cacheVariables.V0"}},
	"generator_v3_missing":      {pv("3", `{"name": "x", "cacheVariables": {"V0": "a"}}`), "", "x", []string{"generator", "cacheVariables.V0"}},
	"arch_strategy_only":        {pv("6", `{"name": "x", "generator": "Ninja", "architecture": {"strategy": "external"}, "cacheVariables": {"V0": "a"}}`), "", "x", []string{"architecture", "cacheVariables.V0"}},
	"inherits_dup":              {pv("6", `{"name": "b", "hidden": true, "cacheVariables": {"V0": "a"}}, {"name": "x", "generator": "Ninja", "inherits": ["b", "b"]}`), "", "x", []string{"cacheVariables.V0"}},
	"inherits_empty_arr":        {pv("6", `{"name": "x", "generator": "Ninja", "inherits": [], "cacheVariables": {"V0": "a"}}`), "", "x", []string{"cacheVariables.V0"}},
	"cyclic_unused":             {pv("6", `{"name": "a1", "inherits": "a2"}, {"name": "a2", "inherits": "a1"}, {"name": "x", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "x", []string{"cacheVariables.V0"}},
	"undefined_parent_unused":   {pv("6", `{"name": "a1", "inherits": "nope"}, {"name": "x", "generator": "Ninja", "cacheVariables": {"V0": "a"}}`), "", "x", []string{"cacheVariables.V0"}},
	"build_preset_bad":          {`{"version": 6, "configurePresets": [{"name": "x", "generator": "Ninja", "cacheVariables": {"V0": "a"}}], "buildPresets": [{"name": "b", "configurePreset": "nope"}]}`, "", "x", []string{"cacheVariables.V0"}},
	"installdir_rel":            {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "rel/inst"}`), "", "c", []string{"installDir"}},
	"installdir_dotdot":         {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/x/../y"}`), "", "c", []string{"installDir"}},
	"installdir_slash":          {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt//x/"}`), "", "c", []string{"installDir"}},
	"installdir_abs":            {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/x"}`), "", "c", []string{"installDir"}},
	"prefix_untyped_rel":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "rel/p"}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_untyped_dotdot":     {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/x/../y"}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_untyped_abs":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/p"}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_typed_rel":          {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "rel/p"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_under_installdir":   {pv("6", `{"name": "b", "hidden": true, "installDir": "/opt/a"}, {"name": "c", "generator": "Ninja", "inherits": "b", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/b"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX", "installDir"}},
	"cache_type_bool_true":      {pv("6", `{"name": "x", "generator": "Ninja", "cacheVariables": {"V0": {"type": "STRING", "value": true}}}`), "", "x", []string{"cacheVariables.V0"}},
	"prefix_path_trailing":      {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/x/"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_path_dslash":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt//x"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_path_bslash":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/a\\b"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_path_tilde":         {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "~/x"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_untyped_list":       {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/a;rel"}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_untyped_list_abs":   {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/a;/opt/b"}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"prefix_type_empty":         {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "", "value": "rel/p"}}}`), "", "c", []string{"cacheVariables.CMAKE_INSTALL_PREFIX"}},
	"v0_filepath_bslash":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "FILEPATH", "value": "rel\\v"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"v0_path_tilde":             {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "PATH", "value": "~"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"v0_path_empty_element":     {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "PATH", "value": "/opt/a;;/opt/b"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"v0_path_rel_list":          {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "PATH", "value": "rel;/opt/b"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"v0_path_root":              {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "PATH", "value": "/"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"v2_untyped_on":             {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "ON"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v3_untyped_release":        {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V3": "Release"}}`), "", "c", []string{"cacheVariables.V3"}},
	"v2_untyped_list":           {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "a;/opt/b/"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_trailing":       {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "/opt/x/"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_f":              {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "F"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_notfound_lower": {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "notfound"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_notfound_list":  {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "notfound;/opt/a"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_object_true":            {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": {"value": true}}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_off":            {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "OFF"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_off_words":      {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "off;0;n;No;FALSE;ignore"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_notfound":       {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "NOTFOUND;V2-NOTFOUND;/opt/a"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_empty":          {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": ""}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_object_false":           {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": {"value": false}}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_bool_true":              {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": true}}`), "", "c", []string{"cacheVariables.V2"}},
	"v3_string_release":         {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V3": {"type": "STRING", "value": "Release"}}}`), "", "c", []string{"cacheVariables.V3"}},
	"v2_uninitialized_rel":      {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": {"type": "UNINITIALIZED", "value": "rel/p"}}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_abs_list":       {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "/opt/a;/opt/b"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_brackets":       {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "/opt/[a;/b]"}}`), "", "c", []string{"cacheVariables.V2"}},
	"v2_untyped_empty_element":  {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V2": "/opt/a;;/opt/b"}}`), "", "c", []string{"cacheVariables.V2"}},
	"installdir_bslash":         {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/a\\b"}`), "", "c", []string{"installDir"}},
	"installdir_list_tilde":     {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/a;~/x"}`), "", "c", []string{"installDir"}},
	"installdir_list_empty":     {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/a;;/opt/b"}`), "", "c", []string{"installDir"}},
	"installdir_list_abs":       {pv("6", `{"name": "c", "generator": "Ninja", "installDir": "/opt/a;/opt/b"}`), "", "c", []string{"installDir"}},
	"cache_type_number":         {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": 5, "value": "x"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"cache_type_null":           {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": null, "value": "x"}}}`), "", "c", []string{"cacheVariables.V0"}},
	"cache_value_null_typed":    {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"type": "STRING", "value": null}}}`), "", "c", []string{"cacheVariables.V0"}},
	"cache_value_null":          {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": {"value": null}}}`), "", "c", []string{"cacheVariables.V0"}},
	"cache_null":                {pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"V0": null}}`), "", "c", []string{"cacheVariables.V0"}},
}

// TestPresetsOracleHandCases holds the plugin to each cmake
// ERRATA_PRESETS_ORACLE names over handPresetCases: where cmake --preset
// refuses, the plugin gives no value for any field, and where it
// configures, each literal value is the one CMake printed. Before the
// fixes of #83's review it failed on the hidden and the disabled presets
// and on every file CMake refuses as a whole.
func TestPresetsOracleHandCases(t *testing.T) {
	holdHandCases(t, handPresetCases, handLists)
}

// handToolLists is a CMakeLists.txt that enables C, so CMake's modules
// find the compiler and the binary tools, and passes V5 to find_program
// under CMP0125 NEW, then prints the cache values.
const handToolLists = `cmake_minimum_required(VERSION 3.21)
project(p C)
find_program(V5 errata-none)
foreach(v CMAKE_C_COMPILER CMAKE_LINKER CMAKE_MT CMAKE_AR CMAKE_RANLIB CMAKE_EXECUTABLE_FORMAT V5)
  if(DEFINED CACHE{${v}})
    message(STATUS "ERRATA cacheVariables.${v}=$CACHE{${v}}")
  endif()
endforeach()
`

// tv is a preset that sets the cache variable name to value.
func tv(name, value string) handPresets {
	return handPresets{pv("6", `{"name": "c", "generator": "Ninja", "cacheVariables": {"`+name+`": `+value+`}}`), "", "c", []string{"cacheVariables." + name}}
}

// handToolCases are the cache variables of fix round 4 of #83 that CMake's
// modules or a find_program rewrite whatever their type, and the values
// of them that stay as written.
var handToolCases = map[string]handPresets{
	"cc_string_gcc":       tv("CMAKE_C_COMPILER", `{"type": "STRING", "value": "gcc"}`),
	"cc_filepath_unclean": tv("CMAKE_C_COMPILER", `{"type": "FILEPATH", "value": "/usr/bin/../bin/gcc"}`),
	"cc_string_list":      tv("CMAKE_C_COMPILER", `{"type": "STRING", "value": "/usr/bin/gcc;-m64"}`),
	"cc_string_abs":       tv("CMAKE_C_COMPILER", `{"type": "STRING", "value": "/usr/bin/gcc"}`),
	"linker_filepath_ld":  tv("CMAKE_LINKER", `{"type": "FILEPATH", "value": "ld"}`),
	"linker_string_abs":   tv("CMAKE_LINKER", `{"type": "STRING", "value": "/usr/bin/ld"}`),
	"mt_string_ld":        tv("CMAKE_MT", `{"type": "STRING", "value": "ld"}`),
	"ar_string_bare":      tv("CMAKE_AR", `{"type": "STRING", "value": "ar"}`),
	"ar_filepath_unclean": tv("CMAKE_AR", `{"type": "FILEPATH", "value": "/usr/bin/../bin/ar"}`),
	"ranlib_string_off":   tv("CMAKE_RANLIB", `{"type": "STRING", "value": "OFF"}`),
	"ranlib_string_bare":  tv("CMAKE_RANLIB", `{"type": "STRING", "value": "ranlib"}`),
	"exefmt_string_empty": tv("CMAKE_EXECUTABLE_FORMAT", `{"type": "STRING", "value": ""}`),
	"v5_string_unclean":   tv("V5", `{"type": "STRING", "value": "/usr/./bin/sh"}`),
	"v5_string_bare":      tv("V5", `{"type": "STRING", "value": "tool"}`),
}

// TestPresetsOracleToolCases holds the plugin to each cmake
// ERRATA_PRESETS_ORACLE names over handToolCases, in a project that
// enables C. Before fix round 4 of #83 it failed on the compiler, linker,
// manifest tool, ranlib, executable format and unclean path rows.
func TestPresetsOracleToolCases(t *testing.T) {
	holdHandCases(t, handToolCases, handToolLists)
}

// holdHandCases holds the plugin to each cmake ERRATA_PRESETS_ORACLE
// names over cases, configured with lists as CMakeLists.txt.
func holdHandCases(t *testing.T, cases map[string]handPresets, lists string) {
	t.Helper()
	tools := os.Getenv("ERRATA_PRESETS_ORACLE")
	if tools == "" {
		t.Skip("ERRATA_PRESETS_ORACLE names no cmake")
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, name := range names {
		c := cases[name]
		files := []wire.File{accepttest.File("CMakePresets.json", c.project)}
		if c.user != "" {
			files = append(files, accepttest.File("CMakeUserPresets.json", c.user))
		}
		for _, tool := range strings.Split(tools, ",") {
			got, refused := configureFiles(t, tool, c.preset, lists, map[string]string{"CMakePresets.json": c.project, "CMakeUserPresets.json": c.user})
			for _, field := range c.fields {
				ours := strings.Join(presetCells(t, c.preset, field, files...), " | ")
				gives := !strings.HasPrefix(ours, "error: ") && !strings.HasPrefix(ours, "no value: ")
				switch {
				case refused != "" && gives:
					t.Errorf("%s %s: %s refuses (%s) and errata gives %s", name, field, tool, firstLine(refused), ours)
				case refused == "" && gives && !strings.HasSuffix(ours, "not literal") && !strings.HasSuffix(ours, "="+got[field]+" ["+field+"]"):
					t.Errorf("%s %s: errata %s, %s %q", name, field, ours, tool, got[field])
				}
			}
		}
	}
}

// configureFiles runs cmake --preset name in a directory of files, each
// path's text, an empty one left out, beside lists as CMakeLists.txt, and
// is what the configure printed by field, or why it failed.
func configureFiles(t *testing.T, tool, name, lists string, files map[string]string) (map[string]string, string) {
	t.Helper()
	dir := t.TempDir()
	files["CMakeLists.txt"] = lists
	for f, data := range files {
		if data == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), tool, "--preset", name, "-B", filepath.Join(dir, "out"))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, string(out)
	}
	got := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(l, "-- ERRATA "); ok {
			k, v, _ := strings.Cut(rest, "=")
			got[k] = v
		}
	}
	return got, ""
}
