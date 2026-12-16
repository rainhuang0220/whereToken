package grok

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResumeLinksRequireSameParent(t *testing.T) {
	root := t.TempDir()
	for id, prev := range map[string]string{"a": "", "b": "a", "c": "absent", "self": "self"} {
		dir := filepath.Join(root, "workspace", "parent", "subagents", id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(`{"parent_session_id":"parent","child_session_id":"`+id+`","resumed_from":"`+prev+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := ResumeLinks(root)
	if len(got) != 1 || got["b"] != "a" {
		t.Fatal(got)
	}
}
