package gcs_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"groundfog.dev/emutest"
	"groundfog.dev/internal/instance"
	"groundfog.dev/internal/store"
)

const finishBucket = "finish"

var finishData = []byte(strings.Repeat("0123456789", 1000))

// startUpload creates finishBucket and starts a resumable upload of
// obj.bin in it, with query q added, returning its session URI and ID.
func startUpload(t *testing.T, inst *emutest.Instance, q string) (loc, id string) {
	t.Helper()
	base := inst.GatewayURL()
	if code, _, b := do(t, "POST", base+"/storage/v1/b?project="+testProject, strings.NewReader(`{"name":"`+finishBucket+`"}`), nil); code != 200 {
		t.Fatalf("create bucket = %d %s", code, b)
	}
	code, h, b := do(t, "POST", base+"/upload/storage/v1/b/"+finishBucket+"/o?uploadType=resumable&name=obj.bin"+q, nil, nil)
	loc = h.Get("Location")
	u, err := url.Parse(loc)
	if code != 200 || err != nil || u.Query().Get("upload_id") == "" {
		t.Fatalf("start upload = %d %s, Location %q", code, b, loc)
	}
	return loc, u.Query().Get("upload_id")
}

// sendAll sends finishData as the upload's only, final chunk.
func sendAll(t *testing.T, loc string, hdr map[string]string) (int, []byte) {
	t.Helper()
	h := map[string]string{"Content-Range": fmt.Sprintf("bytes 0-%d/%d", len(finishData)-1, len(finishData))}
	for k, v := range hdr {
		h[k] = v
	}
	code, _, b := do(t, "PUT", loc, bytes.NewReader(finishData), h)
	return code, b
}

// queryFull asks for the status of an upload of which everything was sent,
// as a client that lost the final response does.
func queryFull(t *testing.T, loc string) (int, []byte) {
	t.Helper()
	code, _, b := do(t, "PUT", loc, nil, map[string]string{"Content-Range": fmt.Sprintf("bytes */%d", len(finishData))})
	return code, b
}

// once returns f as a hook that runs the first time it is reached, and
// fails t if it never is.
func once(t *testing.T, f func()) func() {
	ran := false
	t.Cleanup(func() {
		if !ran {
			t.Error("no upload reached the hook")
		}
	})
	return func() {
		if !ran {
			ran = true
			f()
		}
	}
}

func generation(t *testing.T, b []byte) string {
	t.Helper()
	var o struct{ Generation string }
	if err := json.Unmarshal(b, &o); err != nil || o.Generation == "" {
		t.Fatalf("not an object: %s", b)
	}
	return o.Generation
}

// wantObject checks obj.bin's data and returns its generation.
func wantObject(t *testing.T, inst *emutest.Instance) string {
	t.Helper()
	u := inst.GatewayURL() + "/storage/v1/b/" + finishBucket + "/o/obj.bin"
	if code, _, b := do(t, "GET", u+"?alt=media", nil, nil); code != 200 || !bytes.Equal(b, finishData) {
		t.Errorf("object data = %d, %d bytes; want the %d uploaded", code, len(b), len(finishData))
	}
	code, _, b := do(t, "GET", u, nil, nil)
	if code != 200 {
		t.Fatalf("object = %d %s", code, b)
	}
	return generation(t, b)
}

// files lists the files in a subdirectory of the service's data directory.
func files(t *testing.T, inst *emutest.Instance, sub string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(filepath.Join(inst.Internal().Env.DataDir, "gcs", sub), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestResumableFinishSnapshot: a State snapshot saved while a resumable
// upload finishes restores to an upload the client can still finish, or to
// one that knows it finished.
func TestResumableFinishSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed bool
	}{
		{"before the commit", false},
		{"after the commit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inst := start(t)
			loc, _ := startUpload(t, inst, "")
			save := once(t, func() {
				if _, err := inst.Internal().SaveSnapshot(t.Context(), "mid"); err != nil {
					t.Errorf("save: %v", err)
				}
			})
			if tc.committed {
				gcsService(t, inst).SetUploadHooks(nil, nil, save)
			} else {
				gcsService(t, inst).SetUploadHooks(nil, save, nil)
			}
			code, b := sendAll(t, loc, nil)
			if code != 200 {
				t.Fatalf("finish = %d %s", code, b)
			}
			first := generation(t, b)
			if err := inst.Internal().RestoreSnapshot(t.Context(), "mid"); err != nil {
				t.Fatal(err)
			}
			code, b = queryFull(t, loc)
			if code != 200 {
				t.Fatalf("resume after the restore = %d %s", code, b)
			}
			gen := generation(t, b)
			if tc.committed && gen != first {
				t.Errorf("retried final request = generation %s, want %s", gen, first)
			}
			if got := wantObject(t, inst); got != gen {
				t.Errorf("object generation = %s, the upload answered %s", got, gen)
			}
		})
	}
}

