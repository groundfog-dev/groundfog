package hosttest

import (
	"maps"
	"testing"
)

func TestParseEnv(t *testing.T) {
	want := map[string]string{"GROUNDFOG_GATEWAY": "127.0.0.1:4562", "QUOTED": "it's", "EMPTY": ""}
	for name, out := range map[string]string{
		"bash":       "export EMPTY=''\nexport GROUNDFOG_GATEWAY='127.0.0.1:4562'\nexport QUOTED='it'\\''s'\n",
		"powershell": "$env:EMPTY = ''\r\n$env:GROUNDFOG_GATEWAY = '127.0.0.1:4562'\r\n$env:QUOTED = 'it''s'\r\n",
	} {
		if got := ParseEnv(out + "# groundfog: a hint\n"); !maps.Equal(got, want) {
			t.Errorf("%s: ParseEnv = %v, want %v", name, got, want)
		}
	}
}
