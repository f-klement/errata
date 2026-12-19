package cmake

import "strings"

// cmakeCommands are the commands CMake 3.31.6 and 4.5.1 both have, as
// cmake --help-command-list prints them, without those refusedCommands
// names. A call of a command that is neither here nor one the file
// defines nor a FetchContent function after include(FetchContent) fails
// the configure: "Unknown CMake command".
var cmakeCommands = map[string]bool{}

func init() {
	for _, c := range strings.Fields(cmakeCommandList) {
		cmakeCommands[c] = true
	}
}

const cmakeCommandList = `
add_compile_definitions add_compile_options add_custom_command add_custom_target add_definitions
add_dependencies add_executable add_library add_link_options add_subdirectory add_test
aux_source_directory block break build_command cmake_file_api cmake_host_system_information
cmake_language cmake_minimum_required cmake_parse_arguments cmake_path cmake_pkg_config
cmake_policy configure_file continue create_test_sourcelist define_property else elseif
enable_language enable_testing endblock endforeach endfunction endif endmacro endwhile
exec_program execute_process export file find_file find_library find_package find_path
find_program fltk_wrap_ui foreach function get_cmake_property get_directory_property
get_filename_component get_property get_source_file_property get_target_property get_test_property
if include include_directories include_external_msproject include_guard include_regular_expression
install install_files install_programs install_targets link_directories link_libraries list
load_cache macro make_directory mark_as_advanced math message option project qt_wrap_cpp
qt_wrap_ui remove remove_definitions return separate_arguments set set_directory_properties
set_property set_source_files_properties set_target_properties set_tests_properties site_name
source_group string subdirs target_compile_definitions target_compile_features
target_compile_options target_include_directories target_link_directories target_link_libraries
target_link_options target_precompile_headers target_sources try_compile try_run unset
variable_watch while write_file
`

// refusedCommands are the commands --help-command-list prints that a
// plain configure of a file with a minimum of 3.5 or later refuses, each
// with why, as measured on CMake 3.31.6 and 4.5.1.
var refusedCommands = map[string]string{
	"build_name":                   "disallowed by policy CMP0036, which every minimum of 3.5 or later sets NEW",
	"export_library_dependencies":  "disallowed by policy CMP0033, which every minimum of 3.5 or later sets NEW",
	"load_command":                 "disallowed by policy CMP0031, which every minimum of 3.5 or later sets NEW",
	"output_required_files":        "disallowed by policy CMP0032, which every minimum of 3.5 or later sets NEW",
	"subdir_depends":               "disallowed by policy CMP0029, which every minimum of 3.5 or later sets NEW",
	"use_mangled_mesa":             "disallowed by policy CMP0030, which every minimum of 3.5 or later sets NEW",
	"utility_source":               "disallowed by policy CMP0034, which every minimum of 3.5 or later sets NEW",
	"variable_requires":            "disallowed by policy CMP0035, which every minimum of 3.5 or later sets NEW",
	"add_custom_rule":              "a command CMake 4.5.1 has and 3.31.6 does not",
	"cmake_diagnostic":             "a command CMake 4.5.1 has and 3.31.6 does not",
	"cmake_instrumentation":        "a command CMake 4.5.1 has and 3.31.6 does not",
	"discover_tests":               "a command CMake 4.5.1 has and 3.31.6 does not",
	"ctest_build":                  "a command of ctest's scripts, which cmake does not have",
	"ctest_configure":              "a command of ctest's scripts, which cmake does not have",
	"ctest_coverage":               "a command of ctest's scripts, which cmake does not have",
	"ctest_empty_binary_directory": "a command of ctest's scripts, which cmake does not have",
	"ctest_memcheck":               "a command of ctest's scripts, which cmake does not have",
	"ctest_read_custom_files":      "a command of ctest's scripts, which cmake does not have",
	"ctest_run_script":             "a command of ctest's scripts, which cmake does not have",
	"ctest_sleep":                  "a command of ctest's scripts, which cmake does not have",
	"ctest_start":                  "a command of ctest's scripts, which cmake does not have",
	"ctest_submit":                 "a command of ctest's scripts, which cmake does not have",
	"ctest_test":                   "a command of ctest's scripts, which cmake does not have",
	"ctest_update":                 "a command of ctest's scripts, which cmake does not have",
	"ctest_upload":                 "a command of ctest's scripts, which cmake does not have",
}

// fetchContentFunctions are the functions include(FetchContent) defines
// that a file calls, in CMake 3.31.6 and 4.5.1 alike. Only
// FetchContent_Declare is in the model; a call of another one ends the
// reading.
var fetchContentFunctions = map[string]bool{
	"fetchcontent_declare": true, "fetchcontent_makeavailable": true, "fetchcontent_populate": true,
	"fetchcontent_getproperties": true, "fetchcontent_setpopulated": true,
}

// measuredLanguages are the languages a project() or enable_language()
// of the model may name: testdata/variables.txt records the variables
// each sets on CMake 3.31.6 and 4.5.1, and TestPresetVariables holds
// presetVariable to them. NONE enables none.
var measuredLanguages = map[string]bool{
	"C": true, "CXX": true, "Fortran": true, "OBJC": true, "OBJCXX": true, "ASM": true, "ASM_NASM": true, "ASM-ATT": true,
}

// cmakeLanguages are the languages CMake 3.31.6 and 4.5.1 both have a
// CMakeDetermine<lang>Compiler.cmake for. One that is not measured ends
// the reading, since no pod has its toolchain to record what it sets;
// one that is not here fails the configure on one release or both.
var cmakeLanguages = map[string]bool{
	"ASM-ATT": true, "ASM": true, "ASM_MARMASM": true, "ASM_MASM": true, "ASM_NASM": true, "C": true,
	"CSharp": true, "CUDA": true, "CXX": true, "Fortran": true, "HIP": true, "ISPC": true, "Java": true,
	"OBJC": true, "OBJCXX": true, "RC": true, "Swift": true,
}

// blockOpeners are the commands that open a block, each with the command
// that closes it.
var blockOpeners = map[string]string{
	"if": "endif", "foreach": "endforeach", "while": "endwhile",
	"function": "endfunction", "macro": "endmacro", "block": "endblock",
}

// blockClosers are the commands that close a block.
var blockClosers = map[string]bool{"endif": true, "endforeach": true, "endwhile": true, "endfunction": true, "endmacro": true, "endblock": true}

// presetVariable reports whether CMake itself may have set the variable
// name before a call of the file, at its start or in a project() or
// enable_language() of measured languages: a name starting with _, CMAKE_, PROJECT_ or Project_
// (the implicit project() of a top level file without one), or one of
// presetVariables. testdata/variables.txt records what CMake 3.31.6 and
// 4.5.1 set, and TestPresetVariables holds this to it.
func presetVariable(name string) bool {
	for _, p := range []string{"_", "CMAKE_", "PROJECT_", "Project_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return presetVariables[name]
}

// presetVariables are the variables testdata/variables.txt records CMake
// setting that no prefix of presetVariable covers.
var presetVariables = map[string]bool{
	"UNIX": true, "LINUX": true, "COMPILER_BASENAME": true, "MSVC_C_ARCHITECTURE_ID": true,
	"MSVC_CXX_ARCHITECTURE_ID": true, "MSVC_Fortran_ARCHITECTURE_ID": true, "MSVC_OBJC_ARCHITECTURE_ID": true,
	"MSVC_OBJCXX_ARCHITECTURE_ID": true, "RUN_CONFIGURE": true, "d": true, "extension": true, "l": true,
	"lang": true, "m": true, "type": true, "val": true, "var": true,
}
