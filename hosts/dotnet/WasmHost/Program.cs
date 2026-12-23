// Runs a WASI console app (such as Gooey's cmd/state built for wasip1)
// from .NET through the Wasmtime NuGet package. The terminal is passed
// through: the module reads this process's stdin and writes its stdout.
// WASI has no terminal control, so this host does it: it puts the
// terminal in raw mode (no echo, no line buffering) before the module
// starts, passes the size in COLUMNS and LINES, and restores the terminal
// when the module exits, however it exits.
using System.Diagnostics;
using Wasmtime;

// Whatever modes the module turned on (mouse tracking, bracketed paste,
// the alternate screen, a hidden cursor), turn them off: a module that
// was killed never ran its own cleanup, and a terminal left in mouse mode
// prints every pointer move into the shell.
static void ResetTerminal()
{
    Console.Out.Write("\u001b[?1000l\u001b[?1003l\u001b[?1006l\u001b[?2004l\u001b[?1049l\u001b[?25h\u001b[0m");
    Console.Out.Flush();
    Stty("sane");
}

// s with each C0 control and DEL as \xNN and each C1 control as \u00NN,
// the rules of the Rust host's gooey_host::escape and the Go player's
// escape.Controls, so text that is not this host's (a trap's message)
// puts no terminal control on the screen. A .NET string holds no
// invalid UTF-8 bytes; the console's UTF-8 encoder writes a lone
// surrogate as U+FFFD.
// No test compares this copy with hosts/testdata/escape-vectors.txt, which
// the Rust and Go ones are held to: a change to the rules there has to be
// made here by hand.
static string EscapeControls(string s)
{
    var b = new System.Text.StringBuilder(s.Length);
    foreach (var c in s)
    {
        if (c < 0x20 || c == 0x7f) b.Append($"\\x{(int)c:x2}");
        else if (c >= 0x80 && c <= 0x9f) b.Append($"\\u{(int)c:x4}");
        else b.Append(c);
    }
    return b.ToString();
}

static void Stty(string args)
{
    var p = Process.Start(new ProcessStartInfo("sh", $"-c \"stty {args} < /dev/tty\"") { UseShellExecute = false });
    p?.WaitForExit();
}

if (args.Length < 1)
{
    Console.Error.WriteLine("usage: WasmHost <module.wasm> [dir to preopen as /]");
    return 2;
}

var dir = args.Length > 1 ? args[1] : Directory.GetCurrentDirectory();

using var engine = new Engine();
using var module = Module.FromFile(engine, args[0]);
using var linker = new Linker(engine);
linker.DefineWasi();
using var store = new Store(engine);

// argv[0] is the module's path: a Go module that parses flags reads
// os.Args[1:] and panics when os.Args is empty.
var wasi = new WasiConfiguration()
    .WithArg(args[0])
    .WithInheritedStandardInput()
    .WithInheritedStandardOutput()
    .WithInheritedStandardError()
    .WithPreopenedDirectory(dir, "/", mutable: false);
if (!Console.IsOutputRedirected)
{
    Environment.SetEnvironmentVariable("COLUMNS", Console.WindowWidth.ToString());
    Environment.SetEnvironmentVariable("LINES", Console.WindowHeight.ToString());
}
foreach (var name in new[] { "COLUMNS", "LINES", "TERM" })
{
    var value = Environment.GetEnvironmentVariable(name);
    if (!string.IsNullOrEmpty(value)) wasi = wasi.WithEnvironmentVariable(name, value);
}
store.SetWasiConfiguration(wasi);

var instance = linker.Instantiate(store, module);
var start = instance.GetAction("_start") ?? throw new InvalidOperationException("no _start export");
Console.CancelKeyPress += (_, _) => ResetTerminal();
AppDomain.CurrentDomain.ProcessExit += (_, _) => ResetTerminal();
Stty("raw -echo");
var status = 0;
string? failure = null;
try
{
    start();
}
catch (WasmtimeException e) when (e.ExitCode is int code)
{
    // proc_exit(code): the module chose its exit status.
    status = code;
}
catch (WasmtimeException e)
{
    failure = e.Message.Split('\n')[0];
    status = 1;
}
finally
{
    ResetTerminal();
}
// Printed after ResetTerminal: a line written on the alternate screen
// disappears when the terminal leaves it.
if (failure is not null) Console.Error.WriteLine($"module failed: {EscapeControls(failure)}");
return status;
