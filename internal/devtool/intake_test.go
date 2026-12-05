package main

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// issueForm is the part of a GitHub issue form the intake tests read.
type issueForm struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Body        []struct {
		Type        string `yaml:"type"`
		ID          string `yaml:"id"`
		Validations struct {
			Required bool `yaml:"required"`
		} `yaml:"validations"`
	} `yaml:"body"`
}

// TestIssueForms: issues open from one of three forms, never blank, and a
// question goes to Discussions Q&A instead (#1299, #1313). Each form asks,
// as required fields, for what triage needs to act on it.
func TestIssueForms(t *testing.T) {
	var config struct {
		BlankIssuesEnabled *bool `yaml:"blank_issues_enabled"`
		ContactLinks       []struct {
			Name  string `yaml:"name"`
			URL   string `yaml:"url"`
			About string `yaml:"about"`
		} `yaml:"contact_links"`
	}
	const configFile = ".github/ISSUE_TEMPLATE/config.yml"
	if err := yaml.Unmarshal([]byte(readRepoFile(t, configFile)), &config); err != nil {
		t.Fatalf("%s: %v", configFile, err)
	}
	if config.BlankIssuesEnabled == nil || *config.BlankIssuesEnabled {
		t.Errorf("%s: blank issues are not turned off", configFile)
	}
	var qa bool
	for _, l := range config.ContactLinks {
		qa = qa || strings.HasSuffix(l.URL, "/discussions/categories/q-a") && l.Name != "" && l.About != ""
	}
	if !qa {
		t.Errorf("%s: no named contact link to Discussions Q&A", configFile)
	}

	required := map[string][]string{
		"bug.yml":          {"version", "os-arch", "product", "client", "client-version", "steps", "doctor"},
		"product-gap.yml":  {"product", "method", "actual", "expected", "docs"},
		"feature-idea.yml": {"problem", "proposal"},
	}
	var forms []string
	for _, f := range repoGlob(t, ".github/ISSUE_TEMPLATE/*.yml", ".github/ISSUE_TEMPLATE/*.yaml") {
		if f != configFile {
			forms = append(forms, strings.TrimPrefix(f, ".github/ISSUE_TEMPLATE/"))
		}
	}
	slices.Sort(forms)
	if want := []string{"bug.yml", "feature-idea.yml", "product-gap.yml"}; !slices.Equal(forms, want) {
		t.Errorf("issue forms %v, want %v", forms, want)
	}
	for file, ids := range required {
		path := ".github/ISSUE_TEMPLATE/" + file
		var form issueForm
		if err := yaml.Unmarshal([]byte(readRepoFile(t, path)), &form); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if form.Name == "" || form.Description == "" {
			t.Errorf("%s: a form needs a name and a description", path)
		}
		have := map[string]bool{}
		for _, b := range form.Body {
			if b.Type != "markdown" {
				have[b.ID] = b.Validations.Required
			}
		}
		for _, id := range ids {
			if !have[id] {
				t.Errorf("%s: no required field %q", path, id)
			}
		}
	}
}

// TestPullRequestTemplate: a pull request says which issue it closes, what
// changed and how it was tested, and reminds its author to sign off every
// commit, which the dco job checks (#1299, #1312, #1313).
func TestPullRequestTemplate(t *testing.T) {
	const file = ".github/pull_request_template.md"
	src := readRepoFile(t, file)
	for _, want := range []string{"Closes #", "## What changed", "## How it was tested", "git commit -s", "Signed-off-by"} {
		if !strings.Contains(src, want) {
			t.Errorf("%s: no %q", file, want)
		}
	}
}
