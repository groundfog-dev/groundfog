package gcs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// createIAM is an Instance at an IAM enforcement level, with tokens for its
// Principals, for exercising object-write permissions (#1243).
type createIAM struct {
	t     *testing.T
	inst  *emutest.Instance
	keys  emu.ServiceAccountKeys
	owner string
}

func newCreateIAM(t *testing.T, opts ...emutest.Option) *createIAM {
	t.Helper()
	inst := start(t, opts...)
	svc, _ := inst.Internal().Env.Lookup("iam")
	h := &createIAM{t: t, inst: inst, keys: svc.(emu.ServiceAccountKeys)}
	h.owner = h.token(inst.Internal().Config.DefaultPrincipal)
	return h
}

func (h *createIAM) token(p string) string {
	h.t.Helper()
	tok, _, err := h.keys.AccessToken(context.Background(), emu.Principal(p))
	if err != nil {
		h.t.Fatal(err)
	}
	return tok
}

// call sends a request; an empty tok sends no credential.
func (h *createIAM) call(tok, method, u, contentType, body string) (int, http.Header, []byte) {
	h.t.Helper()
	hdr := map[string]string{}
	if tok != "" {
		hdr["Authorization"] = "Bearer " + tok
	}
	if contentType != "" {
		hdr["Content-Type"] = contentType
	}
	return do(h.t, method, u, strings.NewReader(body), hdr)
}

func (h *createIAM) json(tok, method, path, body string) int {
	h.t.Helper()
	code, _, _ := h.call(tok, method, h.inst.GatewayURL()+path, "application/json", body)
	return code
}

// bucket creates a uniform bucket-level access bucket and writes src.
func (h *createIAM) bucket(name string, versioning bool) {
	h.t.Helper()
	body := fmt.Sprintf(`{"name":%q,"iamConfiguration":{"uniformBucketLevelAccess":{"enabled":true}},"versioning":{"enabled":%t}}`, name, versioning)
	if c := h.json(h.owner, "POST", "/storage/v1/b?project="+testProject, body); c != 200 {
		h.t.Fatalf("create bucket %s: %d", name, c)
	}
	h.put(h.owner, name, "src")
}

// put writes name as tok with a media upload and fails on error.
func (h *createIAM) put(tok, bucket, name string) {
	h.t.Helper()
	if c := writePathNamed("json-media").write(h, tok, bucket, name, ""); c != 200 {
		h.t.Fatalf("put %s/%s: %d", bucket, name, c)
	}
}

// grant adds bindings to the bucket's policy.
func (h *createIAM) grant(bucket string, bindings ...map[string]any) {
	h.t.Helper()
	code, _, b := h.call(h.owner, "GET", h.inst.GatewayURL()+"/storage/v1/b/"+bucket+"/iam?optionsRequestedPolicyVersion=3", "", "")
	if code != 200 {
		h.t.Fatalf("get policy: %d %s", code, b)
	}
	var p map[string]any
	if err := json.Unmarshal(b, &p); err != nil {
		h.t.Fatal(err)
	}
	bs, _ := p["bindings"].([]any)
	for _, nb := range bindings {
		bs = append(bs, nb)
	}
	p["bindings"], p["version"] = bs, 3
	out, _ := json.Marshal(p)
	if c := h.json(h.owner, "PUT", "/storage/v1/b/"+bucket+"/iam", string(out)); c != 200 {
		h.t.Fatalf("set policy: %d", c)
	}
}

func binding(role, member, cond string) map[string]any {
	b := map[string]any{"role": role, "members": []string{member}}
	if cond != "" {
		b["condition"] = map[string]any{"title": "cond", "expression": cond}
	}
	return b
}

// writePath is one way of writing an object; write returns the status of
// the request that creates it. q is extra JSON API query ("&k=v"); the XML
// API paths ignore it.
type writePath struct {
	name  string
	write func(h *createIAM, tok, bucket, name, q string) int
}

