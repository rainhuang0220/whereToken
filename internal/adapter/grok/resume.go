package grok

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ResumeLinks returns explicit same-parent continuation edges only. A
// repeated timestamp, prompt or token count alone cannot establish lineage.
func ResumeLinks(root string) map[string]string {
	out := map[string]string{}
	// Match the two levels of session directories without globbing the user's home.
	workspaces, _ := os.ReadDir(root)
	for _, ws := range workspaces {
		if !ws.IsDir() {
			continue
		}
		dir := filepath.Join(root, ws.Name())
		sessions, _ := os.ReadDir(dir)
		for _, sess := range sessions {
			if !sess.IsDir() {
				continue
			}
			base := filepath.Join(dir, sess.Name(), "subagents")
			subs, _ := os.ReadDir(base)
			members := map[string]string{}
			for _, sub := range subs {
				if !sub.IsDir() {
					continue
				}
				path := filepath.Join(base, sub.Name(), "meta.json")
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
					continue
				}
				var m struct {
					Parent   string `json:"parent_session_id"`
					Child    string `json:"child_session_id"`
					Previous string `json:"resumed_from"`
				}
				b, err := os.ReadFile(path)
				if err != nil || json.Unmarshal(b, &m) != nil || m.Parent != sess.Name() || m.Child != sub.Name() {
					continue
				}
				members[m.Child] = m.Previous
			}
			for child, prev := range members {
				if _, exists := members[prev]; exists && prev != child {
					out[child] = prev
				}
			}
		}
	}
	return out
}
