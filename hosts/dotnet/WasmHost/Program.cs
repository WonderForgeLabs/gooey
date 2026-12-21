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

var wasi = new WasiConfiguration()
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
try
{
    start();
}
catch (WasmtimeException e) when (e.Message.Contains("exit status 0"))
{
    // proc_exit(0): the module quit normally.
}
catch (WasmtimeException e)
{
    ResetTerminal();
    Console.Error.WriteLine($"module failed: {e.Message.Split('\n')[0]}");
    return 1;
}
finally
{
    ResetTerminal();
}
return 0;
