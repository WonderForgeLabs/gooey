package arch

// Page is one page of the docs that describes a subsystem.
type Page struct {
	Name  string // docs/architecture/NAME.md, but for wasm
	Title string
	What  string
	// Also are parts that the page describes besides its own (Part.Page).
	Also []string
	// ToCome is the issue that writes the page, while there is none.
	ToCome int
}

// Pages are the subsystems' pages, in reading order.
var Pages = []Page{
	{Name: "properties", Title: "Properties", What: "values that know who read them"},
	{Name: "rendering", Title: "Rendering", What: "from a frame to bytes: cells, pictures, and what is sent"},
	{Name: "composition", Title: "Components, layout and the Composer",
		What: "what a component is, how the tree is laid out, and how a frame repaints only what changed"},
	{Name: "input", Title: "Terminal and input", Also: []string{"core"},
		What: "keys, mouse and paste, from the terminal to the component that acts"},
	{Name: "runtime", Title: "The runtime", Also: []string{"core"},
		What: "the loop that runs an app, signals, and the services beside it"},
	{Name: "components", Title: "The built-in components", What: "what ships, and what they share", ToCome: 886},
	{Name: "markup", Title: "Markup", What: "from a .gooey file to a tree of bound components"},
	{Name: "handlers", Title: "Handlers and packs", What: "what a page can do beyond its app's own code, and who allows it", ToCome: 887},
	{Name: "control", Title: "The control plane", What: "how an agent or a tool works a running app"},
	{Name: "serving", Title: "Served pages", What: "the same page, drawn by a browser or a phone", ToCome: 888},
	{Name: "forms", Title: "Forms, settings and formatting", What: "validation, stored settings, and values as text", ToCome: 889},
	{Name: "imaging", Title: "Images and drawing", What: "image files, SVG, and 2D drawing", ToCome: 889},
	{Name: "wasm", Title: "WebAssembly packs and hosts", What: "code from outside, and the programs that run a page with it"},
	{Name: "programs", Title: "Apps and demos", What: "the designer and the showcase apps, and what each proves", ToCome: 889},
	{Name: "building", Title: "How the repository is built", What: "modules, checks and releases", ToCome: 889},
}

// File is the page's path from the root.
func (p Page) File() string {
	if p.Name == "wasm" {
		return "docs/wasm.md"
	}
	return "docs/architecture/" + p.Name + ".md"
}

func pageNamed(name string) *Page {
	for i := range Pages {
		if Pages[i].Name == name {
			return &Pages[i]
		}
	}
	return nil
}
