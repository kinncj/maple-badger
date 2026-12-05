package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestServiceStatusAndDryRunInstall(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no login service on " + runtime.GOOS)
	}
	t.Setenv("HOME", t.TempDir())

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
