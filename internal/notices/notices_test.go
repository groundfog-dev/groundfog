package notices

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// go:embed can't reach the repository's LICENSE, so this package has a copy.
func TestLicenceIsTheRepositorys(t *testing.T) {
	b, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if Licence != string(b) {
		t.Error("internal/notices/LICENSE differs from the repository's LICENSE: copy it here")
	}
}

func TestRead(t *testing.T) {
	for name, tt := range map[string]struct {
		dist fstest.MapFS
		want string
	}{
		"fresh clone": {fstest.MapFS{"dist/.keep": {}}, ""},
		"generated":   {fstest.MapFS{"dist/.keep": {}, "dist/THIRD-PARTY-NOTICES.txt": {Data: []byte("notices")}}, "notices"},
	} {
		if got := read(tt.dist); got != tt.want {
			t.Errorf("%s: read = %q, want %q", name, got, tt.want)
		}
	}
}

// TestGenerated checks the real notices, embedded here as a release embeds
// them. CI's notices job generates them first and sets
// GROUNDFOG_REQUIRE_NOTICES, so that there it can't skip.
func TestGenerated(t *testing.T) {
	if ThirdParty == "" {
		if os.Getenv("GROUNDFOG_REQUIRE_NOTICES") != "" {
			t.Fatal("the Third-party notices are not generated (just notices)")
		}
		t.Skip("the Third-party notices are not generated (just notices)")
	}
	for _, want := range []string{
		"Go standard library go1.",
		"github.com/hashicorp/yamux v", "https://proxy.golang.org/github.com/hashicorp/yamux/@v/v", "Mozilla Public License",
		"github.com/Microsoft/go-winio v", // linked on Windows alone
		"internal/third_party/uritemplates",
		"Copyright 2014 gRPC authors.", // grpc's NOTICE.txt
		"\nreact 1", "\nreact-remove-scroll-bar 2", "Anton Korzunov",
		"\ntailwindcss ",         // its CSS ships, though no JavaScript does
		"\nrolldown ", "\nvite ", // the helpers they add to the bundle
		"Vita Nuova", // only in runtime/memmove_amd64.s
		"shadcn/ui ",
		"Gateway API CRDs v", "prometheus-engine", "Secrets Store CSI driver manifests v",
	} {
		if !strings.Contains(ThirdParty, want) {
			t.Errorf("the notices have no %q", want)
		}
	}
}
