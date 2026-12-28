// Package phone is the Gooey app's own pages: the home page, with the
// person's servers and files, and the page of a file. It is plain Go, so it
// tests natively. Command program (the directory above) runs it in the app's
// web view, and clients/android/README.md says how the parts fit.
package phone

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/WonderForgeLabs/gooey/serve"
)

// Phone is what the app does for its home page.
type Phone interface {
	// Servers returns what SaveServers was given last, or "".
	Servers() string
	SaveServers(string)
	// Files are the files the person opened, the newest first.
	Files() []File
	RemoveFile(id string)
	// PickFile shows the phone's file picker. A file that is picked opens,
	// and Home.Refresh is called.
	PickFile()
	OpenFile(id string)
	OpenServer(address, name string)
}

// File is a .gooey file that the app keeps a copy of.
type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Server is a page the person added.
type Server struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

//go:embed home.gooey
var homePage []byte

// Home is the state of the home page.
type Home struct {
	phone Phone
	set   func(map[string]any) error

	mu      sync.Mutex
	servers []Server
}

// NewHome is a home page on what the phone holds. set changes the values of
// the page that shows it (browser.View.SetValues).
func NewHome(p Phone, set func(map[string]any) error) (*Home, error) {
	h := &Home{phone: p, set: set}
	if s := p.Servers(); s != "" {
		if err := json.Unmarshal([]byte(s), &h.servers); err != nil {
			return nil, fmt.Errorf("the list of servers cannot be read: %w", err)
		}
	}
	return h, nil
}

// Surface is the page as it opens.
func (h *Home) Surface() (serve.Surface, serve.Config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	vals := h.lists()
	vals["Address"], vals["Name"] = "", ""
	maps.Copy(vals, problem(""))
	return serve.Surface{ID: "home", Kind: serve.KindPage, Version: 1, Markup: homePage, Values: vals},
		serve.Config{OnCommand: h.command}
}

// Refresh shows the files as the phone holds them now.
func (h *Home) Refresh() error {
	h.mu.Lock()
	vals := h.lists()
	h.mu.Unlock()
	return h.set(vals)
}

// lists are the values that hold the servers and the files. The caller
// holds mu.
func (h *Home) lists() map[string]any {
	servers := make([]map[string]any, len(h.servers))
	for i, s := range h.servers {
		servers[i] = map[string]any{"ID": s.Address, "Name": s.Name, "Address": s.Address}
	}
	files := []map[string]any{}
	for _, f := range h.phone.Files() {
		files = append(files, map[string]any{"ID": f.ID, "Name": f.Name})
	}
	vals := map[string]any{"Servers": servers, "Files": files, "ServersNote": "", "FilesNote": ""}
	if len(servers) == 0 {
		vals["ServersNote"] = "None yet. Add the address of a server's gooey page."
	}
	if len(files) == 0 {
		vals["FilesNote"] = "None yet. A .gooey file that you open runs on this phone, with no server."
	}
	return vals
}

func (h *Home) command(_, name string, args []string) error {
	// What was wrong with the last address is no news any more.
	if err := h.set(problem("")); err != nil {
		return err
	}
	switch {
	case name == "add" && len(args) == 2:
		return h.add(args[0], args[1])
	case name == "open" && len(args) == 1:
		h.mu.Lock()
		i := slices.IndexFunc(h.servers, func(s Server) bool { return s.Address == args[0] })
		if i < 0 {
			h.mu.Unlock()
			return fmt.Errorf("no server %q", args[0])
		}
		s := h.servers[i]
		h.mu.Unlock()
		h.phone.OpenServer(s.Address, s.Name)
		return nil
	case name == "remove" && len(args) == 1:
		h.mu.Lock()
		h.servers = slices.DeleteFunc(h.servers, func(s Server) bool { return s.Address == args[0] })
		h.mu.Unlock()
		return h.save()
	case name == "pick":
		h.phone.PickFile()
		return nil
	case name == "openFile" && len(args) == 1:
		h.phone.OpenFile(args[0])
		return nil
	case name == "removeFile" && len(args) == 1:
		h.phone.RemoveFile(args[0])
		return h.Refresh()
	}
	return fmt.Errorf("no command %s with %d arguments", name, len(args))
}

// add puts a server on the list, or gives one that is on it its new name.
func (h *Home) add(typed, name string) error {
	address, err := Address(typed)
	if err != nil {
		return h.set(problem(err.Error()))
	}
	if name = strings.TrimSpace(name); name == "" {
		name = nameOf(address)
	}
	s := Server{Address: address, Name: name}
	h.mu.Lock()
	if i := slices.IndexFunc(h.servers, func(s Server) bool { return s.Address == address }); i >= 0 {
		h.servers[i] = s
	} else {
		h.servers = append(h.servers, s)
	}
	h.mu.Unlock()
	if err := h.save(); err != nil {
		return err
	}
	return h.set(map[string]any{"Address": "", "Name": ""})
}

// problem are the values that say what is wrong with an address. A fault has
// a sign beside it, so a page with nothing wrong has not the style either.
func problem(text string) map[string]any {
	style := "fault"
	if text == "" {
		style = ""
	}
	return map[string]any{"Problem": text, "ProblemStyle": style}
}

func (h *Home) save() error {
	h.mu.Lock()
	b, err := json.Marshal(h.servers)
	h.mu.Unlock()
	if err != nil {
		return err
	}
	h.phone.SaveServers(string(b))
	return h.Refresh()
}
