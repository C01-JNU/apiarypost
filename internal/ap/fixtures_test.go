package ap

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/jhillyerd/enmime/v2"
)

func TestFixturesParse(t *testing.T) {
	files, err := filepath.Glob("../../testdata/fixtures/*.eml")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no fixtures found")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		env, err := enmime.ReadEnvelope(bytes.NewReader(b))
		if err != nil {
			t.Errorf("%s: parse: %v", f, err)
			continue
		}
		if env.GetHeader("Subject") == "" {
			t.Errorf("%s: empty subject", f)
		}
		if filepath.Base(f) == "attachment.eml" && len(env.Attachments) != 1 {
			t.Errorf("%s: attachments = %d, want 1", f, len(env.Attachments))
		}
	}
}