// TestResumableFinishKilled: an Instance started on the files and Store an
// Instance killed before the commit would leave can finish the upload
// (NFR-REL-001).
func TestResumableFinishKilled(t *testing.T) {
	inst := start(t)
	loc, _ := startUpload(t, inst, "")
	dir := t.TempDir()
	gcsService(t, inst).SetUploadHooks(nil, once(t, func() {
		if err := os.CopyFS(filepath.Join(dir, "data", "gcs"), os.DirFS(filepath.Join(inst.Internal().Env.DataDir, "gcs"))); err != nil {
			t.Error(err)
		}
		data, err := inst.Internal().Env.Store.Dump()
		if err != nil {
			t.Error(err)
		}
		st, err := store.OpenBolt(filepath.Join(dir, instance.StateFile))
		if err != nil {
			t.Error(err)
			return
		}
		if err := st.Load(data); err != nil {
			t.Error(err)
		}
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	}), nil)
	if code, b := sendAll(t, loc, nil); code != 200 {
		t.Fatalf("finish = %d %s", code, b)
	}
	next := start(t, emutest.WithTestDataDir(t, dir))
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	code, b := queryFull(t, next.GatewayURL()+u.RequestURI())
	if code != 200 {
		t.Fatalf("resume after the restart = %d %s", code, b)
	}
	wantObject(t, next)
}

// TestResumableFinishConcurrentRequest: a request for a session that is
// finishing waits, then gets the finished object, its own data unused.
func TestResumableFinishConcurrentRequest(t *testing.T) {
	inst := start(t)
	svc := gcsService(t, inst)
	loc, id := startUpload(t, inst, "")
	type answer struct {
		code int
		body []byte
		err  error
	}
	second := make(chan answer, 1)
	locking := make(chan struct{}, 2)
	svc.SetUploadHooks(
		func() { locking <- struct{}{} },
		once(t, func() {
			<-locking // the finishing request's own
			go func() {
				// Open-ended: without the lock, it would append.
				req, err := http.NewRequest("PUT", loc, strings.NewReader(string(finishData)+"extra"))
				if err != nil {
					second <- answer{err: err}
					return
				}
				req.Header.Set("Content-Range", "bytes 0-*/*")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					second <- answer{err: err}
					return
				}
				defer resp.Body.Close()
				var b bytes.Buffer
				_, err = b.ReadFrom(resp.Body)
				second <- answer{resp.StatusCode, b.Bytes(), err}
			}()
			select {
			case <-locking:
			case a := <-second:
				t.Errorf("second request ended before reaching its session: %d %s %v", a.code, a.body, a.err)
				second <- a
			}
			if !svc.UploadLocked(id) {
				t.Error("before the commit, the session is not locked")
			}
		}),
		once(t, func() {
			if !svc.UploadLocked(id) {
				t.Error("after the commit, the session is not locked")
			}
		}))
	code, b := sendAll(t, loc, nil)
	if code != 200 {
		t.Fatalf("finish = %d %s", code, b)
	}
	a := <-second
	if a.err != nil || a.code != 200 {
		t.Fatalf("second request = %d %s %v", a.code, a.body, a.err)
	}
	gen := generation(t, b)
	if got := generation(t, a.body); got != gen {
		t.Errorf("second request = generation %s, want %s", got, gen)
	}
	if got := wantObject(t, inst); got != gen {
		t.Errorf("object generation = %s, want %s", got, gen)
	}
	if got := files(t, inst, "uploads"); len(got) != 0 {
		t.Errorf("upload files left: %v", got)
	}
}

// TestResumableFinishFails: an upload that fails its checksum or its
// commit is gone, with its data.
func TestResumableFinishFails(t *testing.T) {
	check := func(t *testing.T, inst *emutest.Instance, loc string, wantBlobs int) {
		t.Helper()
		// A record without its file answers 404 too, so look in the Store.
		data, err := inst.Internal().Env.Store.Dump()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(data["gcs/uploads"]); n != 0 {
			t.Errorf("%d session records left", n)
		}
		if code, b := queryFull(t, loc); code != 404 {
			t.Errorf("session after the failure = %d %s, want 404", code, b)
		}
		if got := files(t, inst, "uploads"); len(got) != 0 {
			t.Errorf("upload files left: %v", got)
		}
		if got := files(t, inst, "blobs"); len(got) != wantBlobs {
			t.Errorf("blobs = %v, want %d", got, wantBlobs)
		}
	}
	t.Run("checksum", func(t *testing.T) {
		inst := start(t)
		loc, _ := startUpload(t, inst, "")
		if code, b := sendAll(t, loc, map[string]string{"X-Goog-Hash": "crc32c=AAAAAA=="}); code != 400 {
			t.Fatalf("finish with a wrong checksum = %d %s, want 400", code, b)
		}
		check(t, inst, loc, 0)
	})
	t.Run("commit", func(t *testing.T) {
		inst := start(t)
		loc, _ := startUpload(t, inst, "&ifGenerationMatch=0")
		if code, _, b := do(t, "POST", inst.GatewayURL()+"/upload/storage/v1/b/"+finishBucket+"/o?uploadType=media&name=obj.bin", strings.NewReader("other"), nil); code != 200 {
			t.Fatalf("create the object meanwhile = %d %s", code, b)
		}
		if code, b := sendAll(t, loc, nil); code != 412 {
			t.Fatalf("finish over an object = %d %s, want 412", code, b)
		}
		check(t, inst, loc, 1) // the other object's
	})
}
