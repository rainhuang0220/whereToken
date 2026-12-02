package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedFreshnessScriptsMatchTheRepo(t *testing.T) {
	root := filepath.Join("..", "..", "scripts")
	for _, name := range []string{"freshness-alert.sh", "freshness_classify.py"} {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		want := freshnessAlertScript
		if name != "freshness-alert.sh" {
			want = freshnessClassifyScript
		}
		if string(got) != want {
			t.Fatalf("%s drifted from the embedded watchdog", name)
		}
	}
	if !strings.Contains(freshnessAlertScript, "lookup_failed") {
		t.Fatal("watchdog can treat an empty GitHub response as success")
	}
}
