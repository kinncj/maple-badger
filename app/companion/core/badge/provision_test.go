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
