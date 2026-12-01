package gcs_test

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
)

// awsChunked frames data as one aws-chunked chunk with a checksum trailer,
// as aws-cli 2.42 sends an upload body (STREAMING-UNSIGNED-PAYLOAD-TRAILER).
func awsChunked(data string) string {
	return fmt.Sprintf("%x\r\n%s\r\n0\r\nx-amz-checksum-crc64nvme:AAAAAAAAAAA=\r\n\r\n", len(data), data)
}

// An XML API upload with Content-Encoding: aws-chunked stores the decoded
// data, and aws-chunked is not kept as the object's Content-Encoding
// (docs.cloud.google.com/storage/docs/reference-headers: "The value
// aws-chunked is not stored as part of an object's metadata."). That holds
// for a PUT, a multipart upload's parts and a gzip object (#1251).
func TestXMLAWSChunkedUploads(t *testing.T) {
	inst := start(t)
	base := "http://" + inst.Endpoint("gcs")
	if code, _, b := do(t, "PUT", base+"/chunked", nil, map[string]string{"X-Goog-Project-Id": testProject}); code != 200 {
		t.Fatalf("create = %d %s", code, b)
	}
	chunked := func(data, enc string) map[string]string {
		return map[string]string{
			"Content-Encoding":             enc,
			"X-Amz-Content-Sha256":         "STREAMING-UNSIGNED-PAYLOAD-TRAILER",
			"X-Amz-Decoded-Content-Length": fmt.Sprint(len(data)),
			"X-Amz-Trailer":                "x-amz-checksum-crc64nvme",
		}
	}
	// meta checks an object's size and its JSON API Content-Encoding.
	meta := func(name string, size int, wantEnc string) {
		t.Helper()
		_, _, b := do(t, "GET", inst.GatewayURL()+"/storage/v1/b/chunked/o/"+name, nil, nil)
		var obj struct {
			Size            string `json:"size"`
			ContentEncoding string `json:"contentEncoding"`
		}
		_ = json.Unmarshal(b, &obj)
		if obj.Size != fmt.Sprint(size) || obj.ContentEncoding != wantEnc {
			t.Errorf("%s metadata = %s, want size %d and contentEncoding %q", name, b, size, wantEnc)
		}
	}
	// stored checks an object's bytes and that it has no Content-Encoding.
	stored := func(name, want string) {
		t.Helper()
		if code, _, b := do(t, "GET", base+"/chunked/"+name, nil, nil); code != 200 || string(b) != want {
			t.Errorf("GET %s = %d %q, want %q", name, code, b, want)
		}
		meta(name, len(want), "")
	}

	data := "small from aws\x00\xff\n"
	if code, _, b := do(t, "PUT", base+"/chunked/put.bin", strings.NewReader(awsChunked(data)), chunked(data, "aws-chunked")); code != 200 {
		t.Fatalf("PUT = %d %s", code, b)
	}
	stored("put.bin", data)

	// The encodings after aws-chunked are the object's.
	if code, _, b := do(t, "PUT", base+"/chunked/kept.gz", strings.NewReader(awsChunked("gz")), chunked("gz", "aws-chunked,gzip")); code != 200 {
		t.Fatalf("PUT aws-chunked,gzip = %d %s", code, b)
	}
	meta("kept.gz", 2, "gzip")

	// Multipart upload parts.
	code, _, b := do(t, "POST", base+"/chunked/mpu.bin?uploads", nil, nil)
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(b, &init); err != nil || code != 200 {
		t.Fatalf("initiate = %d %s", code, b)
	}
	var parts strings.Builder
	for i, part := range []string{"part-one|", "part-two"} {
		code, h, b := do(t, "PUT", fmt.Sprintf("%s/chunked/mpu.bin?partNumber=%d&uploadId=%s", base, i+1, init.UploadID),
			strings.NewReader(awsChunked(part)), chunked(part, "aws-chunked"))
		if code != 200 {
			t.Fatalf("part %d = %d %s", i+1, code, b)
		}
		fmt.Fprintf(&parts, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", i+1, h.Get("ETag"))
	}
	if code, _, b := do(t, "POST", base+"/chunked/mpu.bin?uploadId="+init.UploadID,
		strings.NewReader("<CompleteMultipartUpload>"+parts.String()+"</CompleteMultipartUpload>"), nil); code != 200 {
		t.Fatalf("complete = %d %s", code, b)
	}
	stored("mpu.bin", "part-one|part-two")
}

// An aws-chunked upload whose body is not chunked data, or does not decode
// to its x-amz-decoded-content-length, is refused with 400 and nothing is
// stored (#1251).
func TestXMLAWSChunkedRefused(t *testing.T) {
	inst := start(t)
	base := "http://" + inst.Endpoint("gcs")
	if code, _, b := do(t, "PUT", base+"/chunked-bad", nil, map[string]string{"X-Goog-Project-Id": testProject}); code != 200 {
		t.Fatalf("create = %d %s", code, b)
	}
	for _, tc := range []struct{ name, body, decoded string }{
		{"not-chunked", "plain bytes", "11"},
		{"wrong-length", awsChunked("abc"), "4"},
		{"bad-length-header", awsChunked("abc"), "three"},
	} {
		code, _, b := do(t, "PUT", base+"/chunked-bad/"+tc.name, strings.NewReader(tc.body),
			map[string]string{"Content-Encoding": "aws-chunked", "X-Amz-Decoded-Content-Length": tc.decoded})
		if code != 400 {
			t.Errorf("%s: PUT = %d %s, want 400", tc.name, code, b)
		}
		if code, _, _ := do(t, "GET", base+"/chunked-bad/"+tc.name, nil, nil); code != 404 {
			t.Errorf("%s: GET after the refused PUT = %d, want 404", tc.name, code)
		}
	}
}
