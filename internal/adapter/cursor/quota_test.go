package cursor

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuotasSeparateUnavailableAndZero(t *testing.T) {
	var invalid atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if invalid.Load() {
			fmt.Fprint(w, `{"usagePercent":-5}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "GetCurrentPeriodUsage") {
			fmt.Fprint(w, `{"planUsage":{"totalPercentUsed":60.5}}`)
		} else {
			fmt.Fprint(w, `{"usagePercent":0}`)
		}
	}))
	defer srv.Close()
	got := map[string]float64{}
	ad := Adapter{HTTP: srv.Client(), APIBase: srv.URL, AccountOnly: true, ObserveQuota: func(k string, v float64, _ time.Time) { got[k] = v }}
	ad.collectQuota(fakeJWT)
	if len(got) != 2 || got[PlanQuotaMeta] != 60.5 || got[BotQuotaMeta] != 0 {
		t.Fatal(got)
	}
	clear(got)
	invalid.Store(true)
	ad.collectQuota(fakeJWT)
	if len(got) != 0 {
		t.Fatal("invalid response produced a quota")
	}
}
