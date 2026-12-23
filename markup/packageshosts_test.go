package markup

import (
	"fmt"
	"strings"
	"testing"
)

// Hosts is read on the net namespace's entry, and on no other.
func TestPackageHosts(t *testing.T) {
	page := func(id, hosts string) []byte {
		return fmt.Appendf(nil, `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:n=%q>
  <Gooey.Packages><Package Id=%q Hosts=%q/></Gooey.Packages><Text>x</Text></Gooey>`, id, id, hosts)
	}
	got, err := Packages(page(netID, " api.example.com  localhost:8080 "))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Hosts != "api.example.com localhost:8080" {
		t.Errorf("Packages = %+v", got)
	}
	for _, c := range []struct{ id, hosts, want string }{
		{"gooey.dev/handlers/fs", "a.com", "takes no Hosts"},
		{netID, "https://a.com", "no scheme or path"},
		{netID, "a.com/x", "no scheme or path"},
		{netID, "*.a.com", "no scheme or path"},
		{netID, "u@a.com", "no scheme or path"},
		{netID, "{{.Where}}", "must be a literal"},
	} {
		if _, err := Packages(page(c.id, c.hosts)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Hosts=%q on %s: err = %v, want %q", c.hosts, c.id, err, c.want)
		}
	}
}
