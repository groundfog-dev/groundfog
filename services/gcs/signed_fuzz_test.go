package gcs_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
)

// FuzzV4Signature is #1311: a V4 signature, a signed URL's query or an
// Authorization header, is Credentials Cloud Storage parses and verifies
// itself. Under enforce, whatever the query, Authorization, X-Goog-Date
// and X-Goog-Content-Sha256, by the API gateway, its /storage/ mount or
// Cloud Storage's own port, a request with Credentials but not the HMAC
// key's secret is refused with a 4xx, and no request gets a 5xx. A request
// with no Credentials is the Default principal's, who may read the object,
// and one signed with the secret reads it too: both are checked first, so
// the refusals are the signature's.
func FuzzV4Signature(f *testing.F) {
	h := newCreateIAM(f, emutest.WithIAMMode(config.IAMEnforce))
	const sa = "signer@test-project.iam.gserviceaccount.com"
	if code, _, b := h.call(h.owner, "POST", h.inst.GatewayURL()+"/iam/v1/projects/"+testProject+"/serviceAccounts", "application/json", `{"accountId":"signer"}`); code != 200 {
		f.Fatalf("create service account = %d %s", code, b)
	}
	h.bucket("fuzz-signed", false)
	h.grant("fuzz-signed", binding("roles/storage.objectViewer", "serviceAccount:"+sa, ""))
	k, err := emulatorClient(f, h.inst).CreateHMACKey(context.Background(), testProject, sa)
	if err != nil {
		f.Fatal(err)
	}
	routes := []string{
		h.inst.GatewayURL() + "/fuzz-signed/src",
		h.inst.GatewayURL() + "/storage/fuzz-signed/src",
		"http://" + h.inst.Endpoint("gcs") + "/fuzz-signed/src",
	}
	get := func(t testing.TB, u, rawQuery, authz, date, payload string) int {
		t.Helper()
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.URL.RawQuery = rawQuery
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		if date != "" {
			req.Header.Set("X-Goog-Date", date)
		}
		if payload != "" {
			req.Header.Set("X-Goog-Content-Sha256", payload)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	// signed returns the query, Authorization, X-Goog-Date and
	// X-Goog-Content-Sha256 of a GET of u signed with secret.
	signed := func(u, prefix, secret string, query bool) (string, string, string, string) {
		req, _ := http.NewRequest("GET", u, nil)
		signV4(req, prefix, k.AccessID, secret, query)
		return req.URL.RawQuery, req.Header.Get("Authorization"), req.Header.Get("X-Goog-Date"), req.Header.Get("X-Goog-Content-Sha256")
	}
	for i, u := range routes {
		if code := get(f, u, "", "", "", ""); code != 200 {
			f.Fatalf("%s with no Credentials = %d, want the Default principal's 200", u, code)
		}
		for _, prefix := range []string{"GOOG4", "AWS4"} {
			for _, query := range []bool{true, false} {
				if prefix == "AWS4" && !query {
					continue // its headers are X-Amz-, which are not fuzzed
				}
				q, authz, date, payload := signed(u, prefix, k.Secret, query)
				if code := get(f, u, q, authz, date, payload); code != 200 {
					f.Fatalf("%s %s signed with the secret (query %v) = %d, want 200", u, prefix, query, code)
				}
				q, authz, date, payload = signed(u, prefix, "not-the-secret", query)
				f.Add(uint8(i), q, authz, date, payload)
			}
		}
	}
	f.Add(uint8(0), "", "", "", "")
	f.Add(uint8(1), "", "Bearer owner", "", "")
	f.Add(uint8(0), "X-Goog-Algorithm=GOOG4-RSA-SHA256&X-Goog-Credential=signer%40test-project.iam.gserviceaccount.com%2F20260601%2Fauto%2Fstorage%2Fgoog4_request&X-Goog-Date=20260601T000000Z&X-Goog-Expires=604800&X-Goog-SignedHeaders=host&X-Goog-Signature=00", "", "", "")
	f.Add(uint8(2), "x-goog-algorithm=GOOG4-HMAC-SHA256&x-goog-expires=0", "", "", "")
	f.Add(uint8(1), "", "GOOG4-HMAC-SHA256 Credential=a/b/c/d/e, SignedHeaders=host, Signature=zz", "20260601T000000Z", "")
	f.Fuzz(func(t *testing.T, route uint8, rawQuery, authz, date, payload string) {
		if !validHeader(authz) || !validHeader(date) || !validHeader(payload) {
			return // no client sends it
		}
		u, q := routes[int(route)%len(routes)], requestQuery(rawQuery)
		code := get(t, u, q, authz, date, payload)
		if code >= 500 || credentialed(q, authz) && code < 400 {
			t.Fatalf("GET %s?%s with Authorization %q, X-Goog-Date %q, X-Goog-Content-Sha256 %q = %d", u, q, authz, date, payload, code)
		}
	})
}

// credentialed reports whether a request with query q and Authorization
// authz carries Credentials: an Authorization header other than the
// owner token (net/http trims its spaces and tabs), or a signed URL's
// algorithm, spelled as Cloud Storage reads it.
func credentialed(q, authz string) bool {
	if authz = strings.Trim(authz, " \t"); authz != "" {
		scheme, tok, _ := strings.Cut(authz, " ")
		return !strings.EqualFold(scheme, "Bearer") || tok != "owner"
	}
	v, _ := url.ParseQuery(q)
	for _, k := range []string{"X-Goog-Algorithm", "x-goog-algorithm", "X-Amz-Algorithm", "x-amz-algorithm"} {
		if v.Get(k) != "" {
			return true
		}
	}
	return false
}

// requestQuery escapes the bytes of q a request line may not hold.
func requestQuery(q string) string {
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		if c := q[i]; c <= ' ' || c >= 0x7f || c == '#' {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// validHeader reports whether v is a header value net/http sends.
func validHeader(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < ' ' && c != '\t' || c == 0x7f {
			return false
		}
	}
	return true
}
