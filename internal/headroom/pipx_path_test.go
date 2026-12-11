package headroom

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRelease061HeadroomPipxPythonPathWithSpaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pipx symlink fixture uses POSIX executables")
	}
	dir := t.TempDir()
	linkDir := filepath.Join(dir, "bin")
	venvBin := filepath.Join(dir, "pipx venvs", "headroom-ai", "bin")
	for _, path := range []string{linkDir, venvBin} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := filepath.Join(venvBin, "headroom")
	if err := os.WriteFile(cmd, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cmd, filepath.Join(linkDir, "headroom")); err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(venvBin, "python3")
	script := "#!/bin/sh\ncase \"$*\" in\n--version) echo 'Python 3.12.0';;\n'-m pip show headroom-ai') exit 0;;\n'-m pip list --format=json --disable-pip-version-check') echo '[{\"name\":\"headroom-ai\",\"version\":\"0.5.0\"},{\"name\":\"tree-sitter\"}]';;\n*) exit 1;;\nesac\n"
	if err := os.WriteFile(python, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	which := filepath.Join(linkDir, "which")
	if err := os.WriteFile(which, []byte("#!/bin/sh\nprintf '%s\\n' \"$PARITY_HEADROOM_FIXTURE\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PARITY_HEADROOM_FIXTURE", filepath.Join(linkDir, "headroom"))
	t.Setenv("PATH", linkDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	want, err := filepath.EvalSymlinks(python)
	if err != nil {
		t.Fatal(err)
	}
	if got := FindPython310(); got != want {
		t.Fatalf("pipx interpreter = %q, want %q", got, want)
	}
	if status := GetInstalledHeadroomExtras(python); !status.Installed || !status.Extras.Code || status.Extras.ML {
		t.Fatalf("pipx extras: %+v", status)
	}
}