var writePaths = []writePath{
	{"json-media", func(h *createIAM, tok, bucket, name, q string) int {
		code, _, _ := h.call(tok, "POST", h.inst.GatewayURL()+"/upload/storage/v1/b/"+bucket+"/o?uploadType=media&name="+url.QueryEscape(name)+q, "text/plain", "data")
		return code
	}},
	{"json-multipart", func(h *createIAM, tok, bucket, name, q string) int {
		body := "--B\r\nContent-Type: application/json\r\n\r\n" + fmt.Sprintf(`{"name":%q}`, name) +
			"\r\n--B\r\nContent-Type: text/plain\r\n\r\ndata\r\n--B--\r\n"
		code, _, _ := h.call(tok, "POST", h.inst.GatewayURL()+"/upload/storage/v1/b/"+bucket+"/o?uploadType=multipart"+q, "multipart/related; boundary=B", body)
		return code
	}},
	{"json-resumable", func(h *createIAM, tok, bucket, name, q string) int {
		code, hdr, _ := h.call(tok, "POST", h.inst.GatewayURL()+"/upload/storage/v1/b/"+bucket+"/o?uploadType=resumable"+q, "application/json", fmt.Sprintf(`{"name":%q}`, name))
		if code != 200 {
			return code
		}
		code, _, _ = h.call(tok, "PUT", hdr.Get("Location"), "", "data")
		return code
	}},
	{"json-copy", func(h *createIAM, tok, bucket, name, q string) int {
		return h.json(tok, "POST", "/storage/v1/b/"+bucket+"/o/src/copyTo/b/"+bucket+"/o/"+url.PathEscape(name)+"?"+strings.TrimPrefix(q, "&"), "")
	}},
	{"json-rewrite", func(h *createIAM, tok, bucket, name, q string) int {
		return h.json(tok, "POST", "/storage/v1/b/"+bucket+"/o/src/rewriteTo/b/"+bucket+"/o/"+url.PathEscape(name)+"?"+strings.TrimPrefix(q, "&"), "")
	}},
	{"json-compose", func(h *createIAM, tok, bucket, name, q string) int {
		return h.json(tok, "POST", "/storage/v1/b/"+bucket+"/o/"+url.PathEscape(name)+"/compose?"+strings.TrimPrefix(q, "&"), `{"sourceObjects":[{"name":"src"}]}`)
	}},
	{"xml-put", func(h *createIAM, tok, bucket, name, q string) int {
		code, _, _ := h.call(tok, "PUT", "http://"+h.inst.Endpoint("gcs")+"/"+bucket+"/"+name, "text/plain", "data")
		return code
	}},
	{"xml-copy", func(h *createIAM, tok, bucket, name, q string) int {
		code, _, _ := do(h.t, "PUT", "http://"+h.inst.Endpoint("gcs")+"/"+bucket+"/"+name, nil,
			map[string]string{"Authorization": "Bearer " + tok, "X-Goog-Copy-Source": "/" + bucket + "/src"})
		return code
	}},
	{"xml-multipart", func(h *createIAM, tok, bucket, name, q string) int {
		base := "http://" + h.inst.Endpoint("gcs") + "/" + bucket + "/" + name
		code, _, b := h.call(tok, "POST", base+"?uploads", "", "")
		if code != 200 {
			return code
		}
		var init struct {
			UploadID string `xml:"UploadId"`
		}
		if err := xml.Unmarshal(b, &init); err != nil {
			h.t.Fatalf("initiate: %v %s", err, b)
		}
		code, hdr, _ := h.call(tok, "PUT", base+"?partNumber=1&uploadId="+init.UploadID, "", "data")
		if code != 200 {
			return code
		}
		complete := fmt.Sprintf("<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>%s</ETag></Part></CompleteMultipartUpload>", hdr.Get("ETag"))
		code, _, _ = h.call(tok, "POST", base+"?uploadId="+init.UploadID, "", complete)
		return code
	}},
}

// writePathNamed returns the writePath called name.
func writePathNamed(name string) writePath {
	for _, p := range writePaths {
		if p.name == name {
			return p
		}
	}
	panic("no write path " + name)
}

