package gcs

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// An aws-chunked body decodes to its chunks' data, whether its chunks are
// unsigned or carry chunk signatures and whatever trailer follows them
// (#1251).
func TestAWSChunkedReader(t *testing.T) {
	const sig = ";chunk-signature=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name, body string
		decoded    int64
		want       string
	}{
		{"unsigned with a checksum trailer", "8\r\n\x00\x01\x02\xfe\xff\n\r\x00\r\n0\r\nx-amz-checksum-crc64nvme:Lo8Pq9ZMbaE=\r\n\r\n", 8, "\x00\x01\x02\xfe\xff\n\r\x00"},
		{"several chunks", "5\r\nhello\r\n1\r\n \r\nA\r\n0123456789\r\n0\r\n\r\n", 16, "hello 0123456789"},
		{"signed chunks", "5" + sig + "\r\nhello\r\n0" + sig + "\r\n\r\n", 5, "hello"},
		{"signed trailer", "3\r\nabc\r\n0\r\nx-amz-checksum-crc32c:wyZ6Hw==\r\nx-amz-trailer-signature:" + strings.Repeat("a", 64) + "\r\n\r\n", 3, "abc"},
		{"empty", "0\r\n\r\n", 0, ""},
		{"no decoded length", "3\r\nabc\r\n0\r\n\r\n", -1, "abc"},
		{"upper-case hex size", "C\r\ntwelve bytes\r\n0\r\n\r\n", 12, "twelve bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := io.ReadAll(newAWSChunkedReader(strings.NewReader(tt.body), tt.decoded))
			if err != nil || string(got) != tt.want {
				t.Fatalf("decoded = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// A body that is not aws-chunked data, or whose decoded size is not its
// x-amz-decoded-content-length, is refused rather than stored (#1251).
func TestAWSChunkedReaderRefuses(t *testing.T) {
	tests := []struct {
		name, body string
		decoded    int64
	}{
		{"size not hex", "zz\r\nabc\r\n0\r\n\r\n", 3},
		{"no CRLF after the data", "3\r\nabcd\r\n0\r\n\r\n", 3},
		{"truncated data", "8\r\nabc", 8},
		{"no final chunk", "3\r\nabc\r\n", 3},
		{"no blank line after the trailer", "3\r\nabc\r\n0\r\nx-amz-checksum-crc32c:wyZ6Hw==\r\n", 3},
		{"shorter than decoded length", "3\r\nabc\r\n0\r\n\r\n", 4},
		{"longer than decoded length", "3\r\nabc\r\n0\r\n\r\n", 2},
		{"chunk size overflows", "ffffffffffffffffff\r\nabc\r\n0\r\n\r\n", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := io.ReadAll(newAWSChunkedReader(strings.NewReader(tt.body), tt.decoded)); !errors.Is(err, errAWSChunked) {
				t.Fatalf("decoded %q, %v; want an errAWSChunked", got, err)
			}
		})
	}
}

// A request is aws-chunked when its Content-Encoding names aws-chunked;
// aws-chunked is dropped from the Content-Encoding kept as object
// metadata, and the encodings after it stay (#1251).
func TestAWSChunkedEncoding(t *testing.T) {
	tests := []struct {
		enc     string
		chunked bool
		rest    string
	}{
		{"aws-chunked", true, ""},
		{"aws-chunked,gzip", true, "gzip"},
		{"aws-chunked, gzip", true, "gzip"},
		{"AWS-Chunked", true, ""},
		{"gzip", false, "gzip"},
		{"", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.enc, func(t *testing.T) {
			if chunked, rest := awsChunkedEncoding(tt.enc); chunked != tt.chunked || rest != tt.rest {
				t.Errorf("awsChunkedEncoding(%q) = %v, %q; want %v, %q", tt.enc, chunked, rest, tt.chunked, tt.rest)
			}
		})
	}
}
