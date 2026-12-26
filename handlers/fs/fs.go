// Package fshandlers is the filesystem handler namespace: files from
// markup, with no app code.
//
//	<Gooey xmlns:fs="gooey.dev/handlers/fs">
//	  <Button Content="open" Click="{{fs:Read .Path | into .Content}}"/>
//
// The host app grants the capability by registering the provider, and
// the registration names a ROOT:
//
//	markup.RegisterHandlers(fshandlers.URI, fshandlers.New(os.DirFS("./docs")))
//
// The fs.FS handed to New is the security boundary. Every path a page
// names resolves inside that FS and nowhere else: escapes are rejected
// structurally (per fs.ValidPath — relative, slash-separated, no "..",
// no leading /), so the pack never decides what markup may touch; the
// grant already did. An embed.FS grants exactly its embedded files, a
// TarFS grants an archive, os.DirFS grants a directory subtree.
//
// Reading is the default posture. Writes require a separate, explicit
// grant — NewWritable(dir), backed by os.Root, which enforces the same
// no-escape guarantee at the OS level (symlinks included). A read-only
// registration makes Write and Append load-time errors, not runtime
// surprises.
//
// Functions and result shapes (v1 grammar — every call needs a
// `| into .Target` and the target holds a string):
//
//	Read .Path      → the file's contents (capped; see DefaultMaxRead)
//	List .Dir       → JSON array of entries (shape below)
//	Stat .Path      → JSON of one entry
//	Glob .Pattern   → JSON array of matching path strings
//	Write .Path .Content   (writable grant only)
//	Append .Path .Content  (writable grant only)
//
// A directory entry is a protojson-adjacent JSON object:
//
//	{"name":"spec.md","size":1204,"dir":false,"modTime":"2026-08-10T12:00:00Z"}
//
// modTime is RFC 3339 (protojson's Timestamp rendering); a zero mod
// time renders as "" the way protojson leaves unset fields out. size is
// a JSON number — these are display values headed for a terminal, not
// wire int64s.
//
// Failures deliver into the same target as an "ERROR: …" string, the
// house v1 convention. Write and Append use their target as a status
// slot: Set to "" on success, the ERROR string on failure — the same
// cleared-on-success semantics the pipeline grammar v2 record assigns
// to `err` tails.
//
// Watch (delivering on file change) is deliberately absent: a v1
// handler is one-shot and command-shaped, while watching is a
// subscription with a lifetime — that belongs to the v2 stage grammar
// or to a companion, not to a Command that would leak a goroutine per
// click.
package fshandlers

import (
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/handlers/fs/fscore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/markup"
)

// URI is the namespace URI markup declares to reach this provider.
const URI = "gooey.dev/handlers/fs"

// The pack's function names, per the pack-distribution doctrine: typed
// constants, enumerated by AllNames, with error text derived from the
// same lists so the inventory cannot drift from the messages.
const (
	NameRead   = fscore.NameRead
	NameList   = fscore.NameList
	NameStat   = fscore.NameStat
	NameGlob   = fscore.NameGlob
	NameWrite  = "Write"  // writable grant only
	NameAppend = "Append" // writable grant only
)

var (
	readNames  = fscore.Names()
	writeNames = []string{NameWrite, NameAppend}
)

// AllNames lists every function the pack defines — its inventory. A
// read-only provider resolves only the first four; Write and Append
// exist on a writable grant (NewWritable).
func AllNames() []string {
	return append(append([]string{}, readNames...), writeNames...)
}

// DefaultMaxRead caps what fs:Read can put into a property. A terminal
// shows a screenful; a markup pipeline pointed at a 2GB log should get
// an error naming the cap, not become the application's memory profile.
const DefaultMaxRead = fscore.DefaultMaxRead

// Provider implements markup.HandlerProvider for the fs namespace.
type Provider struct {
	fsys    fs.FS
	root    *os.Root
	maxRead int64
}

// Option configures a Provider.
type Option func(*Provider)

// WithMaxRead caps the bytes fs:Read will deliver. Larger files fail
// with an ERROR naming the cap rather than truncating: a silently cut
// file is corrupt data, and unlike a network stream we can know better.
func WithMaxRead(n int64) Option { return func(p *Provider) { p.maxRead = n } }

// New builds the read-only provider over fsys. Register it to grant the
// namespace; the fsys IS the grant's extent.
func New(fsys fs.FS, opts ...Option) *Provider {
	p := &Provider{fsys: fsys, maxRead: DefaultMaxRead}
	for _, o := range opts {
		o(p)
	}
	return p
}

