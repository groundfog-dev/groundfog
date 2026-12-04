package main

import (
	"slices"
	"testing"
	"testing/fstest"
)

// fuzzTargets finds every Go fuzz test, by package directory, so a new
// one runs in CI without a list to keep (#1311).
func TestFuzzTargets(t *testing.T) {
	fsys := fstest.MapFS{
		"services/gcs/a_test.go":         {Data: []byte("package gcs\n\nfunc FuzzB(f *testing.F) {}\n\nfunc FuzzA(f *testing.F) {\n}\nfunc TestC(t *testing.T) {}\n")},
		"services/gcs/b_test.go":         {Data: []byte("package gcs_test\n\nfunc FuzzC(fz *testing.F) {}\n")},
		"services/gcs/c.go":              {Data: []byte("package gcs\n\nfunc FuzzNotATest(f *testing.F) {}\n")},
		"internal/x/x_test.go":           {Data: []byte("package x\n\n// func FuzzCommented(f *testing.F) {}\nfunc FuzzX(f *testing.F) {}\nfunc FuzzHelper(f *testing.F, n int) {}\n")},
		"console/node_modules/y_test.go": {Data: []byte("func FuzzVendored(f *testing.F) {}\n")},
		".git/z_test.go":                 {Data: []byte("func FuzzGit(f *testing.F) {}\n")},
		"testdata/t_test.go":             {Data: []byte("func FuzzTestdata(f *testing.F) {}\n")},
		"e2e/e_test.go":                  {Data: []byte("//go:build e2e\n\npackage e2e\n\nfunc FuzzTagged(f *testing.F) {}\n")},
	}
	got, err := fuzzTargets(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := []fuzzTarget{
		{"./internal/x", "FuzzX"},
		{"./services/gcs", "FuzzA"},
		{"./services/gcs", "FuzzB"},
		{"./services/gcs", "FuzzC"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("fuzzTargets = %v, want %v", got, want)
	}
}
