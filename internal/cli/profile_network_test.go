package cli

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

type interruptedProfileBody struct{}

func (interruptedProfileBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestRetryInterruptedProfileRead(t *testing.T) {
	for _, failure := range []string{"timeout", "truncated", "bad-response", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			app, _, _ := testApp(nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			app.HTTPDo = func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet {
					t.Fatal("retried write")
				}
				if calls == 1 {
					switch failure {
					case "timeout":
						return nil, context.DeadlineExceeded
					case "truncated":
						return &http.Response{StatusCode: 200, Body: io.NopCloser(interruptedProfileBody{})}, nil
					case "bad-response":
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
					case "canceled":
						cancel()
						return nil, context.DeadlineExceeded
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data_revision":"fixture"}`))}, nil
			}
			view, err := (projectionClient{app: app, login: "test"}).Fetch(ctx)
			switch failure {
			case "bad-response":
				if !errors.Is(err, publicprofile.ErrRefreshResponse) || calls != 1 {
					t.Fatal(err, calls)
				}
			case "canceled":
				if err == nil || calls != 1 {
					t.Fatal(err, calls)
				}
			default:
				if err != nil || calls != 2 || !view.Found {
					t.Fatal(err, calls)
				}
			}
		})
	}
}

func TestProfileReadFailureLabels(t *testing.T) {
	for category, cause := range map[string]error{
		"NETWORK_DNS":       &net.DNSError{Name: "private"},
		"NETWORK_PROXY":     errors.New("proxyconnect private"),
		"FETCH_TIMEOUT":     context.DeadlineExceeded,
		"NETWORK_TRUNCATED": io.ErrUnexpectedEOF,
		"PROFILE_RESPONSE":  publicprofile.ErrRefreshResponse,
	} {
		app, _, _ := testApp(nil)
		app.HTTPDo = func(*http.Request) (*http.Response, error) { return nil, cause }
		got := publicprofile.ApplyRefresh(context.Background(), publicprofile.Snapshot{}, time.Now(), false, projectionClient{app: app, login: "test"})
		if got.FailureCategory != category {
			t.Fatalf("want %s got %s", category, got.FailureCategory)
		}
	}
}
