package credstore

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const keychainService = "whereToken"

type cmdStore struct {
	service string
	run     func(args []string) (string, error)
}

func (k *cmdStore) account(key string) string {
	return "hosted." + key
}

func (k *cmdStore) Get(key string) (string, error) {
	out, err := k.run([]string{"find-generic-password", "-s", k.service, "-a", k.account(key), "-w"})
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(out)
	if v == "" {
		return "", errUnavailable
	}
	return v, nil
}

func (k *cmdStore) Set(key, value string) error {
	_, err := k.run([]string{"add-generic-password", "-U", "-s", k.service, "-a", k.account(key), "-w", value})
	return err
}

func (k *cmdStore) Delete(key string) error {
	_, err := k.run([]string{"delete-generic-password", "-s", k.service, "-a", k.account(key)})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// security -i reads one command from stdin. All service, key and value
// arguments are fixed identifiers, UUIDs or URL-safe encoded values. Reject
// anything the command reader could interpret as quoting or another word.
func securityInvocation(args []string) ([]string, string, error) {
	if len(args) == 0 || args[0] != "add-generic-password" {
		return args, "", nil
	}
	for _, word := range args {
		if word == "" {
			return nil, "", errUnavailable
		}
		for _, c := range word {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' || c == '=') {
				return nil, "", errUnavailable
			}
		}
	}
	line := strings.Join(args, " ") + "\n"
	if len(line) > 1023 {
		return nil, "", errUnavailable
	}
	return []string{"-i"}, line, nil
}

func runSecurity(args []string) (string, error) {
	argv, input, err := securityInvocation(args)
	if err != nil {
		return "", err
	}
	// Never send a secret to a program shadowing the system executable.
	const systemSecurity = "/usr/bin/security"
	if path, err := exec.LookPath("security"); err != nil || path != systemSecurity {
		return "", errUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, systemSecurity, argv...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		// security reports errSecItemNotFound (-25300) as exit status 44.
		if errors.As(err, &ee) && ee.ExitCode() == 44 {
			return "", ErrNotFound
		}
		return "", err
	}
	return string(out), nil
}

func osBackend() Store {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return &cmdStore{service: keychainService, run: runSecurity}
}

type chain struct {
	os, file Store
}

func (c *chain) Get(key string) (string, error) {
	if c.os != nil {
		if v, err := c.os.Get(key); !errors.Is(err, ErrNotFound) {
			return v, err
		}
	}
	return c.file.Get(key)
}

func (c *chain) Set(key, value string) error {
	if c.os != nil {
		if err := c.os.Set(key, value); err != nil {
			return err
		}
		return c.file.Delete(key)
	}
	return c.file.Set(key, value)
}

func (c *chain) Delete(key string) error {
	if c.os != nil {
		if err := c.os.Delete(key); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return c.file.Delete(key)
}
