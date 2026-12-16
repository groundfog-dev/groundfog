package cli

import (
	"bytes"
	"strings"
	"testing"

	"groundfog.dev/internal/notices"
)

func TestLicences(t *testing.T) {
	old := notices.ThirdParty
	t.Cleanup(func() { notices.ThirdParty = old })
	run := func(args ...string) (string, error) {
		cmd := New(nil)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	notices.ThirdParty = "Third-party notices\n\nthe notices\n"
	for _, name := range []string{"licences", "licenses"} {
		out, err := run(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		own, third := strings.Index(out, "Apache License"), strings.Index(out, "the notices")
		if own < 0 || third < own {
			t.Errorf("%s: want groundfog's licence, then the notices:\n%s", name, out)
		}
	}
	if _, err := run("licences", "extra"); err == nil {
		t.Error("licences takes no arguments, but accepted one")
	}

	// A build without them still prints groundfog's own licence, but fails.
	notices.ThirdParty = ""
	out, err := run("licences")
	if err == nil || !strings.Contains(err.Error(), "no Third-party notices") || !strings.Contains(err.Error(), "just notices") {
		t.Errorf("without notices: err = %v, want one that says how to generate them", err)
	}
	if !strings.Contains(out, "Apache License") || strings.Contains(out, "just notices") {
		t.Errorf("without notices: stdout:\n%s", out)
	}
}
