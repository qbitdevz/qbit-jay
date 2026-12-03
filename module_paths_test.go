package engram_test

import (
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/mod/module"
)

// Every tracked file must be a valid Go module file path, or the module zip
// cannot be built and `go install ...@latest` fails for that version.
func TestTrackedFilesAreValidModuleFilePaths(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("git ls-files failed (not a git checkout?): %v", err)
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		if err := module.CheckFilePath(p); err != nil {
			t.Errorf("tracked path %q is not a valid module file path: %v", p, err)
		}
	}
}
