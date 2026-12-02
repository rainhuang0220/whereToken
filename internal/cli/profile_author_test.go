package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
)

func TestAttributeOnDoesNotTouchTheProcessHome(t *testing.T) {
	home := testhome.New(t.TempDir())
	app, out, errb := testApp([]string{"profile", "refresh", "attribute-on"})
	app.Home = home
	app.Creds = &memCreds{m: map[string]string{
		credstore.KeyDeviceToken: "wtd_1.tok",
		credstore.KeyLogin:       "ada",
	}}
	var seen string
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		seen = req.URL.Path
		if req.Header.Get("Authorization") == "" {
			t.Fatal("missing device token")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"enabled":true,"noreply":"7+ada@users.noreply.github.com"}`)),
		}, nil
	}
	if code := app.Run(); code != ExitOK {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	if seen != "/api/v1/account/commit-author" {
		t.Fatalf("path %s", seen)
	}
	if !strings.Contains(out.String(), "commit_author=on") {
		t.Fatalf("stdout %s", out.String())
	}
}
