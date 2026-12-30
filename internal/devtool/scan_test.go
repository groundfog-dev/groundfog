package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// TestExitHelper is not a test: exitError re-runs the test binary with it
// for a real *exec.ExitError.
func TestExitHelper(t *testing.T) {
	code, err := strconv.Atoi(os.Getenv("DEVTOOL_TEST_EXIT"))
	if err != nil {
		t.Skip("run by exitError")
	}
	os.Exit(code)
}

func exitError(t *testing.T, code int) error {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitHelper$")
	cmd.Env = append(os.Environ(), "DEVTOOL_TEST_EXIT="+strconv.Itoa(code))
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != code {
		t.Fatalf("helper: got %v, want exit status %d", err, code)
	}
	return err
}

// Only Trivy's findings exit code may be reported as vulnerabilities: a
// missing image, say, is a scan that never ran.
func TestImageScanFailure(t *testing.T) {
	const image, found = "groundfog:check", "has fixable HIGH or CRITICAL"
	for _, tc := range []struct {
		name  string
		err   error
		found bool
	}{
		{"findings", exitError(t, imageScanFoundExit), true},
		{"trivy failed", exitError(t, 1), false},
		{"trivy did not start", exec.ErrNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := imageScanFailure(image, tc.err)
			if !strings.Contains(got, image) {
				t.Errorf("message does not name the image: %s", got)
			}
			if strings.Contains(got, found) != tc.found {
				t.Errorf("reports vulnerabilities = %v, want %v: %s", !tc.found, tc.found, got)
			}
			if strings.Contains(got, "could not scan") == tc.found {
				t.Errorf("reports a failed scan = %v, want %v: %s", tc.found, !tc.found, got)
			}
		})
	}
}
