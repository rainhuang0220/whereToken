package cli

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/adapter"
)

//go:embed freshness_assets/freshness-alert.sh
var freshnessAlertScript string

//go:embed freshness_assets/freshness_classify.py
var freshnessClassifyScript string

// installFreshnessScripts replaces an already installed watchdog with the
// script shipped in this binary. It does not create a launchd job.
func installFreshnessScripts(home adapter.Home) error {
	base := filepath.Dir(filepath.Dir(home.XDGConfig("wheretoken")))
	script := installedFreshnessScript(base)
	if script == "" {
		return nil
	}
	dir := filepath.Dir(script)
	if err := os.WriteFile(script, []byte(freshnessAlertScript), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "freshness_classify.py"), []byte(freshnessClassifyScript), 0o755)
}

func installedFreshnessScript(home string) string {
	if home == "" || home == string(filepath.Separator) {
		return ""
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", "io.github.rainhuang0220.wheretoken.profile-freshness.plist")
	if raw, err := os.ReadFile(plist); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "<string>") && strings.HasSuffix(line, "freshness-alert.sh</string>") {
				path := strings.TrimSuffix(strings.TrimPrefix(line, "<string>"), "</string>")
				if pathInside(home, path) {
					return path
				}
			}
		}
	}
	fallback := filepath.Join(home, ".local", "lib", "wheretoken", "freshness-alert.sh")
	if pathInside(home, fallback) {
		if _, err := os.Stat(fallback); err == nil {
			return fallback
		}
	}
	return ""
}

func pathInside(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
