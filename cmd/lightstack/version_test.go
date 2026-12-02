package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// captureStdout runs fn while capturing what it writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	defer r.Close()

	fn()

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestSubcommandsAnswerVersion pins the P3 finding of the PR #103 review:
// `lightstack migrate --version` exited 2 with "flag provided but not defined"
// while the top-level binary answered. Every subcommand now prints the same
// stamped string and exits 0, before loading any config or database.
func TestSubcommandsAnswerVersion(t *testing.T) {
	old := Version
	Version = "v0.7.0-test"
	t.Cleanup(func() { Version = old })

	for _, tc := range []struct {
		name string
		run  func() int
	}{
		{"migrate", func() int { return runMigrate([]string{"--version"}) }},
		{"migrate single dash", func() int { return runMigrate([]string{"-version"}) }},
		{"console-tokens", func() int { return runConsoleTokens([]string{"--version"}) }},
		{"healthcheck", func() int { return runHealthcheck([]string{"--version"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var code int
			out := captureStdout(t, func() { code = tc.run() })
			if code != 0 {
				t.Errorf("%s --version exit code = %d; want 0", tc.name, code)
			}
			if got := strings.TrimSpace(out); got != Version {
				t.Errorf("%s --version printed %q; want %q", tc.name, got, Version)
			}
		})
	}
}
