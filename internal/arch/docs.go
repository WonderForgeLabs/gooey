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
var block = regexp.MustCompile(`(?s)<!-- arch:([a-z]+) -->.*?<!-- /arch:([a-z]+) -->`)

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
		case "rules":
			body = ruleLists()
		case "sites":
			body = siteTable()
		case "jobs":
			body = jobTable()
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
			if len(p.ForTests) > 0 {
				if outside != "" {
					outside += "; "
				}
				outside += "only in tests: " + list(p.ForTests, "`")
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

const repo = "https://github.com/WonderForgeLabs/gooey"

func issue(n int) string { return fmt.Sprintf("[#%d](%s/issues/%d)", n, repo, n) }

var issueRef = regexp.MustCompile(`#(\d+)`)

func linkIssues(s string) string {
	return issueRef.ReplaceAllString(s, "[#$1]("+repo+"/issues/$1)")
}

func ruleLists() string {
	var b strings.Builder
	for _, t := range Topics {
		fmt.Fprintf(&b, "\n### %s\n", t.Name)
		for _, r := range t.Rules {
			fmt.Fprintf(&b, "\n**%s.** %s %s\n\n", r.Name, r.Says, linkIssues(r.Why))
			if len(r.Tests) > 0 {
				fmt.Fprintf(&b, "- Checked by %s\n", list(r.Tests, "`"))
			}
			if r.Gap != "" {
				fmt.Fprintf(&b, "- Not seen by a test: %s\n", r.Gap)
			}
			if n := len(r.Except); n > 0 {
				word := "exceptions"
				if n == 1 {
					word = "exception"
				}
				fmt.Fprintf(&b, "- %d %s, [below](#exceptions)\n", n, word)
			}
		}
	}
	b.WriteString("\n")
	return b.String()
}

func siteTable() string {
	var b strings.Builder
	for _, r := range Rules() {
		if len(r.Except) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n**%s**\n\n| Where | Why | To remove |\n|---|---|---|\n", r.Name)
		for _, e := range r.Except {
			todo := "stays"
			if e.Issue != 0 {
				todo = issue(e.Issue)
			}
			fmt.Fprintf(&b, "| `%s` in `%s` | %s | %s |\n", e.Func, e.File, upperFirst(e.Why), todo)
		}
	}
	b.WriteString("\n")
	return b.String()
}

func jobTable() string {
	var b strings.Builder
	b.WriteString("\n| Started in | What it does | Ends with | Who waits for it |\n|---|---|---|---|\n")
	for _, j := range Jobs {
		waits := upperFirst(j.Joined)
		if j.NotJoined != "" {
			if waits == "" {
				waits = "Nobody"
			}
			waits += ": " + j.NotJoined
			if j.Joined != "" {
				waits = upperFirst(j.Joined) + ". Nobody " + j.NotJoined
			}
		}
		if j.Issue != 0 {
			waits += " (" + issue(j.Issue) + ")"
		}
		fmt.Fprintf(&b, "| `%s` in `%s` | %s | %s | %s |\n", j.Func, j.File, upperFirst(j.Does), upperFirst(j.Ends), waits)
	}
	b.WriteString("\n")
	return b.String()
}
