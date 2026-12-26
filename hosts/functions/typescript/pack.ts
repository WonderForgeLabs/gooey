// A pack of two functions, in TypeScript. The types are pack.wit's, written
// by hand: only what this pack uses.

type Value = { tag: "text"; val: string } | { tag: string; val: unknown };
type ArgShape = { tag: "literal" | "bound"; val: string };
type CallError = { tag: "unknown-function" | "bad-arguments" | "failed"; val: string };
type FunctionInfo = { name: string; positions: { value?: boolean; event?: boolean } };

const words: Record<string, (text: string) => string> = {
  Greet: (text) => `Hello ${text}, from TypeScript`,
  Reverse: (text) => [...text].reverse().join(""),
};

// A thrown value is the error of the WIT result.
const fail = (tag: CallError["tag"], val: string): never => {
  throw { tag, val } satisfies CallError;
};

export const functions = {
  describe: (): FunctionInfo[] =>
    Object.keys(words).map((name) => ({ name, positions: { value: true, event: true } })),

  check(name: string, args: ArgShape[]): void {
    if (!Object.hasOwn(words, name)) fail("unknown-function", `no function ${name}`);
    if (args.length !== 1) fail("bad-arguments", `${name} takes 1 argument, not ${args.length}`);
  },

  call(name: string, args: Value[]): Value {
    if (!Object.hasOwn(words, name)) fail("unknown-function", `no function ${name}`);
    const [first] = args;
    if (args.length !== 1 || first?.tag !== "text") return fail("bad-arguments", `${name} takes a text`);
    return { tag: "text", val: words[name](first.val as string) };
  },
};
