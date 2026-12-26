//! Packs of one function, each a small component written here.

use sha2::{Digest, Sha256};

/// A pack, `acme:<name>`. It offers the page one function, `F`, which is
/// `run` of its first argument, a number, or `run(0)`, and other packs `run`, in `acme:<name>/api@0.1.0`.
pub struct Pack {
    pub name: &'static str,
    /// The packs it imports `run` of.
    pub uses: Vec<&'static str>,
    /// `run`'s code: `(local.get 0)` is its argument, and the result is an
    /// i64. `None` is the argument, one more, and each used pack's `run(0)`.
    pub run: Option<String>,
    /// `run`'s WIT type and core type.
    pub number: (&'static str, &'static str),
    /// More imports, and what its core module does with them.
    pub imports: &'static str,
    pub core_imports: &'static str,
    pub core_with: &'static str,
    /// What `check` does with its name and its arguments, each a pointer and
    /// a length. Zeros are at 256: a call that it lets through.
    pub check: &'static str,
}

pub fn pack(name: &'static str, uses: &[&'static str]) -> Pack {
    Pack {
        name,
        uses: uses.into(),
        run: None,
        number: ("s64", "i64"),
        imports: "",
        core_imports: "",
        core_with: "",
        check: "(i32.const 256)",
    }
}

impl Pack {
    pub fn run(mut self, code: impl Into<String>) -> Pack {
        self.run = Some(code.into());
        self
    }

    pub fn wasm(&self) -> Vec<u8> {
        let (wit, core) = self.number;
        let (mut imports, mut funcs, mut with) = (self.imports.to_string(), vec![], vec![]);
        let mut sum = "(i64.add (local.get 0) (i64.const 1))".to_string();
        for used in &self.uses {
            imports += &format!(
                r#"(import "acme:{used}/api@0.1.0" (instance ${used}
                     (export "run" (func (param "n" s64) (result s64)))))
                   (core func ${used}-run (canon lower (func ${used} "run")))"#
            );
            funcs.push(format!(
                r#"(import "uses" "{used}" (func ${used} (param i64) (result i64)))"#
            ));
            with.push(format!(r#"(export "{used}" (func ${used}-run))"#));
            sum = format!("(i64.add {sum} (call ${used} (i64.const 0)))");
        }
        let funcs = funcs.concat() + self.core_imports;
        let with = with.concat() + self.core_with;
        let run = self.run.as_ref().unwrap_or(&sum);
        let (narrow, widen) = match core {
            "i32" => ("(i32.wrap_i64", "(i64.extend_i32_s"),
            _ => ("(block (result i64)", "(block (result i64)"),
        };
        let (name, check) = (self.name, self.check);
        let wat = format!(
            r#"(component
  (import "gooey:pack/types@0.1.0" (instance $types
    (type $color (record (field "set" bool) (field "red" u8) (field "green" u8) (field "blue" u8)))
    (export "color" (type $color' (eq $color)))
    (type $value (variant (case "text" string) (case "int" s64) (case "boolean" bool)
      (case "float" f64) (case "duration" s64) (case "color" $color') (case "json" string)
      (case "image" (list u8))))
    (export "value" (type $value' (eq $value)))
    (type $arg (variant (case "literal" string) (case "bound" string)))
    (export "arg-shape" (type $arg' (eq $arg)))
    (type $pos (flags "value" "event"))
    (export "positions" (type $pos' (eq $pos)))
    (type $info (record (field "name" string) (field "positions" $pos')))
    (export "function-info" (type $info' (eq $info)))
    (type $err (variant (case "unknown-function" string) (case "bad-arguments" string) (case "failed" string)))
    (export "call-error" (type $err' (eq $err)))))
  (alias export $types "value" (type $value))
  (alias export $types "arg-shape" (type $arg-shape))
  (alias export $types "function-info" (type $function-info))
  (alias export $types "call-error" (type $call-error))
  {imports}
  (core module $m
    {funcs}
    (memory (export "memory") 2)
    (global $next (mut i32) (i32.const 65536))
    (func (export "realloc") (param i32 i32 i32 i32) (result i32)
      (local $p i32)
      (local.set $p (i32.and (i32.add (global.get $next) (i32.const 7)) (i32.const -8)))
      (global.set $next (i32.add (local.get $p) (local.get 3)))
      (local.get $p))
    (data (i32.const 16) "\40\00\00\00\01\00\00\00\03")
    (data (i32.const 64) "F")
    (func (export "describe") (result i32)
      (i32.store (i32.const 0) (i32.const 16))
      (i32.store (i32.const 4) (i32.const 1))
      (i32.const 0))
    (func (export "check") (param i32 i32 i32 i32) (result i32) {check})
    (func $run (param i64) (result i64) {run})
    (func (export "run") (param {core}) (result {core})
      {narrow} (call $run {widen} (local.get 0)))))
    (func (export "call") (param i32 i32 i32 i32) (result i32)
      (i64.store (i32.const 144) (call $run
        (select (i64.load offset=8 (local.get 2)) (i64.const 0) (local.get 3))))
      (i32.store8 (i32.const 136) (i32.const 1))
      (i32.const 128)))
  (core instance $i (instantiate $m (with "uses" (instance {with}))))
  (func $describe (result (list $function-info))
    (canon lift (core func $i "describe") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (func $check (param "name" string) (param "args" (list $arg-shape)) (result (result (error $call-error)))
    (canon lift (core func $i "check") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (func $call (param "name" string) (param "args" (list $value)) (result (result $value (error $call-error)))
    (canon lift (core func $i "call") (memory (core memory $i "memory")) (realloc (core func $i "realloc"))))
  (instance $functions
    (export "describe" (func $describe))
    (export "check" (func $check))
    (export "call" (func $call)))
  (export "gooey:pack/functions@0.1.0" (instance $functions))
  (func $run (param "n" {wit}) (result {wit}) (canon lift (core func $i "run")))
  (instance $api (export "run" (func $run)))
  (export "acme:{name}/api@0.1.0" (instance $api)))"#
        );
        wat::parse_str(&wat).unwrap_or_else(|e| panic!("{e}\n{wat}"))
    }
}

pub fn digest(wasm: &[u8]) -> String {
    let hex: String = Sha256::digest(wasm)
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    format!("sha256:{hex}")
}
