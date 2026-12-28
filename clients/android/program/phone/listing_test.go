package phone

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

const android = "../../"

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(android + path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestTheListingFitsGooglePlay(t *testing.T) {
	for name, most := range map[string]int{"title": 30, "short-description": 80, "full-description": 4000} {
		if n := utf8.RuneCountInString(read(t, "play/en-US/"+name+".txt")); n == 0 || n > most {
			t.Errorf("%s has %d characters; Play takes 1 to %d", name, n, most)
		}
	}
}

func TestThePrivacyPolicyIsTheManifests(t *testing.T) {
	policy := read(t, "play/privacy-policy.md")
	manifest := read(t, "app/src/main/AndroidManifest.xml")
	if !regexp.MustCompile(`android:name="android\.webkit\.WebView\.MetricsOptOut"\s+android:value="true"`).MatchString(manifest) {
		t.Error("the policy says that the web view sends Google no statistics, and the manifest does not turn them off")
	}
	asked := regexp.MustCompile(`<uses-permission[^>]*android:name="android\.permission\.(\w+)"`).
		FindAllStringSubmatch(manifest, -1)
	named := regexp.MustCompile("(?m)^\\| `(\\w+)` \\|").FindAllStringSubmatch(policy, -1)
	if len(asked) == 0 || len(asked) != len(named) {
		t.Fatalf("the manifest asks for %d permissions and the policy names %d", len(asked), len(named))
	}
	for _, p := range asked {
		if !strings.Contains(policy, "| `"+p[1]+"` |") {
			t.Errorf("the policy does not name %s", p[1])
		}
	}
}
