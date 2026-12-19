package vsctask

import (
	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"os"
	"path/filepath"
	"testing"
)

func TestTruncatedArrayKeepsLastCompleteCheckpoint(t *testing.T) {
	for _, src := range []string{"cline", "roo", "kilo"} {
		t.Run(src, func(t *testing.T) {
			d := t.TempDir()
			s, err := index.Open(filepath.Join(d, "idx.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			defer index.Use(s)()
			p := filepath.Join(d, "ui_messages.json")
			const item = `{"type":"say","say":"api_req_started","text":"{\"tokensIn\":3}"}`
			opt := Options{SourceID: src, Says: map[string]bool{"api_req_started": true}}
			for i, body := range []string{"[" + item + "," + item + "]", "[" + item, "[" + item + ",{", "[" + item + "]bad", "["} {
				if err := os.WriteFile(p, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				var count int
				err := parseMessages(p, "s", adapter.SourceRoot{}, opt, func(e event.UsageEvent) { count++ })
				if (err == nil) != (i == 0) || count != 2 {
					t.Fatalf("case %d: count=%d err=%v", i, count, err)
				}
			}
		})
	}
}
