package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServiceStatusAndDryRunInstall(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no login service on " + runtime.GOOS)
	}
	t.Setenv("HOME", t.TempDir())
	// Never ask the real service manager: it may know the developer's own service.
	bin := t.TempDir()
	for _, name := range []string{"systemctl", "launchctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	var out bytes.Buffer
	if err := serviceCmd([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Not installed") {
		t.Fatalf("status: %q", out.String())
	}

	out.Reset()
	if err := serviceCmd([]string{"install", "--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Would write", "serve", "--open=false"} {
		if !strings.Contains(got, want) {
			t.Fatalf("dry run lacks %q:\n%s", want, got)
		}
	}

	out.Reset()
	if err := serviceCmd([]string{"restart"}, &out); err == nil || !strings.Contains(err.Error(), "no login service") {
		t.Fatalf("restart without a service: %v", err)
	}
	if err := serviceCmd([]string{"bogus"}, &out); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("unknown subcommand: %v", err)
	}
}