// TestCreateChecksObject: under enforce, storage.objects.create is checked
// on the object, so an IAM Condition on the object name decides every write
// path (#1243).
func TestCreateChecksObject(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	const who = "user:writer@example.com"
	h.bucket("create-obj", false)
	h.grant("create-obj",
		binding("roles/storage.objectViewer", who, ""),
		binding("roles/storage.objectCreator", who, `resource.name.startsWith("projects/_/buckets/create-obj/objects/profiles/")`))
	tok := h.token(who)
	for _, p := range writePaths {
		t.Run(p.name, func(t *testing.T) {
			if c := p.write(h, tok, "create-obj", "profiles/"+p.name, ""); c != 200 {
				t.Errorf("write profiles/%s = %d, want 200", p.name, c)
			}
			if c := p.write(h, tok, "create-obj", "other/"+p.name, ""); c != http.StatusForbidden {
				t.Errorf("write other/%s = %d, want 403", p.name, c)
			}
		})
	}
}

// TestOverwriteNeedsDelete: replacing a live generation needs
// storage.objects.delete as well as create, with or without Object
// Versioning, on every write path; a write that cannot overwrite
// (ifGenerationMatch=0) does not (#1243).
func TestOverwriteNeedsDelete(t *testing.T) {
	for _, versioning := range []bool{false, true} {
		t.Run(fmt.Sprintf("versioning=%t", versioning), func(t *testing.T) {
			h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
			const who, b = "user:creator@example.com", "overwrite"
			h.bucket(b, versioning)
			h.grant(b, binding("roles/storage.objectViewer", who, ""), binding("roles/storage.objectCreator", who, ""))
			tok := h.token(who)
			for _, p := range writePaths {
				h.put(h.owner, b, "ow/"+p.name)
				if c := p.write(h, tok, b, "ow/"+p.name, ""); c != http.StatusForbidden {
					t.Errorf("%s overwrite without delete = %d, want 403", p.name, c)
				}
				if c := p.write(h, tok, b, "new/"+p.name, ""); c != 200 {
					t.Errorf("%s create = %d, want 200", p.name, c)
				}
			}
			// Composing into one of the sources replaces it.
			compose := writePathNamed("json-compose")
			if c := compose.write(h, tok, b, "src", ""); c != http.StatusForbidden {
				t.Errorf("compose into its source without delete = %d, want 403", c)
			}
			media := writePathNamed("json-media")
			if c := media.write(h, tok, b, "gen0", "&ifGenerationMatch=0"); c != 200 {
				t.Errorf("ifGenerationMatch=0 on a new object = %d, want 200", c)
			}
			if c := media.write(h, tok, b, "gen0", "&ifGenerationMatch=0"); c != http.StatusPreconditionFailed {
				t.Errorf("ifGenerationMatch=0 on an existing object = %d, want 412", c)
			}
			h.grant(b, binding("roles/storage.objectUser", who, ""))
			for _, p := range writePaths {
				if c := p.write(h, tok, b, "ow/"+p.name, ""); c != 200 {
					t.Errorf("%s overwrite with delete = %d, want 200", p.name, c)
				}
			}
			if c := compose.write(h, tok, b, "src", ""); c != 200 {
				t.Errorf("compose into its source with delete = %d, want 200", c)
			}
		})
	}
}

// TestResumableOverwriteAuthorizedAtStart: a resumable upload is authorized
// when its session starts, so its final chunk finalizes an overwrite
// whatever credential it carries, or none.
func TestResumableOverwriteAuthorizedAtStart(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	const who, b = "user:uploader@example.com", "resumable"
	h.bucket(b, false)
	h.grant(b, binding("roles/storage.objectUser", who, ""))
	tok, nobody := h.token(who), h.token("user:nobody@example.com")
	for _, final := range []string{"", nobody} {
		h.put(h.owner, b, "obj")
		code, hdr, body := h.call(tok, "POST", h.inst.GatewayURL()+"/upload/storage/v1/b/"+b+"/o?uploadType=resumable", "application/json", `{"name":"obj"}`)
		if code != 200 {
			t.Fatalf("start session: %d %s", code, body)
		}
		if code, _, body := h.call(final, "PUT", hdr.Get("Location"), "", "data"); code != 200 {
			t.Errorf("final chunk (credential %t) = %d %s, want 200", final != "", code, body)
		}
	}
}

