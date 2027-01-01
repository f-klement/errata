// The xcconfig kind's oracle: Swift Build's own xcconfig parser, macro table
// and evaluation scope (SWBMacro), run over each case of the corpora it is
// given: cases.txtar, written by hand, and generated.txtar, which gen.go
// writes. Its arguments are a work directory, the label of the Swift Build
// it runs, and the corpora.
// oracle.sh builds it as a target of a swift-build checkout, which is why it
// may use SWBMacro's package-level names. The include resolution below is
// SWBCore's MacroConfigFileLoader delegate, copied, since SWBCore needs
// llbuild and the whole build service: the includer's directory, then the
// directories of the files that include it, with ".xcconfig" tried after a
// name that has no extension, and a cycle skipped with a warning. The
// project's source root, the loader's last search path, is not given, so an
// include found nowhere else is an error here as at the end of Xcode's walk.
//
// Each case's @query names the root file, the setting and the condition
// parameters, one "<name> <value>" a line. The answer is the diagnostics of
// the load, whether an assignment of the setting applies under the
// parameters, the string Swift Build evaluates the setting to, and the file
// and line of the assignment that applies.

import Foundation
import SWBMacro
import SWBUtil

final class Box {
    var table: MacroValueAssignmentTable
    init(_ table: MacroValueAssignmentTable) { self.table = table }
}

final class LoadState {
    var diagnostics: [String] = []
    var ancestors: [String] = []
}

func exists(_ p: Path) -> Bool { FileManager.default.fileExists(atPath: p.str) }

func resolved(_ p: Path) -> String { URL(fileURLWithPath: p.str).resolvingSymlinksInPath().path }

final class Delegate: MacroConfigFileParserDelegate {
    let basePath: Path
    let searchPaths: [Path]
    let box: Box
    let state: LoadState
    let namespace: MacroNamespace
    let top: String

    init(basePath: Path, searchPaths: [Path], box: Box, state: LoadState, namespace: MacroNamespace, top: String) {
        self.basePath = basePath
        self.searchPaths = searchPaths
        self.box = box
        self.state = state
        self.namespace = namespace
        self.top = top
    }

    func report(_ level: String, _ parser: MacroConfigFileParser, _ line: Int, _ message: String) {
        state.diagnostics.append("\(level) \(relative(parser.path.str, top)):\(line): \(message)")
    }

    func foundPreprocessorInclusion(_ fileName: String, optional: Bool, parser: MacroConfigFileParser) -> MacroConfigFileParser? {
        var path = Path(fileName)
        if path.str.hasPrefix("<DEVELOPER_DIR>") {
            path = Path(path.str.replacingOccurrences(of: "<DEVELOPER_DIR>", with: "/nonexistent-developer-dir"))
        }
        let all = [basePath] + searchPaths
        if !path.isAbsolute {
            for spath in all {
                if exists(spath.join(path)) {
                    path = spath.join(path)
                    break
                }
                if path.fileExtension.isEmpty {
                    let newPath = Path("\(path.str).xcconfig")
                    if exists(spath.join(newPath)) {
                        path = spath.join(newPath)
                        break
                    }
                }
            }
            if !path.isAbsolute {
                if !optional {
                    report("error", parser, parser.lineNumber, "could not find included file '\(fileName)' in search paths")
                }
                return nil
            }
        } else if !exists(path) && path.fileExtension.isEmpty {
            let newPath = Path("\(path.str).xcconfig")
            if exists(newPath) {
                path = newPath
            }
        }
        let key = resolved(path)
        if state.ancestors.contains(key) {
            report("warning", parser, parser.lineNumber, "skipping the inclusion of '\(path.basename)', which would create a cycle")
            return nil
        }
        if !exists(path) {
            if !optional {
                report("error", parser, parser.lineNumber, "included file '\(fileName)' does not exist")
            }
            return nil
        }
        guard let data = FileManager.default.contents(atPath: path.str) else {
            report("error", parser, parser.lineNumber, "unable to read included file '\(path.str)'")
            return nil
        }
        let included = Box(MacroValueAssignmentTable(namespace: namespace))
        state.ancestors.append(key)
        let delegate = Delegate(basePath: path.dirname, searchPaths: all, box: included, state: state, namespace: namespace, top: top)
        MacroConfigFileParser(byteString: ByteString(data), path: path, delegate: delegate).parse()
        state.ancestors.removeLast()
        box.table.pushContentsOf(included.table)
        return nil
    }

    func endPreprocessorInclusion() {}

