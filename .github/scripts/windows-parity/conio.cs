// conio: opens a console program in a console of its own, reads what that
// console shows, types into it and takes its picture. parity.mjs runs it, one
// process for each act, because a process can be attached to one console.
//
//   conio launch COLS ROWS EXE ARG...   prints the process id
//   conio read PID                      prints COLS ROWS CELLW CELLH, then the rows
//   conio send PID HEX                  types UTF-16 units, 4 hex digits each
//   conio shot PID FILE                 a PNG of the console's cells
//   conio pixels FILE CELLW CELLH COLS ROWS   the color at each cell's middle
using System;
using System.Collections.Generic;
using System.Drawing;
using System.Drawing.Imaging;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;

static class Conio {
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  struct STARTUPINFO {
    public int cb; public string lpReserved, lpDesktop, lpTitle;
    public int dwX, dwY, dwXSize, dwYSize, dwXCountChars, dwYCountChars, dwFillAttribute, dwFlags;
    public short wShowWindow, cbReserved2; public IntPtr lpReserved2, hStdInput, hStdOutput, hStdError;
  }
  [StructLayout(LayoutKind.Sequential)] struct PROCESS_INFORMATION { public IntPtr hProcess, hThread; public int dwProcessId, dwThreadId; }
  [StructLayout(LayoutKind.Sequential)] struct COORD { public short X, Y; }
  [StructLayout(LayoutKind.Sequential)] struct SMALL_RECT { public short Left, Top, Right, Bottom; }
  [StructLayout(LayoutKind.Sequential)] struct INFO { public COORD size, cursor; public short attributes; public SMALL_RECT window; public COORD max; }
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  struct FONT { public uint cbSize, nFont; public COORD size; public uint family, weight; [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 32)] public string face; }
  [StructLayout(LayoutKind.Explicit, Size = 20, CharSet = CharSet.Unicode)]
  struct RECORD {
    [FieldOffset(0)] public ushort kind; [FieldOffset(4)] public int down; [FieldOffset(8)] public ushort repeat;
    [FieldOffset(10)] public ushort key; [FieldOffset(12)] public ushort scan; [FieldOffset(14)] public ushort unit; [FieldOffset(16)] public uint control;
  }
  [StructLayout(LayoutKind.Sequential)] struct RECT { public int Left, Top, Right, Bottom; }
  [StructLayout(LayoutKind.Sequential)] struct POINT { public int X, Y; }

  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool CreateProcessW(string app, StringBuilder cmd, IntPtr pa, IntPtr ta, bool inherit, uint flags, IntPtr env, string dir, ref STARTUPINFO si, out PROCESS_INFORMATION pi);
  [DllImport("kernel32", SetLastError = true)] static extern bool FreeConsole();
  [DllImport("kernel32", SetLastError = true)] static extern bool AttachConsole(int pid);
  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern IntPtr CreateFileW(string name, uint access, uint share, IntPtr sa, uint disposition, uint flags, IntPtr template);
  [DllImport("kernel32", SetLastError = true)] static extern bool GetConsoleScreenBufferInfo(IntPtr h, out INFO info);
  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool GetCurrentConsoleFontEx(IntPtr h, bool max, ref FONT font);
  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool ReadConsoleOutputCharacterW(IntPtr h, [Out] char[] buffer, uint length, COORD at, out uint read);
  [DllImport("kernel32", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool WriteConsoleInputW(IntPtr h, RECORD[] records, uint length, out uint written);
  [DllImport("kernel32")] static extern IntPtr GetConsoleWindow();
  [DllImport("user32")] static extern bool GetClientRect(IntPtr h, out RECT r);
  [DllImport("user32")] static extern bool ClientToScreen(IntPtr h, ref POINT p);
  [DllImport("user32")] static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int w, int ht, uint flags);
  [DllImport("user32")] static extern bool SetProcessDPIAware();

  static Exception Fail(string what) { return new Exception(what + ": error " + Marshal.GetLastWin32Error()); }
  static IntPtr Attach(int pid, string name) {
    FreeConsole();
    if (!AttachConsole(pid)) throw Fail("AttachConsole " + pid);
    IntPtr h = CreateFileW(name, 0xC0000000, 3, IntPtr.Zero, 3, 0, IntPtr.Zero);
    if (h == new IntPtr(-1)) throw Fail("open " + name);
    return h;
  }
  static string Quote(string s) { return "\"" + s + "\""; }

  static int Main(string[] a) {
    SetProcessDPIAware();
    // The output is a pipe, taken before the console is changed for another.
    var o = new System.IO.StreamWriter(Console.OpenStandardOutput(), new UTF8Encoding(false));
    try { Run(a, o); o.Flush(); return 0; }
    catch (Exception e) { o.WriteLine("conio: " + e.Message); o.Flush(); return 1; }
  }

  static void Run(string[] a, System.IO.TextWriter o) {
    switch (a[0]) {
      case "launch": {
        var si = new STARTUPINFO();
        si.cb = Marshal.SizeOf(typeof(STARTUPINFO));
        si.dwXCountChars = int.Parse(a[1]); si.dwYCountChars = int.Parse(a[2]);
        si.dwXSize = 1600; si.dwYSize = 1200; // cut to the buffer
        si.dwFlags = 0x8 | 0x2 | 0x4; // buffer size, window size, position
        var cmd = new StringBuilder(Quote(a[3]));
        for (int i = 4; i < a.Length; i++) cmd.Append(' ').Append(Quote(a[i]));
        PROCESS_INFORMATION pi;
        if (!CreateProcessW(null, cmd, IntPtr.Zero, IntPtr.Zero, false, 0x10, IntPtr.Zero, null, ref si, out pi)) throw Fail("CreateProcess");
        o.WriteLine(pi.dwProcessId);
        break;
      }
      case "read": {
        IntPtr h = Attach(int.Parse(a[1]), "CONOUT$");
        INFO info;
        if (!GetConsoleScreenBufferInfo(h, out info)) throw Fail("GetConsoleScreenBufferInfo");
        var font = new FONT(); font.cbSize = (uint)Marshal.SizeOf(typeof(FONT));
        GetCurrentConsoleFontEx(h, false, ref font);
        int cols = info.window.Right - info.window.Left + 1, rows = info.window.Bottom - info.window.Top + 1;
        o.WriteLine(cols + " " + rows + " " + font.size.X + " " + font.size.Y);
        for (int y = 0; y < rows; y++) {
          var buf = new char[cols]; uint n;
          var at = new COORD(); at.X = info.window.Left; at.Y = (short)(info.window.Top + y);
          if (!ReadConsoleOutputCharacterW(h, buf, (uint)cols, at, out n)) throw Fail("ReadConsoleOutputCharacter");
          o.WriteLine(new string(buf, 0, (int)n).Replace('\0', ' '));
        }
        break;
      }
      case "send": {
        IntPtr h = Attach(int.Parse(a[1]), "CONIN$");
        var list = new List<RECORD>();
        for (int i = 0; i + 4 <= a[2].Length; i += 4) {
          ushort unit = Convert.ToUInt16(a[2].Substring(i, 4), 16);
          for (int down = 1; down >= 0; down--) {
            var r = new RECORD(); r.kind = 1; r.down = down; r.repeat = 1; r.unit = unit;
            list.Add(r);
          }
        }
        uint n;
        if (!WriteConsoleInputW(h, list.ToArray(), (uint)list.Count, out n)) throw Fail("WriteConsoleInput");
        break;
      }
      case "shot": {
        Attach(int.Parse(a[1]), "CONOUT$");
        IntPtr w = GetConsoleWindow();
        SetWindowPos(w, new IntPtr(-1), 0, 0, 0, 0, 0x1 | 0x40); // topmost, at the corner
        Thread.Sleep(400);
        RECT r; GetClientRect(w, out r);
        if (r.Right <= 0 || r.Bottom <= 0) throw new Exception("the console has no window of its own (" + w + ")");
        var p = new POINT(); ClientToScreen(w, ref p);
        using (var b = new Bitmap(r.Right, r.Bottom)) {
          using (var g = Graphics.FromImage(b)) g.CopyFromScreen(p.X, p.Y, 0, 0, b.Size);
          b.Save(a[2], ImageFormat.Png);
        }
        SetWindowPos(w, new IntPtr(-2), 0, 0, 0, 0, 0x1 | 0x2 | 0x10);
        break;
      }
      case "pixels": {
        double cw = double.Parse(a[2]), ch = double.Parse(a[3]);
        int cols = int.Parse(a[4]), rows = int.Parse(a[5]);
        using (var b = new Bitmap(a[1])) {
          for (int y = 0; y < rows; y++) {
            var line = new StringBuilder();
            for (int x = 0; x < cols; x++) {
              int px = (int)(x * cw + cw / 2), py = (int)(y * ch + ch / 2);
              var c = px < b.Width && py < b.Height ? b.GetPixel(px, py) : Color.Empty;
              line.Append(c.R.ToString("x2")).Append(c.G.ToString("x2")).Append(c.B.ToString("x2"));
            }
            o.WriteLine(line);
          }
        }
        break;
      }
      default: throw new Exception("unknown act " + a[0]);
    }
  }
}
