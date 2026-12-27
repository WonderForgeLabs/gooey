//! A pack of two functions, in Rust.

wit_bindgen::generate!({
    path: "../../wit",
    world: "gooey:pack/pack@0.1.0",
    generate_all,
});

use exports::gooey::pack::functions::{ArgShape, CallError, FunctionInfo, Guest, Value};

use gooey::pack::types::Positions;

struct Pack;
export!(Pack);

const NAMES: [&str; 2] = ["Greet", "Reverse"];

impl Guest for Pack {
    fn describe() -> Vec<FunctionInfo> {
        let info = |name: &str| FunctionInfo {
            name: name.into(),
            positions: Positions::VALUE | Positions::EVENT,
        };
        NAMES.map(info).into()
    }

    fn check(name: String, args: Vec<ArgShape>) -> Result<(), CallError> {
        if !NAMES.contains(&&*name) {
            return Err(CallError::UnknownFunction(format!("no function {name}")));
        }
        match args.len() {
            1 => Ok(()),
            n => Err(CallError::BadArguments(format!(
                "{name} takes 1 argument, not {n}"
            ))),
        }
    }

    fn call(name: String, args: Vec<Value>) -> Result<Value, CallError> {
        let [Value::Text(text)] = &args[..] else {
            return Err(CallError::BadArguments(format!("{name} takes a text")));
        };
        match &*name {
            "Greet" => Ok(Value::Text(format!("Hello {text}, from Rust"))),
            "Reverse" => Ok(Value::Text(text.chars().rev().collect())),
            _ => Err(CallError::UnknownFunction(format!("no function {name}"))),
        }
    }
}