// TestCreateAuditNamesObject: under audit, the would-deny line for a
// refused create names the object, not its bucket.
func TestCreateAuditNamesObject(t *testing.T) {
	var log syncBuffer
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMAudit), emutest.WithLogOutput(&log))
	h.bucket("audit-obj", false)
	if c := writePathNamed("json-media").write(h, h.token("user:nobody@example.com"), "audit-obj", "other/x", ""); c != 200 {
		t.Fatalf("audit write = %d, want 200", c)
	}
	want := `resource=//storage.googleapis.com/projects/_/buckets/audit-obj/objects/other/x`
	for line := range strings.SplitSeq(log.String(), "\n") {
		if strings.Contains(line, "would deny") && strings.Contains(line, "storage.objects.create") {
			if !strings.Contains(line, want) {
				t.Errorf("would-deny line %q does not name %s", line, want)
			}
			return
		}
	}
	t.Errorf("no would-deny line for storage.objects.create in:\n%s", log.String())
}

// syncBuffer is a bytes.Buffer safe for the Instance's concurrent logging.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestCreateValidatesNameFirst: an empty or invalid object name is a 400
// even for a Principal that may not create objects.
func TestCreateValidatesNameFirst(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	h.bucket("create-name", false)
	tok := h.token("user:nobody@example.com")
	for _, n := range []string{"json-media", "json-multipart", "json-resumable"} { // these accept an empty name
		p := writePathNamed(n)
		for _, name := range []string{"", ".."} {
			if c := p.write(h, tok, "create-name", name, ""); c != http.StatusBadRequest {
				t.Errorf("%s name %q = %d, want 400", p.name, name, c)
			}
		}
	}
	// In a path ".." is a dot segment, so the path-named writes use a newline.
	for _, n := range []string{"json-copy", "json-rewrite", "json-compose"} {
		p := writePathNamed(n)
		if c := p.write(h, tok, "create-name", "a\nb", ""); c != http.StatusBadRequest {
			t.Errorf("%s name %q = %d, want 400", p.name, "a\nb", c)
		}
	}
}

// TestOverwriteCreatedDuringWrite: an object created between a write's
// overwrite lookup and its commit still needs storage.objects.delete to be
// replaced.
func TestOverwriteCreatedDuringWrite(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	const who, b = "user:racer@example.com", "race"
	h.bucket(b, false)
	h.grant(b, binding("roles/storage.objectCreator", who, ""))
	tok := h.token(who)
	svc := gcsService(t, h.inst)
	t.Cleanup(func() { svc.SetAfterOverwriteLookup(nil) })
	race := func(name string) func() {
		return func() {
			if _, _, err := svc.WriteObject(context.Background(), b, name, "text/plain", strings.NewReader("first")); err != nil {
				t.Errorf("concurrent create: %v", err)
			}
		}
	}
	media := writePathNamed("json-media")
	svc.SetAfterOverwriteLookup(race("denied"))
	if c := media.write(h, tok, b, "denied", ""); c != http.StatusForbidden {
		t.Errorf("overwrite of a concurrent create without delete = %d, want 403", c)
	}
	h.grant(b, binding("roles/storage.objectUser", who, ""))
	svc.SetAfterOverwriteLookup(race("allowed"))
	if c := media.write(h, tok, b, "allowed", ""); c != 200 {
		t.Errorf("overwrite of a concurrent create with delete = %d, want 200", c)
	}
}

// TestAppendOverwritesWithoutCaller: in-process appends (Cloud Build log
// flushes) carry no Principal and keep replacing the live generation, so
// the overwrite check must not refuse them under enforce.
func TestAppendOverwritesWithoutCaller(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	h.bucket("append", false)
	svc := gcsService(t, h.inst)
	for i := range 3 {
		if err := svc.AppendObject(context.Background(), "append", "log.txt", "text/plain", []byte("line\n")); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
}
