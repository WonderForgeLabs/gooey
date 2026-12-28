package arch

// Job is a function that starts a goroutine: what the goroutine is for, what
// ends it, and who waits for that.
type Job struct {
	File, Func string
	Does       string
	Ends       string
	// Joined is who waits for it to end. When nobody does, NotJoined says
	// why that is right, or Issue names the issue that changes it.
	Joined    string
	NotJoined string
	Issue     int
	Times     int // in how many places the function starts one, when not in one
}

// Jobs are gooey's goroutines, except those of programs.
var Jobs = []Job{
	{File: "startable.go", Func: "Every", Does: "posts a function at an interval",
		Ends: "its stop", Joined: "the stop"},
	{File: "startable.go", Func: "Delays.After", Does: "posts a function once, after a delay",
		Ends: "the delay, or the group's stop", Joined: "the stop"},
	{File: "dispatch.go", Func: "Dispatcher.Go", Does: "runs a handler's work that must not outlive the app, such as a command",
		Ends: "the work, or the end of App.Run", Joined: "App.Run, until the companions' timeout",
		NotJoined: "after the timeout. The app's error handler is told"},
	{File: "signals_unix.go", Func: "App.startSignals", Does: "posts each signal of the terminal",
		Ends: "the end of App.Run", Joined: "App.Run"},
	{File: "signals_other.go", Func: "App.startSignals", Does: "posts an interrupt",
		Ends: "the end of App.Run", Joined: "App.Run"},
	{File: "signals_wasip1.go", Func: "App.startSignals", Does: "asks the host for the terminal's size, and posts a change",
		Ends: "the end of App.Run", Joined: "App.Run"},
	{File: "app.go", Func: "App.gracefulExit", Does: "runs the app's shutdown hook",
		Ends: "the hook", Joined: "App.gracefulExit, until the hook's timeout",
		NotJoined: "after the timeout: a hook that ignores its context may not keep the terminal"},
	{File: "companion.go", Func: "App.startCompanions", Does: "waits for a companion to exit, and posts it",
		Ends: "the companion", Joined: "App.Run, until the companions' timeout",
		NotJoined: "after the timeout. App.CompanionLeaked says so"},
	{File: "companion.go", Func: "funcCompanion.Start", Does: "runs a companion that is a function",
		Ends: "its context", Joined: "the companion's Wait"},
	{File: "companion.go", Func: "cmdCompanion.Start", Times: 2, Does: "one waits for a companion that is a process, and one stops it",
		Ends: "the process, killed after a grace", Joined: "the companion's Wait"},
	{File: "components/companion.go", Func: "Companion.Start", Does: "waits for the process of a `<Companion>`, and posts its exit",
		Ends: "the process", Joined: "the stop, until its timeout",
		NotJoined: "after the timeout. Companion.Leaked says so"},
	{File: "components/filewatcher.go", Func: "FileWatcher.Start", Does: "looks at the files' times, and posts a change",
		Ends: "its stop", Joined: "the stop"},
	{File: "term/term.go", Func: "Screen.Events", Does: "decodes the terminal's input",
		Ends: "Screen.Restore, which closes the terminal", Joined: "Screen.Restore, until term.DecoderTimeout",
		NotJoined: "after the timeout. Screen.DecoderLeaked says so"},
	{File: "term/keys.go", Func: "DecodeEvents", Does: "reads the terminal for the decoder",
		Ends: "the terminal's close", Joined: "the decoder, which reads until this ends"},
	{File: "settings/settings.go", Func: "Store.Start", Does: "saves the settings",
		Ends: "its stop, after one last save", Joined: "the stop"},
	{File: "markup/usercontrol.go", Func: "WatchAll", Does: "looks at the page's files, and reports a change",
		Ends:      "its stop",
		NotJoined: "the report may wait for the UI loop, and the loop is where stop is called. Watch drops a rebuild that comes after its stop"},
	{File: "handlers/net/net.go", Func: "Provider.get", Does: "sends one request, and posts the answer",
		Ends:      "the answer, or the client's timeout",
		NotJoined: "it ends with the process, and an answer that nobody waits for is dropped"},
	{File: "handlers/fs/fs.go", Func: "Provider.read", Does: "reads one file, and posts it",
		Ends: "the read", NotJoined: "it ends with the process"},
	{File: "handlers/fs/fs.go", Func: "Provider.writeCmd", Does: "writes one file, and posts the result",
		Ends: "the write", NotJoined: "it ends with the process"},
	{File: "handlers/exec/exec.go", Func: "Provider.runCommand", Does: "runs one command, and posts its output",
		Ends: "the command, its timeout, or the end of App.Run", Joined: "App.Run, through Dispatcher.Go"},
	{File: "handlers/exec/exec.go", Func: "Provider.run", Does: "waits for the command's process",
		Ends: "the process, killed after its timeout or at the end of the app", Joined: "Provider.run"},
	{File: "handlers/temporal/temporal.go", Func: "Provider.activity", Does: "starts one activity, and posts its result",
		Ends: "the result, or the timeout", NotJoined: "it ends with the process. The activity runs on in Temporal"},
	{File: "handlers/temporal/workflowui.go", Func: "WorkflowUI.signal", Does: "sends one signal to a workflow",
		Ends: "the send, or the timeout", NotJoined: "it ends with the process"},
	{File: "serve/session.go", Func: "Open", Does: "is a session's own UI goroutine",
		Ends: "Session.Close", Joined: "Session.Close"},
	{File: "serve/browser/serve_js.go", Func: "Serve", Does: "answers one control call of the page",
		Ends: "the answer", NotJoined: "it runs in the page and ends with it. JavaScript cannot wait for it"},
	{File: "serve/browser/view.go", Func: "newView", Does: "applies a view's acts in order",
		Ends: "the view's close", NotJoined: "the page calls close, and JavaScript cannot wait. A closed view sends nothing"},
	{File: "serve/browser/view.go", Func: "View.again", Does: "sends the whole tree once more",
		Ends: "the send", NotJoined: "the page may ask while it is sent one, so this cannot wait"},
	{File: "grpc/server.go", Func: "Serve", Does: "accepts connections",
		Ends: "Server.Close", Joined: "Server.Close"},
	{File: "grpc/serve.go", Func: "NewServeServer", Does: "closes sessions that nobody uses",
		Ends: "ServeServer.Close", Joined: "ServeServer.Close"},
	{File: "grpc/session.go", Func: "sessionServer.Attach", Does: "reads the acts of one attached client",
		Ends: "the client's stream", NotJoined: "its read ends only once Attach has returned"},
	{File: "grpc/session.go", Func: "broadcaster.deliver", Does: "delivers a count that a panic in OnSessions left behind",
		Ends: "the delivery", NotJoined: "it starts while a panic unwinds, and the panic must go on"},
	{File: "mcp/mcp.go", Func: "Serve", Does: "accepts requests",
		Ends: "Server.Close", Joined: "Server.Close"},
	{File: "hosts/player/view/view.go", Func: "Run", Does: "passes the page's acts to the app, and frames to the page",
		Ends: "the end of the app", Joined: "Run"},
	{File: "hosts/player/packs/events.go", Func: "events.start", Does: "asks the host for answers of packs",
		Ends: "the last answer", NotJoined: "a component has one program, and this ends with it"},
}
