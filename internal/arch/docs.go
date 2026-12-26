package arch

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A page in docs holds written parts between two comments:
//
//	<!-- arch:parts -->
//	(written by go test ./internal/arch -update)
//	<!-- /arch:parts -->
var block = regexp.MustCompile(`(?s)<!-- arch:([a-z]+) -->\n.*?<!-- /arch:([a-z]+) -->`)

var openers = regexp.MustCompile(`<!-- /?arch:[a-z]+ -->`)

// Fill writes each block of doc again from the map.
func Fill(doc string, parts []Part) (string, error) {
	var err error
	out := block.ReplaceAllStringFunc(doc, func(s string) string {
		m := block.FindStringSubmatch(s)
		if m[1] != m[2] {
			err = fmt.Errorf("the block arch:%s closes as arch:%s", m[1], m[2])
			return s
		}
		body := ""
		switch m[1] {
		case "map":
			body = mapDiagram(parts)
		case "parts":
			body = partTables(parts)
		case "exceptions":
			body = exceptionTable(parts)
		default:
			err = fmt.Errorf("there is no block arch:%s", m[1])
			return s
		}
		return fmt.Sprintf("<!-- arch:%s -->\n%s<!-- /arch:%s -->", m[1], body, m[1])
	})
	if n, pairs := len(openers.FindAllString(doc, -1)), len(block.FindAllString(doc, -1)); err == nil && n != 2*pairs {
		err = fmt.Errorf("%d arch comments make %d blocks, so one is not closed", n, pairs)
	}
	return out, err
}

// onDiagram are the parts the diagram draws. Programs import everything and
// this package imports nothing, so neither says anything there.
func onDiagram(p Part) bool { return p.Layer != Programs && p.Name != "arch" }

// node is a part's id in the diagram.
func node(part string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r
		}
		return '_'
	}, part)
}

// mapDiagram draws the parts by layer. It leaves out an arrow that a longer
// way round already implies: markup uses core through components as well as by
// itself, and one path is enough to read. A dashed arrow is an exception, which
// one package of the part has and the others do not.
func mapDiagram(parts []Part) string {
	uses := map[string][]string{}
	for _, p := range parts {
		uses[p.Name] = p.Uses
	}
	var reaches func(from, to string) bool
	reaches = func(from, to string) bool {
		return slices.ContainsFunc(uses[from], func(u string) bool { return u == to || reaches(u, to) })
	}

	var b strings.Builder
	b.WriteString("```mermaid\nflowchart TB\n")
	for _, row := range slices.Backward(Layers) {
		var nodes []string
		for _, p := range parts {
			if p.Layer == row.Layer && onDiagram(p) {
				nodes = append(nodes, fmt.Sprintf("    %s[%q]\n", node(p.Name), p.Name))
			}
		}
		if len(nodes) > 0 {
			fmt.Fprintf(&b, "  subgraph layer%d[%q]\n%s  end\n", int(row.Layer), row.Name, strings.Join(nodes, ""))
		}
	}
	for _, p := range parts {
		if !onDiagram(p) {
			continue
		}
		for _, u := range p.Uses {
			implied := slices.ContainsFunc(p.Uses, func(v string) bool { return v != u && reaches(v, u) })
			if !implied {
				fmt.Fprintf(&b, "  %s --> %s\n", node(p.Name), node(u))
			}
		}
		for _, e := range p.Only {
			isPart := slices.ContainsFunc(parts, func(q Part) bool { return q.Name == e.Import })
			if isPart && !reaches(p.Name, e.Import) {
				fmt.Fprintf(&b, "  %s -.-> %s\n", node(p.Name), node(e.Import))
			}
		}
	}
	b.WriteString("```\n")
	return b.String()
}

func partTables(parts []Part) string {
	var b strings.Builder
	for _, row := range slices.Backward(Layers) {
		fmt.Fprintf(&b, "\n### %s\n\n%s.\n\n", row.Name, upperFirst(row.What))
		b.WriteString("| Part | What it is | Folders | May import | From outside | Reaches |\n")
		b.WriteString("|---|---|---|---|---|---|\n")
		for _, p := range parts {
			if p.Layer != row.Layer {
				continue
			}
			uses := list(p.Uses, "")
			if p.Layer == Programs {
				uses = "everything"
			}
			outside := list(p.ThirdParty, "`")
			if len(p.TestThirdParty) > 0 {
				if outside != "" {
					outside += "; "
				}
				outside += "only in tests: " + list(p.TestThirdParty, "`")
			}
			fmt.Fprintf(&b, "| **%s** | %s | %s | %s | %s | %s |\n", p.Name, upperFirst(p.What),
				list(p.Dirs, "`"), uses, outside, list(p.Powers, "`"))
		}
	}
	b.WriteString("\n")
	return b.String()
}

func exceptionTable(parts []Part) string {
	var b strings.Builder
	b.WriteString("\n| Package | May also import | Why |\n|---|---|---|\n")
	for _, p := range parts {
		for _, e := range p.Only {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", e.Dir, e.Import, upperFirst(e.Why))
		}
	}
	b.WriteString("\n")
	return b.String()
}

func list(items []string, quote string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = quote + s + quote
	}
	return strings.Join(quoted, ", ")
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
