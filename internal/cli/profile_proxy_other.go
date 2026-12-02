//go:build !darwin

package cli

func readSystemProxy() string { return "" }
