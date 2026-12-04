package badge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAppInstallsSourceAndIcon(t *testing.T) {
	vol := t.TempDir()
	if err := writeApp(vol, []byte("print('hi')\n"), []byte("\x89PNG")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"__init__.py": "print('hi')\n", "icon.png": "\x89PNG"} {
		got, err := os.ReadFile(filepath.Join(vol, "apps", AppSlug, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestWriteAppRemovesOnlyOurLegacyFolder(t *testing.T) {
	vol := t.TempDir()
	ours := filepath.Join(vol, "apps", "agent_desk")
	if err := os.MkdirAll(ours, 0o755); err != nil {
		t.Fatal(err)
	}
	old := "\"\"\"\nAgent Desk: the badge side of MAPLE Badger (the badger companion).\n\"\"\"\n"
	if err := os.WriteFile(filepath.Join(ours, "__init__.py"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeApp(vol, []byte("\"\"\"Maple Badger: the badge side of MAPLE Badger.\"\"\"\n"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ours); !os.IsNotExist(err) {
		t.Fatalf("legacy agent_desk folder still there: %v", err)
	}

	// A folder with that name that is not our app stays.
	theirs := filepath.Join(vol, "apps", "agent_desk")
	if err := os.MkdirAll(theirs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(theirs, "__init__.py"), []byte("print('someone else')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeApp(vol, []byte("x\n"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(theirs, "__init__.py")); err != nil {
		t.Fatalf("foreign agent_desk app was removed: %v", err)
	}
}
