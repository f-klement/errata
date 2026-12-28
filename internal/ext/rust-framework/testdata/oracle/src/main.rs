//! The oracle of the rust-framework plugin's corpora. Each argument after the mode is a file that
//! holds one case as JSON: the files of a tree, the directory the framework runs in, its profile
//! and the keys to read. For each case it builds the tree in a directory of its own, runs the
//! framework's own loader there, and prints one line of JSON: {"entries": [...]} or
//! {"refused": "..."}. A key is split at its dots, and a part that is a number selects an item of a
//! list, as the plugin reads it.
//!
//!   rocket: rocket::Config::figment(), the profile selected. An entry is [key] when the file
//!   Rocket reads sets no such key, else [key, value as JSON]: the value of the file alone, and
//!   the oracle refuses to go on when a value that is not a table is not that of Rocket's whole
//!   figment, its defaults included.
//!   tauri: tauri_utils::config::parse::read_from for each target. An entry is [target, key] or
//!   [target, key, value as JSON], or [target, "error", message] when read_from fails; and for a
//!   version that is a string, [target, "version-resolved", resolved] with what Tauri's Config
//!   makes of it, or [target, "version-refused"] when it refuses it.
//!   trunk: `trunk config show` in the directory, its output as [["debug", text]].
use rocket::figment::providers::{Env, Format, Toml};
use rocket::figment::{Figment, Profile};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::process::Command;

/// The releases the corpora came from. oracle_test.go holds these to the corpora.
const PIN: &str = "rocket 0.5.4, figment 0.10.19, tauri-utils 2.11.1, trunk 0.22.3";

fn main() {
    let mut args = std::env::args().skip(1);
    let mode = args.next().expect("a mode: rocket, tauri or trunk");
    let base = std::env::temp_dir().join(format!("rust-framework-oracle-{}", std::process::id()));
    // Each case's path is made absolute first, since a framework's case changes directory.
    let cases: Vec<PathBuf> = args.map(|a| std::fs::canonicalize(a).unwrap()).collect();
    for (i, case) in cases.iter().enumerate() {
        let case: Value = serde_json::from_str(&std::fs::read_to_string(case).unwrap()).unwrap();
        let root = base.join(i.to_string());
        let dir = build(&root, &case);
        let line = match mode.as_str() {
            "rocket" => rocket_case(&dir, &case),
            "tauri" => tauri_case(&dir, &case),
            "trunk" => trunk_case(&dir),
            _ => panic!("no mode {mode} ({PIN})"),
        };
        println!("{line}");
        let _ = std::fs::remove_dir_all(&root);
    }
}

/// build writes the case's files under root and returns the directory the framework runs in,
/// made if no file is in it.
fn build(root: &Path, case: &Value) -> PathBuf {
    for (name, text) in case["files"].as_object().unwrap() {
        let p = root.join(name);
        std::fs::create_dir_all(p.parent().unwrap()).unwrap();
        std::fs::write(&p, text.as_str().unwrap()).unwrap();
    }
    let dir = root.join(case["dir"].as_str().unwrap_or(""));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

/// at is the value at key in v, splitting the key at its dots, a number naming an item of a list.
fn at<'a>(v: &'a Value, key: &str) -> Option<&'a Value> {
    key.split('.').try_fold(v, |v, part| match v {
        Value::Object(m) => m.get(part),
        Value::Array(a) => part.parse::<usize>().ok().and_then(|i| a.get(i)),
        _ => None,
    })
}

fn keys(case: &Value) -> Vec<String> {
    case["keys"].as_array().unwrap().iter().map(|k| k.as_str().unwrap().to_owned()).collect()
}

fn rocket_case(dir: &Path, case: &Value) -> Value {
    std::env::set_current_dir(dir).unwrap();
    let profile = case["profile"].as_str().unwrap();
    let whole = rocket::Config::figment().select(profile);
    // The file alone, as Config::figment() reads it, with no defaults under it.
    let file = Figment::new()
        .merge(Toml::file(Env::var_or("ROCKET_CONFIG", "Rocket.toml")).nested())
        .select(Profile::new(profile));
    let (whole, file): (Value, Value) = match (whole.extract(), file.extract()) {
        (Ok(w), Ok(f)) => (w, f),
        (Err(e), _) | (_, Err(e)) => return json!({"refused": e.to_string()}),
    };
    let entries: Vec<Value> = keys(case)
        .into_iter()
        .map(|k| match at(&file, &k) {
            None => json!([k]),
            Some(f) => {
                // A table merges with Rocket's defaults below it, which the plugin does not
                // read, and refuses as a table either way; anything else is the file's own.
                let w = at(&whole, &k).expect("a key the file sets is in the whole figment");
                assert!(f.is_object() || w == f, "{k}: the whole figment's value {w} is not the file's {f}");
                json!([k, f.to_string()])
            }
        })
        .collect();
    json!({"entries": entries})
}

fn tauri_case(dir: &Path, case: &Value) -> Value {
    use tauri_utils::platform::Target;
    let targets = [
        ("linux", Target::Linux),
        ("macos", Target::MacOS),
        ("windows", Target::Windows),
        ("android", Target::Android),
        ("ios", Target::Ios),
    ];
    let mut entries = vec![];
    for (name, target) in targets {
        let merged = match tauri_utils::config::parse::read_from(target, dir) {
            Ok((v, _)) => v,
            Err(e) => {
                entries.push(json!([name, "error", e.to_string()]));
                continue;
            }
        };
        for k in keys(case) {
            match at(&merged, &k) {
                None => entries.push(json!([name, k])),
                Some(v) => entries.push(json!([name, k, v.to_string()])),
            }
        }
        if let Some(Value::String(v)) = merged.get("version") {
            entries.push(version(dir, v, name));
        }
    }
    json!({"entries": entries})
}

/// version is what Tauri's Config makes of a version, read in dir as the CLI reads it there.
fn version(dir: &Path, v: &str, target: &str) -> Value {
    std::env::set_current_dir(dir).unwrap();
    let config = json!({"identifier": "com.example.oracle", "version": v});
    match serde_json::from_value::<tauri_utils::config::Config>(config) {
        Ok(c) => json!([target, "version-resolved", c.version.unwrap_or_default()]),
        Err(_) => json!([target, "version-refused"]),
    }
}

fn trunk_case(dir: &Path) -> Value {
    let trunk = std::env::var("TRUNK").unwrap_or_else(|_| "trunk".into());
    let out = Command::new(trunk).args(["--skip-version-check", "config", "show"]).current_dir(dir).output().unwrap();
    if !out.status.success() {
        // trunk may write its error to either stream; the refusal names the status too, so it is
        // never empty.
        let text = format!("{}{}", String::from_utf8_lossy(&out.stderr), String::from_utf8_lossy(&out.stdout));
        return json!({"refused": format!("{}: {}", out.status, text.trim())});
    }
    json!({"entries": [["debug", String::from_utf8_lossy(&out.stdout)]]})
}
