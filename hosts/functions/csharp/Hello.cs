// A pack of two functions, in C#. The generated interop calls this class.
using System.Text;
using static PackWorld.wit.Imports.gooey.pack.ITypesImports;

namespace PackWorld.wit.Exports.gooey.pack;

public class FunctionsExportsImpl : IFunctionsExports
{
    static readonly Dictionary<string, Func<string, string>> Words = new()
    {
        ["Greet"] = text => $"Hello {text}, from C#",
        ["Reverse"] = text => string.Concat(text.EnumerateRunes().Reverse()),
    };

    public static List<FunctionInfo> Describe() =>
        [.. Words.Keys.Select(name => new FunctionInfo(name, Positions.VALUE | Positions.EVENT))];

    public static void Check(string name, List<ArgShape> args)
    {
        if (!Words.ContainsKey(name))
            throw Error(CallError.UnknownFunction($"no function {name}"));
        if (args.Count != 1)
            throw Error(CallError.BadArguments($"{name} takes 1 argument, not {args.Count}"));
    }

    public static Value Call(string name, List<Value> args)
    {
        if (!Words.TryGetValue(name, out var word))
            throw Error(CallError.UnknownFunction($"no function {name}"));
        if (args is not [{ Tag: Value.Tags.Text } text])
            throw Error(CallError.BadArguments($"{name} takes a text"));
        return Value.Text(word(text.AsText));
    }

    static WitException<CallError> Error(CallError error) => new(error, 0);
}
