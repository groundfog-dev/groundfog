package gcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// #1311: the aws-chunked decoder reads an XML API upload body as the client
// sent it, so it is fuzzed. `just fuzz` runs each target briefly; the seeds
// run as ordinary tests.

// readAWSChunked decodes body, reading at most step bytes a call.
func readAWSChunked(body []byte, decoded int64, step int) ([]byte, error) {
	r := newAWSChunkedReader(bytes.NewReader(body), decoded)
	var out []byte
	buf := make([]byte, step)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// FuzzAWSChunkedReader: whatever the body, the decoder returns no more
// data than it was sent, every failure is errAWSChunked, a success has the
// x-amz-decoded-content-length sent, and how much a caller reads at a
// time changes nothing.
func FuzzAWSChunkedReader(f *testing.F) {
	const sig = ";chunk-signature=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, s := range []struct {
		body    string
		decoded int64
	}{
		{"8\r\n\x00\x01\x02\xfe\xff\n\r\x00\r\n0\r\nx-amz-checksum-crc64nvme:Lo8Pq9ZMbaE=\r\n\r\n", 8},
		{"5\r\nhello\r\n1\r\n \r\nA\r\n0123456789\r\n0\r\n\r\n", 16},
		{"5" + sig + "\r\nhello\r\n0" + sig + "\r\n\r\n", 5},
		{"3\r\nabc\r\n0\r\nx-amz-checksum-crc32c:wyZ6Hw==\r\n\r\n", -1},
		{"0\r\n\r\n", 0},
		{"zz\r\nabc\r\n0\r\n\r\n", 3},
		{"3\r\nabcd\r\n0\r\n\r\n", 3},
		{"8\r\nabc", 8},
		{"3\r\nabc\r\n0\r\n\r\n", 2},
		{"ffffffffffffffffff\r\nabc\r\n0\r\n\r\n", -1},
		{"-1\r\n\r\n", -1},
		{"7fffffffffffffff\r\nabc\r\n", -1},
		{strings.Repeat("0", awsChunkedLineMax+1) + "\r\n", -1},
	} {
		f.Add([]byte(s.body), s.decoded, uint8(1))
	}
	f.Fuzz(func(t *testing.T, body []byte, decoded int64, step uint8) {
		if decoded < -1 {
			decoded = -1 // decodeAWSChunked refuses a negative length itself
		}
		n := int(step)%64 + 1
		all, errAll := readAWSChunked(body, decoded, 32<<10)
		some, errSome := readAWSChunked(body, decoded, n)
		for _, r := range []struct {
			data []byte
			err  error
		}{{all, errAll}, {some, errSome}} {
			if len(r.data) > len(body) {
				t.Fatalf("decoded %d bytes from a %d-byte body", len(r.data), len(body))
			}
			if r.err != nil && !errors.Is(r.err, errAWSChunked) {
				t.Fatalf("error %v is not an errAWSChunked", r.err)
			}
			if r.err == nil && decoded >= 0 && int64(len(r.data)) != decoded {
				t.Fatalf("decoded %d bytes with no error; x-amz-decoded-content-length is %d", len(r.data), decoded)
			}
		}
		if (errAll == nil) != (errSome == nil) {
			t.Fatalf("whole reads: %v; reads of %d bytes: %v", errAll, n, errSome)
		}
		if errAll == nil && !bytes.Equal(all, some) {
			t.Fatalf("whole reads decode %q; reads of %d bytes %q", all, n, some)
		}
	})
}

// FuzzAWSChunkedRoundTrip: data framed as aws-chunked, in chunks of any
// size, signed or not, with or without a trailer, decodes to that data.
func FuzzAWSChunkedRoundTrip(f *testing.F) {
	f.Add([]byte("hello world"), uint16(5), true, "x-amz-checksum-crc32c:wyZ6Hw==")
	f.Add([]byte{}, uint16(1), false, "")
	f.Add([]byte("\r\n0\r\n\r\n"), uint16(2), false, "")
	f.Add(bytes.Repeat([]byte{0xff}, 70000), uint16(65535), true, "x-amz-checksum-crc64nvme:Lo8Pq9ZMbaE=")
	f.Fuzz(func(t *testing.T, data []byte, size uint16, signed bool, trailer string) {
		chunk := max(int(size), 1)
		ext := ""
		if signed {
			ext = ";chunk-signature=" + strings.Repeat("0", 64)
		}
		var b bytes.Buffer
		for rest := data; len(rest) > 0; {
			n := min(chunk, len(rest))
			fmt.Fprintf(&b, "%x%s\r\n%s\r\n", n, ext, rest[:n])
			rest = rest[n:]
		}
		fmt.Fprintf(&b, "0%s\r\n", ext)
		// A trailer is header lines: none blank or with a line break,
		// none longer than a line may be.
		for line := range strings.SplitSeq(trailer, "\n") {
			if line = strings.TrimRight(line, "\r"); line != "" && !strings.Contains(line, "\r") && len(line) < awsChunkedLineMax-2 {
				b.WriteString(line)
				b.WriteString("\r\n")
			}
		}
		b.WriteString("\r\n")
		for _, decoded := range []int64{-1, int64(len(data))} {
			got, err := io.ReadAll(newAWSChunkedReader(bytes.NewReader(b.Bytes()), decoded))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("x-amz-decoded-content-length %d: decoded %d bytes, %v; want the %d sent", decoded, len(got), err, len(data))
			}
		}
	})
}
