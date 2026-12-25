package markup

import (
	"fmt"
	"io/fs"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PackageDecl is one <Package> entry of a page's <Gooey.Packages>
// (docs/specs/2026-12-21-gooey-packs-wasm.md §6.1), as written.
type PackageDecl struct {
	// ID is the xmlns value that names the package.
	ID string
	// Mode is "native" or "wasm"; "native" when the entry omits it.
	Mode string
	// Source and Digest are a wasm entry's file, or its gooey:// URL as
	// written, and its sha256; empty for a native entry.
	Source, Digest string
}

// Packages reads the <Gooey.Packages> block of src: one PackageDecl per
// <Package>, in document order, applying every rule of the spec's §6.1
// that needs no registry. It builds nothing and needs no Context, the
// same shape as Declarations. A document with no block gives nil.
func Packages(src []byte) ([]PackageDecl, error) {
	doc, err := parseDocument(src)
	if err != nil {
		return nil, err
	}
	return readPackages(doc.pkgs, doc.ns)
}

// PackagesStrict is whether src's <Gooey.Packages> says Strict="true": the
// page asks the host to hold its packages to strict mode
// (docs/specs/2026-12-24-gooey-pack-grants.md §6). It applies the rules
// Packages does, and false means only that the page does not ask.
func PackagesStrict(src []byte) (bool, error) {
	doc, err := parseDocument(src)
	if err != nil {
		return false, err
	}
	if _, err := readPackages(doc.pkgs, doc.ns); err != nil {
		return false, err
	}
	return doc.pkgs.Attrs["Strict"] == "true", nil
}

// PackageWant is one <Want> of a wasm <Package>: something the page asks
// that the package be allowed. It grants nothing. The host asks the person
// who opened the page
// (docs/specs/2026-12-24-gooey-pack-grants.md §5).
type PackageWant struct {
	// ID and Digest are the package's, as its <Package> declares them.
	ID, Digest string
	// Access is what it asks for, as written: "fs:docs". What that may
	// say is the host's to judge; only it knows the capabilities.
	Access string
}

// PackageWants reads the <Want> elements of src's <Gooey.Packages>, in
// document order, applying the rules Packages does. A page that asks for
// nothing gives nil.
func PackageWants(src []byte) ([]PackageWant, error) {
	doc, err := parseDocument(src)
	if err != nil {
		return nil, err
	}
	decls, err := readPackages(doc.pkgs, doc.ns)
	if err != nil {
		return nil, err
	}
	var wants []PackageWant
	for i, d := range decls {
		for _, w := range doc.pkgs.Children[i].Children {
			wants = append(wants, PackageWant{ID: d.ID, Digest: d.Digest, Access: w.Attrs["Access"]})
		}
	}
	return wants, nil
}

// errPackagesInControl is the refusal of a block in a control or include
// file (usercontrol.go): the block belongs to the page alone.
const errPackagesInControl = "markup: <Gooey.Packages> belongs to the page; a control or include may not declare packages"

// packageAttrs are the attributes a <Package> accepts.
var packageAttrs = map[string]bool{"Id": true, "Mode": true, "Source": true, "Digest": true}

// laterModes are the modes the spec names for a later milestone; each
// gets its own message, so an author learns the mode is planned.
var laterModes = map[string]bool{"http": true, "serve": true, "temporal": true}

// reservedPrefixes are the Id prefixes of this host's native packages: a
// wasm Id may not contain one (the spec's Ruling 2, static half; see
// reserved).
var reservedPrefixes = []string{"gooey.dev/handlers/", "wonderforge.io/gooey/"}

var (
	sourceScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
	sha256Digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

	dnsLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	portNumber = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
	repository = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
	ipv4Label  = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})$`)
	ipv4Like   = regexp.MustCompile(`^([0-9]+|0[xX][0-9a-fA-F]*)$`)
)

const remoteScheme = "gooey://"

// readPackages applies the rules of spec §6.1 that need no registry to
// the root's Packages slot. The zero Element, a page with no block, gives
// nil. ns is the document's xmlns table, which every Id must appear in.
//
// The checks run in the spec's §6.2 row order (Ruling 7): when the block
// or one entry has several faults, the error is the first in that order.
// The entries are read in document order.
func readPackages(slot Element, ns map[string]string) ([]PackageDecl, error) {
	if slot.Name == "" {
		return nil, nil
	}
	if err := checkPackagesBlock(slot); err != nil {
		return nil, err
	}
	named := map[string]bool{}
	for _, uri := range ns {
		named[uri] = true
	}
	var out []PackageDecl
	seen := map[string]bool{}
	for _, c := range slot.Children {
		d, err := readPackage(c, seen, named)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// checkPackagesBlock applies the block's own rules, the first rows of
// §6.2: no attribute but Strict, <Package> children only, no text. A control file
// runs them too (usercontrol.go), because they come before the row that
// refuses the block in a control.
func checkPackagesBlock(slot Element) error {
	for _, name := range sortedKeys(slot.Attrs) {
		if name != "Strict" {
			return fmt.Errorf("markup: <Gooey.Packages> takes no attribute but Strict in this version, got %s; list each package in a <Package> element", name)
		}
		if v := slot.Attrs[name]; v != "true" {
			return fmt.Errorf(`markup: <Gooey.Packages Strict="%s">: a page can only turn strict mode on, with Strict="true"`, v)
		}
	}
	for _, c := range slot.Children {
		if c.Name != "Package" {
			return fmt.Errorf("markup: <Gooey.Packages> holds <Package> elements only, got <%s>", c.Name)
		}
	}
	// The text is reported trimmed: the whitespace around it is what the
	// block allows, so it is not part of the fault.
	if text := strings.TrimSpace(slot.Text); text != "" {
		return fmt.Errorf("markup: <Gooey.Packages> holds <Package> elements only, got text %q", text)
	}
	return nil
}

// readPackage reads one <Package> element, in §6.2's row order. seen is
// the Ids of the entries before it, and named the URIs the document's
// xmlns: declarations give.
func readPackage(e Element, seen, named map[string]bool) (PackageDecl, error) {
	id := e.Attrs["Id"]
	if id == "" {
		return PackageDecl{}, fmt.Errorf("markup: <Package> needs an Id")
	}
	if seen[id] {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> is declared twice", id)
	}
	seen[id] = true
	if !named[id] {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> is declared, but no xmlns: in this document names it", id)
	}
	mode, ok := e.Attrs["Mode"]
	if !ok {
		mode = "native"
	}
	switch {
	case mode == "native", mode == "wasm":
	case laterModes[mode]:
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q Mode=%q>: mode %s is not supported yet; this version runs native and wasm packages", id, mode, mode)
	default:
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q Mode=%q>: the modes are native and wasm", id, mode)
	}
	for _, name := range sortedKeys(e.Attrs) {
		if !packageAttrs[name] {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> does not accept the attribute %s", id, name)
		}
	}
	for _, c := range e.Children {
		if c.Name != "Want" {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> holds <Want> elements only, got <%s>", id, c.Name)
		}
	}
	if props := sortedKeys(e.Props); len(props) > 0 {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> holds <Want> elements only, got <%s>", id, e.Props[props[0]].Name)
	}
	if strings.TrimSpace(e.Text) != "" {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> takes no text", id)
	}
	for _, name := range sortedKeys(e.Attrs) {
		if strings.Contains(e.Attrs[name], "{{") {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q> %s is read once, at load, and must be a literal", id, name)
		}
	}
	for _, w := range e.Children {
		if err := checkWant(id, mode, w); err != nil {
			return PackageDecl{}, err
		}
	}
	source, hasSource := e.Attrs["Source"]
	digest, hasDigest := e.Attrs["Digest"]
	if mode == "native" {
		if hasSource || hasDigest {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q Mode=\"native\"> takes no Source or Digest: a native package is the host's own", id)
		}
		return PackageDecl{ID: id, Mode: mode}, nil
	}
	if !hasSource || !hasDigest {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q Mode=\"wasm\"> needs Source and Digest", id)
	}
	if reserved(id) {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q Mode=\"wasm\">: %q is a native package of this host; a WASM package needs an Id of its own", id, id)
	}
	if rest, ok := strings.CutPrefix(source, remoteScheme); ok {
		if reason := remoteSourceReason(rest); reason != "" {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q>: Source %q: a gooey:// Source is gooey://<host>[:<port>]/<name>: %s", id, source, reason)
		}
		if !sha256Digest.MatchString(digest) {
			return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q>: Digest %q must be sha256: and 64 lowercase hex digits", id, digest)
		}
		return PackageDecl{ID: id, Mode: mode, Source: source, Digest: digest}, nil
	}
	if sourceScheme.MatchString(source) {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q>: Source %q: only a file beside the document or a gooey:// URL is supported in this version", id, source)
	}
	if !fs.ValidPath(source) || source == "." {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q>: Source %q must be a path relative to the document's directory, with no \"..\"", id, source)
	}
	if !sha256Digest.MatchString(digest) {
		return PackageDecl{}, fmt.Errorf("markup: <Package Id=%q>: Digest %q must be sha256: and 64 lowercase hex digits", id, digest)
	}
	return PackageDecl{ID: id, Mode: mode, Source: source, Digest: digest}, nil
}

// checkWant applies the rules of one <Want> of the package id.
func checkWant(id, mode string, e Element) error {
	for _, name := range sortedKeys(e.Attrs) {
		if name != "Access" {
			return fmt.Errorf("markup: <Package Id=%q>: <Want> takes Access only, got %s", id, name)
		}
	}
	access := e.Attrs["Access"]
	switch {
	case access == "":
		return fmt.Errorf("markup: <Package Id=%q>: <Want> needs an Access, as in Access=\"fs:docs\"", id)
	case strings.Contains(access, "{{"):
		return fmt.Errorf("markup: <Package Id=%q>: a <Want>'s Access is read once, before the page opens, and must be a literal", id)
	case len(e.Children) > 0 || len(e.Props) > 0 || strings.TrimSpace(e.Text) != "":
		return fmt.Errorf("markup: <Package Id=%q>: <Want> takes no content", id)
	case mode == "native":
		return fmt.Errorf("markup: <Package Id=%q Mode=\"native\"> takes no <Want>: a native package is the host's own", id)
	}
	return nil
}

// remoteSourceReason checks the text after gooey:// against the first
// applicable rule of docs/specs/2026-12-21-gooey-packs-wasm.md §6.2's
// gooey:// row, in that order, and returns its reason; empty when the
// text is good. markup/testdata/gooey-sources.json holds the cases.
func remoteSourceReason(rest string) string {
	authority, path, _ := strings.Cut(rest, "/")
	if strings.ContainsAny(rest, "?#") || strings.Contains(authority, "@") {
		return "it takes no user, query or fragment"
	}
	host, tail, bracketed := authority, "", false
	if strings.HasPrefix(authority, "[") {
		if i := strings.IndexByte(authority, ']'); i >= 0 && (i+1 == len(authority) || authority[i+1] == ':') {
			host, tail, bracketed = authority[:i+1], authority[i+1:], true
		}
	} else if i := strings.IndexByte(authority, ':'); i >= 0 {
		host, tail = authority[:i], authority[i:]
	}
	if !goodRemoteHost(host, bracketed) {
		return fmt.Sprintf("host %q is not a lowercase DNS name or an IP address", host)
	}
	if tail != "" {
		port := tail[1:]
		if n, _ := strconv.Atoi(port); !portNumber.MatchString(port) || n > 65535 {
			return fmt.Sprintf("port %q is not a number from 1 to 65535", port)
		}
	}
	if strings.ContainsAny(path, "@:") {
		return "it takes no tag or digest; the Digest attribute pins the pack"
	}
	if !repository.MatchString(path) {
		return fmt.Sprintf(`repository %q is not lowercase segments of letters and digits joined by "/", with ".", "_" or "-" inside a segment`, path)
	}
	if len(path) > 255 || strings.Count(path, "/") >= 16 {
		return fmt.Sprintf("repository %q is longer than 255 bytes or 16 segments", path)
	}
	return ""
}

// goodRemoteHost reports whether host, brackets included when
// bracketed, is a lowercase DNS name of at most 253 bytes or a bracketed
// IPv6 address with no zone. A DNS name a URL parser would read as an
// IPv4 address (its last label all digits, or 0x and hex digits) must be
// a canonical dotted quad (Ruling 6).
func goodRemoteHost(host string, bracketed bool) bool {
	if bracketed {
		a, err := netip.ParseAddr(host[1 : len(host)-1])
		return err == nil && a.Is6() && a.Zone() == ""
	}
	if host == "" || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return false
		}
	}
	if !ipv4Like.MatchString(labels[len(labels)-1]) {
		return true
	}
	if len(labels) != 4 {
		return false
	}
	for _, l := range labels {
		if n, _ := strconv.Atoi(l); !ipv4Label.MatchString(l) || n > 255 {
			return false
		}
	}
	return true
}

// reserved reports whether id, with its case folded, contains a reserved
// prefix anywhere (Rulings 8 and 9). A scheme, a user part or a mirror
// path in front of a trusted pack's Id still reads as that pack, so
// Gooey.dev/handlers/str, https://u@gooey.dev/handlers/str and
// acme:mirror/gooey.dev/handlers/str are refused like
// gooey.dev/handlers/str.
func reserved(id string) bool {
	id = strings.ToLower(id)
	for _, p := range reservedPrefixes {
		if strings.Contains(id, p) {
			return true
		}
	}
	return false
}

// checkPagePackages is the page's half of spec §6.1, which Build and
// Load run before the page builds: the rules readPackages applies, then
// each native entry against both provider registries, and each wasm
// entry against Context.LoadedPackages, which must hold its Id with the
// same Source and Digest (the spec's Ruling 6). A provider for an Id in
// Context.LoadedPackages is a WASM package's, not a native one, so a
// native entry with that Id is refused.
func (d *document) checkPagePackages(ctx *Context) error {
	decls, err := readPackages(d.pkgs, d.ns)
	if err != nil {
		return err
	}
	for _, p := range decls {
		if p.Mode == "native" {
			_, values := lookupValueProvider(p.ID)
			_, handlers := lookupProvider(p.ID)
			_, wasm := ctx.LoadedPackages[p.ID]
			if wasm || (!values && !handlers) {
				return fmt.Errorf("markup: <Package Id=%q Mode=\"native\">: this host has no native package %q", p.ID, p.ID)
			}
			continue
		}
		first, ok := ctx.LoadedPackages[p.ID]
		if !ok {
			return fmt.Errorf("markup: <Package Id=%q Mode=\"wasm\">: this host does not load WASM packages", p.ID)
		}
		if first.Source != p.Source || first.Digest != p.Digest {
			return fmt.Errorf("markup: <Package Id=%q Mode=\"wasm\">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them", p.ID)
		}
	}
	return nil
}

// sortedKeys returns m's keys in order, so the first error among several
// does not depend on map iteration.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
