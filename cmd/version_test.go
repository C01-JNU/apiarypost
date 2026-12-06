package cmd

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/C01-JNU/apiarypost/config"
)

func TestVersionPrintsLocalBuild(t *testing.T) {
	var out bytes.Buffer
	versionCmd.SetOut(&out)
	t.Cleanup(func() { versionCmd.SetOut(nil) })
	versionCmd.Run(versionCmd, nil)

	got := strings.TrimSpace(out.String())
	for _, want := range []string{"ApiaryPost", config.Version, runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(got, want) {
			t.Fatalf("version output %q is missing %q", got, want)
		}
	}
}
