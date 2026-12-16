package qoder

import (
	"fmt"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQoderMeasurements(t *testing.T) {
	home := testhome.New(t.TempDir())
	root := filepath.Join(home.DotDir("qoder"), "projects", "work")
	sub := filepath.Join(root, "session", "subagents")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../../testdata/adapters/qoder/usage.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(root, "a.jsonl"), filepath.Join(sub, "agent.jsonl")} {
		if err := os.WriteFile(p, append([]byte("{bad-line\n"), fixture...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "auth.json"), []byte("sk-neighbor"), 0600); err != nil {
		t.Fatal(err)
	}
	ad := Adapter{}
	rs := ad.Discover(home)
	if len(rs) != 1 {
		t.Fatal(rs)
	}
	var got []event.UsageEvent
	if err := ad.Parse(rs[0], func(e event.UsageEvent) { got = append(got, e) }, nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Quality != event.QualityDegraded || *got[0].QoderCredits != 1.25 || got[1].Miss+got[1].Output+got[1].CacheRead+got[1].CacheCreate != 46 || got[0].Timestamp.Day() != 7 || strings.Contains(fmt.Sprint(got), "sk-neighbor") {
		t.Fatal(got)
	}
}
