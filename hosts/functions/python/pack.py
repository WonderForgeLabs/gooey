"""A pack of two functions, in Python."""

from componentize_py_types import Err
from wit.exports.gooey.pack_v0_1 import functions
from wit.imports.gooey.pack_v0_1.types import (
    CallError_BadArguments,
    CallError_UnknownFunction,
    FunctionInfo,
    Positions,
    Value_Text,
)

WORDS = {
    "Greet": lambda text: f"Hello {text}, from Python",
    "Reverse": lambda text: text[::-1],
}


@functions.guest
class Pack:
    def describe(self):
        return [FunctionInfo(name, Positions.VALUE | Positions.EVENT) for name in WORDS]

    def check(self, name, args):
        if name not in WORDS:
            raise Err(CallError_UnknownFunction(f"no function {name}"))
        if len(args) != 1:
            raise Err(CallError_BadArguments(f"{name} takes 1 argument, not {len(args)}"))

    def call(self, name, args):
        self.check(name, args)
        if not isinstance(args[0], Value_Text):
            raise Err(CallError_BadArguments(f"{name} takes a text"))
        return Value_Text(WORDS[name](args[0].value))
