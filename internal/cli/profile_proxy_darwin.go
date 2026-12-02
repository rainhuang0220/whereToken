//go:build darwin

package cli

import "os/exec"

func readSystemProxy() string {
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	return string(out)
}
