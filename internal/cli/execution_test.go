package cli

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/credstore"
)

func TestCommandBoundary(t *testing.T) {
	for _, args := range [][]string{{"scan", "--explain"}, {"--explain", "doctor"}, {"doctor", "uninstall"}, {"serve", "update"}, {"scan", "rebuild"}, {"--quiet", "doctor", "--date", "2026-02-30"}, {"--quiet", "doctor", "--date", "2026-01-01", "--today"}, {"--quiet", "scan", "--date", "2026-01-01"}} {
		if f, err := Parse(args); err == nil {
			t.Errorf("accepted %v as %s", args, f.Command)
		}
	}
	for _, args := range [][]string{{"doctor", "--date", "2026-01-01"}, {"--quiet", "doctor", "--date", "2026-01-01"}, {"--date", "2026-01-01", "doctor"}} {
		f, err := Parse(args)
		if err != nil || f.Command != CommandDoctor || f.From != "2026-01-01" || f.To != f.From {
			t.Errorf("date not normalized %v: %+v %v", args, f, err)
		}
	}
}

type trackedPairing struct {
	memCreds
	reads int
}

func (p *trackedPairing) Get(k string) (string, error) { p.reads++; return p.memCreds.Get(k) }
func TestOfflinePairedDevice(t *testing.T) {
	for _, cmd := range []string{"scan", "sync", "logout"} {
		for _, env := range []bool{true, false} {
			args := []string{cmd, "--home", t.TempDir()}
			if !env {
				args = append(args, "--offline")
			}
			app, _, _ := testApp(args)
			if env {
				app.LookupEnv = func(k string) string {
					if k == "WHERETOKEN_OFFLINE" {
						return "1"
					}
					return ""
				}
			}
			pair := &trackedPairing{memCreds: memCreds{m: map[string]string{credstore.KeyDeviceToken: "fixture", credstore.KeyDeviceID: "fixture", credstore.KeyHMAC: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}}}
			app.Creds = pair
			calls := 0
			app.HTTPDo = func(*http.Request) (*http.Response, error) { calls++; return jsonRes(200, nil) }
			code := app.Run()
			if (code == ExitOK) != (cmd == "scan") || pair.reads != 0 || calls != 0 {
				t.Errorf("%s env=%t exit=%d credential reads=%d HTTP calls=%d", cmd, env, code, pair.reads, calls)
			}
		}
	}
}

func TestSubcommandFlagsAfterResolution(t *testing.T) {
	for _, args := range [][]string{
		{"--quiet", "doctor", "--yes"},
		{"cursor", "status", "--date", "2026-01-02"},
		{"--quiet", "completion", "bash", "zsh"},
		{"card", "sample.svg", "--date", "2026-01-01"},
		{"community", "status", "--dry-run"},
		{"--quiet", "doctor", "--from", "2026-11-03", "--to", "2026-11-01"},
	} {
		if f, err := Parse(args); err == nil {
			t.Errorf("accepted %q as %s", args, f.Command)
		}
	}
}