    func foundMacroValueAssignment(_ macroName: String, conditions: [(param: String, pattern: String)], value: String, path: Path, pathRef: OrderedSet<Path>.Index, startLine: Int, endLine: Int, startColumn: Int, endColumn: Int, parser: MacroConfigFileParser) {
        let macro = namespace.lookupOrDeclareMacro(UserDefinedMacroDeclaration.self, macroName)
        var set: MacroConditionSet?
        if !conditions.isEmpty {
            set = MacroConditionSet(conditions: conditions.map { MacroCondition(parameter: namespace.declareConditionParameter($0.0), valuePattern: $0.1) })
        }
        let location = InternedMacroValueAssignmentLocation(pathRef: pathRef, startLine: startLine, endLine: endLine, startColumn: startColumn, endColumn: endColumn)
        box.table.push(macro, namespace.parseForMacro(macro, value: value), conditions: set, locationRef: location)
    }

    func handleDiagnostic(_ diagnostic: MacroConfigFileDiagnostic, parser: MacroConfigFileParser) {
        report(diagnostic.level == .error ? "error" : "warning", parser, diagnostic.lineNumber, diagnostic.message)
    }
}

func relative(_ p: String, _ top: String) -> String {
    p.hasPrefix(top + "/") ? String(p.dropFirst(top.count + 1)) : p
}

/// The files of a txtar archive, by name, in order.
func txtar(_ text: String) -> [(String, String)] {
    var out: [(String, String)] = []
    var name: String?
    var body = ""
    for line in text.split(separator: "\n", omittingEmptySubsequences: false) {
        if line.hasPrefix("-- ") && line.hasSuffix(" --") && line.count > 6 {
            if let n = name { out.append((n, body)) }
            name = String(line.dropFirst(3).dropLast(3))
            body = ""
        } else if name != nil {
            body += line + "\n"
        }
    }
    if let n = name { out.append((n, String(body.dropLast()))) }
    return out
}

func answer(dir: String, query: [String: String]) -> [String: Any] {
    let namespace = MacroNamespace()
    let state = LoadState()
    let root = Path(dir + "/" + query["root"]!)
    let box = Box(MacroValueAssignmentTable(namespace: namespace))
    state.ancestors.append(resolved(root))
    let data = FileManager.default.contents(atPath: root.str)!
    let delegate = Delegate(basePath: root.dirname, searchPaths: [], box: box, state: state, namespace: namespace, top: dir)
    MacroConfigFileParser(byteString: ByteString(data), path: root, delegate: delegate).parse()

    var params: [MacroConditionParameter: [String]] = [:]
    for (k, v) in query where k != "root" && k != "setting" {
        params[namespace.declareConditionParameter(k)] = [v]
    }
    var out: [String: Any] = ["diagnostics": state.diagnostics, "assigned": false]
    guard let macro = namespace.lookupMacroDeclaration(query["setting"]!) else { return out }
    var assignment = box.table.lookupMacro(macro)
    while let a = assignment, let c = a.conditions, !c.evaluate(params) {
        assignment = a.next
    }
    guard let a = assignment else { return out }
    let scope = MacroEvaluationScope(table: box.table, conditionParameterValues: params)
    out["assigned"] = true
    out["value"] = scope.evaluateAsString(macro)
    if let l = a.location {
        out["file"] = relative(l.path.str, dir)
        out["line"] = l.startLine
    }
    return out
}

let args = CommandLine.arguments
let work = args[1]
var byCase: [String: [(String, String)]] = [:]
var order: [String] = []
for (name, body) in args[3...].flatMap({ txtar(try! String(contentsOfFile: $0, encoding: .utf8)) }) {
    guard let slash = name.firstIndex(of: "/") else { continue }
    let c = String(name[..<slash])
    if byCase[c] == nil { order.append(c) }
    byCase[c, default: []].append((String(name[name.index(after: slash)...]), body))
}
var cases: [String: Any] = [:]
for c in order {
    let dir = work + "/" + c
    var query: [String: String] = [:]
    for (rel, body) in byCase[c]! {
        if rel == "@query" {
            for line in body.split(separator: "\n") {
                let parts = line.split(separator: " ", maxSplits: 1)
                query[String(parts[0])] = parts.count > 1 ? String(parts[1]) : ""
            }
            continue
        }
        let p = dir + "/" + rel
        try! FileManager.default.createDirectory(atPath: (p as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try! body.replacingOccurrences(of: "<CR>", with: "\r").write(toFile: p, atomically: false, encoding: .utf8)
    }
    cases[c] = answer(dir: dir, query: query)
}
let json = try! JSONSerialization.data(withJSONObject: ["swift_build": args[2], "cases": cases], options: [.prettyPrinted, .sortedKeys])
FileHandle.standardOutput.write(json)
FileHandle.standardOutput.write("\n".data(using: .utf8)!)
