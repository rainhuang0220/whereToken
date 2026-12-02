package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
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

func TestInstallFreshnessScriptsIgnoresAPathOutsideTheProfileHome(t *testing.T) {
	home := testhome.New(t.TempDir())
	base := filepath.Dir(filepath.Dir(home.XDGConfig("wheretoken")))
	outside := filepath.Join(t.TempDir(), "freshness-alert.sh")
	if err := os.WriteFile(outside, []byte("original-watchdog"), 0o755); err != nil {
		t.Fatal(err)
	}
	plistDir := filepath.Join(base, "Library", "LaunchAgents")
	if err := os.MkdirAll(plistDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>ProgramArguments</key>
<array>
<string>/bin/bash</string>
<string>` + outside + `</string>
</array>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(plistDir, "io.github.rainhuang0220.wheretoken.profile-freshness.plist"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installFreshnessScripts(home); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original-watchdog" {
		t.Fatal("installer wrote a script outside the profile home")
	}
}
