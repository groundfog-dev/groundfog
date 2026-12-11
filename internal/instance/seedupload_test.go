package instance

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// fileSeeder reads the file its seed section names, as GCS's path or
// Secret Manager's dataFile does.
type fileSeeder struct {
	fakeSvc
	read string
}

func (f *fileSeeder) ApplySeed(_ context.Context, section *yaml.Node, baseDir string) error {
	var sec struct{ File string }
	if err := section.Decode(&sec); err != nil {
		return err
	}
	b, err := emu.ReadSeedFile(baseDir, sec.File)
	f.read = string(b)
	return err
}

// An uploaded seed file names no files: the Instance's directory it used
// to resolve against holds the Admin token (ADR 0102). One applied by path
// still reads files beside it.
func TestUploadedSeedNamesNoFiles(t *testing.T) {
	cfg := config.Defaults()
	cfg.Ephemeral = true
	cfg.DataDir = t.TempDir()
	cfg.Services = []string{"dns"}
	cfg.Ports["gateway"] = 0
	svc := &fileSeeder{}
	in, err := New(&cfg, map[string]Factory{"dns": func(*emu.Env) emu.Service { return svc }}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := in.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Shutdown(context.Background()) })
	if err := os.WriteFile(filepath.Join(in.Dir, "admin-token"), []byte("the-admin-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	seedURL := "http://" + in.Env.Endpoints.Get("gateway") + "/_emu/v1/seed"

	resp, err := http.Post(seedURL, "application/yaml", strings.NewReader("dns: {file: admin-token}\n"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "uploaded seed file can't name files") || svc.read != "" {
		t.Errorf("uploaded seed naming admin-token = %d %s, read %q; want 400 refusing it", resp.StatusCode, body, svc.read)
	}

	dir := t.TempDir()
	for name, b := range map[string]string{"seed.yaml": "dns: {file: data.txt}\n", "data.txt": "beside the seed"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	resp, err = http.Post(seedURL+"?path="+filepath.Join(dir, "seed.yaml"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || svc.read != "beside the seed" {
		t.Errorf("seed applied by path = %d %s, read %q; want 200 reading data.txt", resp.StatusCode, body, svc.read)
	}
}
