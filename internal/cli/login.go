package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
)

func (a *App) hostedBase() string {
	if a.LookupEnv != nil {
		if v := strings.TrimSpace(a.LookupEnv("WHERETOKEN_HOSTED_URL")); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return "https://wheretoken.plainlist.space"
}

func (a *App) credStore(home adapter.Home) credstore.Store {
	if a.Creds != nil {
		return a.Creds
	}
	return credstore.Open(filepath.Dir(community.ConfigPath(home)))
}

func (a *App) runLogin(flags Flags, home adapter.Home) int {
	base := a.hostedBase()
	label := defaultDeviceLabel(a.GOOS, a.GOARCH)
	body, _ := json.Marshal(map[string]string{
		"os":             a.GOOS,
		"arch":           a.GOARCH,
		"client_version": a.Version,
		"label":          label,
	})
	res, err := a.jsonRequest(http.MethodPost, base+"/api/v1/pair/start", body, "")
	if err != nil {
		fmt.Fprintln(a.Stderr, "pair start failed")
		return ExitFail
	}
	code, _ := res["display_code"].(string)
	secret, _ := res["device_secret"].(string)
	verify, _ := res["verification_url"].(string)
	if code == "" || secret == "" || verify == "" {
		fmt.Fprintln(a.Stderr, "pair start failed")
		return ExitFail
	}
	fmt.Fprintf(a.Stdout, "Open this URL to connect your device:\n\n%s\n\nWaiting for approval...\n", verify)
	if a.OpenURL != nil {
		_ = a.OpenURL(verify)
	} else {
		_ = openBrowser(verify)
	}
	deadline := a.Now().Add(10 * time.Minute)
	for a.Now().Before(deadline) {
		a.sleep(time.Second)
		st, err := a.jsonRequest(http.MethodPost, base+"/api/v1/pair/status", mustJSON(map[string]string{
			"display_code":  code,
			"device_secret": secret,
		}), "")
		if err != nil {
			continue
		}
		switch st["status"] {
		case "pending":
			continue
		case "denied":
			fmt.Fprintln(a.Stderr, "device pairing was rejected")
			return ExitFail
		case "expired":
			fmt.Fprintln(a.Stderr, "pairing code expired")
			return ExitFail
		case "consumed":
			fmt.Fprintln(a.Stderr, "pairing code already used. Run wheretoken login again.")
			return ExitFail
		case "approved":
			tok, _ := st["device_token"].(string)
			login, _ := st["user_login"].(string)
			dev, _ := st["device_id"].(string)
			hmacKey, _ := st["source_hmac_key"].(string)
			key, err := base64.RawURLEncoding.DecodeString(hmacKey)
			if err != nil || len(key) != 32 || !refreshLoginOK(login) || strings.TrimSpace(tok) == "" || strings.TrimSpace(dev) == "" {
				fmt.Fprintln(a.Stderr, "invalid pairing response. Run wheretoken login again.")
				return ExitFail
			}
			cs := a.credStore(home)
			if err := savePairing(cs, map[string]string{
				credstore.KeyLogin: login, credstore.KeyDeviceID: dev,
				credstore.KeyHMAC: hmacKey, credstore.KeyDeviceToken: tok,
			}); err != nil {
				fmt.Fprintln(a.Stderr, err, "Run wheretoken login again.")
				return ExitFail
			}
			fmt.Fprintf(a.Stdout, "✓ Signed in as %s\n✓ Device connected\n", login)
			if flags.NoSync {
				fmt.Fprintf(a.Stdout, "\nOpen:\n%s\n", base)
				return ExitOK
			}
			fmt.Fprintln(a.Stdout, "Syncing aggregated usage only — prompts, code and file paths are never uploaded.")
			// Use the approved tuple throughout this upload. Another login can
			// replace individual store entries between separate reads.
			scanned := a.doScan(home, flags.Quiet, flags.Offline, flags.ASCII)
			if current, err := cs.Get(credstore.KeyDeviceToken); err != nil || current != tok {
				fmt.Fprintln(a.Stderr, "Initial sync skipped. Could not confirm the same device is still signed in.")
				return ExitFail
			}
			_, sources, syncErr := a.syncResult(flags, home, scanned, tok, dev, key)
			if syncErr != nil {
				fmt.Fprintln(a.Stderr, "! Initial sync failed. Run wheretoken sync to retry.")
				return ExitFail
			}
			fmt.Fprintf(a.Stdout, "✓ Scanned local usage\n✓ Synced %d sources\n\nOpen:\n%s\n", sources, base)
			return ExitOK
		}
	}
	fmt.Fprintln(a.Stderr, "timed out waiting for approval")
	return ExitFail
}

// Keep the token last. Sync uses it as the sign-in marker. The store
// supports only individual keys, so hide that marker before replacing
// metadata and publish it only after every other key has been verified.
var pairingKeys = [...]string{credstore.KeyLogin, credstore.KeyDeviceID, credstore.KeyHMAC, credstore.KeyDeviceToken}

func readCredential(cs credstore.Store, key string) (string, error) {
	value, err := cs.Get(key)
	if errors.Is(err, credstore.ErrNotFound) {
		return "", nil
	}
	return value, err
}

func writeCredential(cs credstore.Store, key, value string) bool {
	if value == "" {
		if err := cs.Delete(key); err != nil && !errors.Is(err, credstore.ErrNotFound) {
			return false
		}
	} else if err := cs.Set(key, value); err != nil {
		return false
	}
	// A fallback store can accept a write while the primary still shadows it.
	got, err := readCredential(cs, key)
	return err == nil && got == value
}

func savePairing(cs credstore.Store, next map[string]string) error {
	old := make(map[string]string, len(pairingKeys))
	for _, k := range pairingKeys {
		v, err := readCredential(cs, k)
		if err != nil {
			return errors.New("could not read existing local credentials.")
		}
		old[k] = v
	}
	if old[credstore.KeyDeviceToken] != "" && !writeCredential(cs, credstore.KeyDeviceToken, "") {
		return errors.New("could not clear the previous device token.")
	}
	for _, k := range pairingKeys {
		if k != credstore.KeyDeviceToken && next[k] == old[k] {
			continue
		}
		if !writeCredential(cs, k, next[k]) {
			// A failed Set may itself have changed the value. Restore the
			// token only if all the old metadata is readable again.
			if !restorePairing(cs, old) {
				return errors.New("could not save credentials or restore the previous pairing.")
			}
			return errors.New("could not save local credentials.")
		}
	}
	return nil
}

func restorePairing(cs credstore.Store, old map[string]string) bool {
	if !writeCredential(cs, credstore.KeyDeviceToken, "") {
		return false
	}
	restored := true
	for _, k := range pairingKeys {
		if k == credstore.KeyDeviceToken {
			continue
		}
		got, err := readCredential(cs, k)
		if err != nil || (got != old[k] && !writeCredential(cs, k, old[k])) {
			restored = false
		}
	}
	token := old[credstore.KeyDeviceToken]
	return restored && (token == "" || writeCredential(cs, credstore.KeyDeviceToken, token))
}

func (a *App) runLogout(flags Flags, home adapter.Home) int {
	cs := a.credStore(home)
	tok, err := readCredential(cs, credstore.KeyDeviceToken)
	if err != nil {
		fmt.Fprintln(a.Stderr, "could not read device token. Retry wheretoken logout.")
		return ExitFail
	}
	if tok == "" {
		fmt.Fprintln(a.Stderr, "not logged in")
		return ExitFail
	}
	base := a.hostedBase()
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/devices/self/revoke", nil)
	if err != nil {
		fmt.Fprintln(a.Stderr, "invalid server URL. Local credentials were not deleted.")
		return ExitFail
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := a.doHTTP(req)
	if err != nil {
		fmt.Fprintln(a.Stderr, "could not revoke device on server")
		fmt.Fprintln(a.Stderr, "local credentials were not deleted; retry when online")
		return ExitFail
	}
	defer res.Body.Close()
	if (res.StatusCode < 200 || res.StatusCode >= 300) && res.StatusCode != http.StatusUnauthorized {
		fmt.Fprintf(a.Stderr, "revoke failed: HTTP %d\n", res.StatusCode)
		return ExitFail
	}
	if current, err := cs.Get(credstore.KeyDeviceToken); err != nil || current != tok {
		fmt.Fprintln(a.Stderr, "Could not confirm the same device is still signed in. Local credentials were not deleted.")
		return ExitFail
	}
	// Keep the revoked token until cleanup completes. Retrying logout
	// can then finish deletion after the server returns 401.
	for _, k := range pairingKeys {
		if !writeCredential(cs, k, "") {
			fmt.Fprintln(a.Stderr, "could not clear local credentials. Retry wheretoken logout.")
			return ExitFail
		}
	}
	fmt.Fprintln(a.Stdout, "logged out")
	return ExitOK
}

func defaultDeviceLabel(goos, arch string) string {
	switch goos {
	case "darwin":
		return "Mac"
	case "windows":
		return "Windows PC"
	case "linux":
		return "Linux"
	default:
		return goos + " " + arch
	}
}

func (a *App) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *App) doHTTP(req *http.Request) (*http.Response, error) {
	if a.HTTPDo != nil {
		return a.HTTPDo(req)
	}
	if err := refuseProductionFromTest(req); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	return client.Do(req)
}

// refuseProductionFromTest stops a unit test from dialing the public host
// when nobody set a loopback WHERETOKEN_HOSTED_URL. EOF after that dial is
// not evidence the server skipped a write.
func refuseProductionFromTest(req *http.Request) error {
	if flag.Lookup("test.v") == nil || req == nil || req.URL == nil {
		return nil
	}
	if strings.EqualFold(req.URL.Hostname(), "wheretoken.plainlist.space") {
		return errors.New("refusing to dial wheretoken.plainlist.space from a test")
	}
	return nil
}

func (a *App) jsonRequest(method, url string, body []byte, bearer string) (map[string]any, error) {
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := a.doHTTP(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func openBrowser(u string) error {
	for _, c := range [][]string{{"open", u}, {"xdg-open", u}} {
		if err := exec.Command(c[0], c[1:]...).Start(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("open browser")
}
