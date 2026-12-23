package web_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/hosts/player/web"
)

func client(asked *string, answers ...[]string) *http.Client {
	h := web.Host{
		Start: func(r string) uint32 { *asked = r; return 7 },
		Take: func(id uint32) []string {
			if id != 7 || len(answers) == 0 {
				return []string{`{"error":"no such request"}`}
			}
			a := answers[0]
			answers = answers[1:]
			return a
		},
	}
	return &http.Client{Transport: &web.Transport{Host: h, Hosts: []string{"api.example.com"}}}
}

func TestARequestWaitsForItsAnswer(t *testing.T) {
	var asked string
	resp, err := client(&asked, nil, nil, []string{`{"status":404,"body":"none"}`}).Get("https://api.example.com/p?q=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 404 || resp.Status != "404 Not Found" || string(body) != "none" {
		t.Errorf("got %s %q", resp.Status, body)
	}
	if want := `{"hosts":["api.example.com"],"url":"https://api.example.com/p?q=1"}`; asked != want {
		t.Errorf("asked %s, want %s", asked, want)
	}
}

func TestAnErrorAnswerIsTheError(t *testing.T) {
	var asked string
	_, err := client(&asked, []string{`{"error":"x is on a private network"}`}).Get("https://x/")
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Errorf("err = %v", err)
	}
	if _, err := client(&asked).Post("https://x/", "text/plain", strings.NewReader("a")); err == nil || !strings.Contains(err.Error(), "GET requests only") {
		t.Errorf("a POST: err = %v", err)
	}
}
