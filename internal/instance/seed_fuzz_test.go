package instance

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/store"
)

// FuzzSeed is #1311: a seed file is YAML a user uploads (POST
// /_emu/v1/seed) or names at start. Whatever its bytes, applying it does
// not panic, and a seed file the Instance accepts exports (FR-CORE-013),
// its export applies back, and that changes nothing: exporting again
// gives the same file. The Instance runs one Service, dns, which takes any
// section; the sections the core owns, projects and faults, are the ones
// parsed here. A Service's own Seeder is its own fuzz target.
func FuzzSeed(f *testing.F) {
	for _, s := range []string{
		"projects: [seed-a, seed-b]\nfaults:\n  - id: slow\n    service: dns\n    latency: 1.5s\n    disabled: true\n",
		"faults:\n  - service: gcs\n    method: ^GET\n    resource: /b/.*\n    code: UNAVAILABLE\n    httpStatus: 503\n    probability: 0.5\n    count: 3\n",
		"faults:\n  - drop: true\n  - code: NOT_A_CODE\n",
		"faults:\n  - drop: true\n    probability: .nan\n",
		"faults:\n  - method: \"(\"\n    drop: true\n",
		"dns: {zones: []}\nprojects: []\n",
		"pubsub: {topics: []}\n",
		"projects: &a [x, *a]\n",
		"{}\n",
		"",
		"- not a map\n",
	} {
		f.Add([]byte(s))
	}
	svc := &stoppingSvc{seed: func(context.Context) error { return nil }}
	in := startSvc(f, svc)
	baseline := in.Env.Projects()
	ctx := context.Background()
	f.Fuzz(func(t *testing.T, seed []byte) {
		// Each input starts from the Instance as it started: no faults
		// and no projects but its own.
		defer func() {
			for _, r := range in.Faults().List() {
				in.Faults().Remove(r.ID)
			}
			ids := in.Env.Projects()
			_ = in.Env.Store.Update(func(tx store.Tx) error {
				for _, id := range ids {
					if !slices.Contains(baseline, id) {
						if err := tx.Delete("core/projects", id); err != nil {
							return err
						}
					}
				}
				return nil
			})
		}()
		if in.ApplySeedData(ctx, seed, t.TempDir()) != nil {
			return
		}
		exported, err := in.ExportSeed(ctx)
		if err != nil {
			t.Fatalf("applied %q, then could not export: %v", seed, err)
		}
		if err := in.ApplySeedData(ctx, exported, t.TempDir()); err != nil {
			t.Fatalf("applied %q; its export %q does not apply: %v", seed, exported, err)
		}
		again, err := in.ExportSeed(ctx)
		if err != nil {
			t.Fatalf("re-applied the export of %q, then could not export: %v", seed, err)
		}
		if !bytes.Equal(exported, again) {
			t.Fatalf("applied %q; exported\n%s\nthen, after applying that,\n%s", seed, exported, again)
		}
	})
}