// NewWritable builds the read-write provider rooted at dir. It is a
// separate constructor on purpose: a writable grant must be a visible,
// explicit decision at the registration site, never a flag that
// defaults on. The root is an os.Root, so the OS itself refuses any
// resolution (including through symlinks) that would leave dir.
func NewWritable(dir string, opts ...Option) (*Provider, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("fshandlers.NewWritable: %w", err)
	}
	p := &Provider{fsys: root.FS(), root: root, maxRead: DefaultMaxRead}
	for _, o := range opts {
		o(p)
	}
	return p, nil
}

// Close releases the writable root's handle. A read-only provider's
// Close is a no-op. Providers normally live for the process, so this
// exists for tests and short-lived tools.
func (p *Provider) Close() error {
	if p.root != nil {
		return p.root.Close()
	}
	return nil
}

// functions names what THIS provider resolves — the grant's view of
// the inventory, derived from the same lists AllNames uses.
func (p *Provider) functions() string {
	if p.root != nil {
		return strings.Join(AllNames(), ", ")
	}
	return strings.Join(readNames, ", ")
}

// NewCommand resolves one {{fs:…}} expression at load time.
func (p *Provider) NewCommand(c *markup.Call) (gooey.Command, error) {
	switch c.Fn {
	case NameRead, NameList, NameStat, NameGlob:
		return p.read(c)
	case NameWrite, NameAppend:
		if p.root == nil {
			return nil, fmt.Errorf("%s needs a writable grant — this namespace was registered read-only (fshandlers.New); the host must register fshandlers.NewWritable(dir) to allow writes", c.Fn)
		}
		return p.writeCmd(c)
	}
	return nil, fmt.Errorf("unknown function %q; fs provides: %s", c.Fn, p.functions())
}

// read is one of the four read functions: fscore's checks, a required
// target, and the work off the UI goroutine.
func (p *Provider) read(c *markup.Call) (gooey.Command, error) {
	args := make([]pure.Arg, len(c.Args))
	for i, a := range c.Args {
		if a.IsLiteral() {
			args[i] = pure.Arg{Literal: true, Text: a.String()}
		} else {
			args[i] = pure.Arg{Path: a.Path}
		}
	}
	if err := fscore.Check(c.Fn, args); err != nil {
		return nil, err
	}
	if !c.Target.Valid() {
		return nil, fmt.Errorf("%s needs a result target — add `| into .SomeProperty`", c.Fn)
	}
	files := fscore.Files{FS: p.fsys, MaxRead: p.maxRead, Raise: " (fshandlers.WithMaxRead raises it)"}
	fn, src, target := c.Fn, c.Args[0], c.Target
	return func() {
		// Read the argument handle HERE: the command runs on the UI
		// goroutine, where touching properties is legal. The value, not
		// the handle, crosses to the worker goroutine.
		arg, target := src.String(), target.ForCall()
		go func() { target.Deliver(files.Run(fn, arg)) }()
	}, nil
}

func (p *Provider) writeCmd(c *markup.Call) (gooey.Command, error) {
	if len(c.Args) != 2 {
		return nil, fmt.Errorf("%s takes 2 arguments (the path, then the content), got %d", c.Fn, len(c.Args))
	}
	if !c.Target.Valid() {
		return nil, fmt.Errorf("%s needs a status target — add `| into .SomeProperty` (Set to \"\" on success, an ERROR string on failure)", c.Fn)
	}
	if a := c.Args[0]; a.IsLiteral() && !fs.ValidPath(a.String()) {
		return nil, fmt.Errorf("%s: %q is not a valid path — fs paths are relative, slash-separated, without \"..\" (fs.ValidPath)", c.Fn, a.String())
	}
	src, content, target := c.Args[0], c.Args[1], c.Target
	appendMode := c.Fn == NameAppend
	fn := c.Fn
	return func() {
		name, data, target := src.String(), content.String(), target.ForCall()
		go func() { target.Deliver(p.writeFile(fn, name, data, appendMode)) }()
	}, nil
}

func (p *Provider) writeFile(fn, name, data string, appendMode bool) string {
	if !fs.ValidPath(name) {
		return fscore.BadPath(name)
	}
	if appendMode {
		f, err := p.root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Sprintf("ERROR: fs:%s %s: %s", fn, name, err)
		}
		_, werr := f.WriteString(data)
		cerr := f.Close()
		if werr != nil {
			return fmt.Sprintf("ERROR: fs:%s %s: %s", fn, name, werr)
		}
		if cerr != nil {
			return fmt.Sprintf("ERROR: fs:%s %s: %s", fn, name, cerr)
		}
		return ""
	}
	if err := p.root.WriteFile(name, []byte(data), 0o644); err != nil {
		return fmt.Sprintf("ERROR: fs:%s %s: %s", fn, name, err)
	}
	return ""
}
