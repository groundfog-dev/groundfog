package gcs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// aws-chunked upload bodies (#1251). An S3 client may frame an XML API
// upload body as aws-chunked data (docs.aws.amazon.com/AmazonS3/latest/API/
// sigv4-streaming.html): each chunk is its size in hex, optionally
// ";chunk-signature=…", CRLF, the data and CRLF; a zero-size chunk ends
// the data and may be followed by trailer headers such as an
// x-amz-checksum-* and a blank line. aws-cli 2.42 sends every upload so,
// with Content-Encoding: aws-chunked and a checksum trailer
// (STREAMING-UNSIGNED-PAYLOAD-TRAILER).
//
// Cloud Storage accepts Content-Encoding: aws-chunked, stores the decoded
// data and does not keep aws-chunked as the object's Content-Encoding
// (docs.cloud.google.com/storage/docs/reference-headers). The reference
// names only that header, not a STREAMING- payload hash alone, and says
// nothing of chunk signatures or trailers, nor of a missing
// x-amz-decoded-content-length. So the emulator decodes the data, checks
// it against x-amz-decoded-content-length when one is sent, and checks
// neither chunk signatures nor trailer checksums, until a Conformance suite
// Recording shows what Cloud Storage does (#1251).

// awsChunkedLineMax bounds a chunk header or trailer line.
const awsChunkedLineMax = 4096

// decodeAWSChunked replaces the body of an aws-chunked request with its
// decoded data and drops aws-chunked from its Content-Encoding, which the
// XML API then keeps as object metadata. A resumable upload's chunks are
// left alone: their Content-Range counts the bytes as sent. It writes an
// error and returns false for a malformed x-amz-decoded-content-length.
func decodeAWSChunked(w http.ResponseWriter, r *http.Request) bool {
	chunked, enc := awsChunkedEncoding(r.Header.Get("Content-Encoding"))
	if !chunked || r.URL.Query().Has("upload_id") {
		return true
	}
	decoded := int64(-1)
	if v := r.Header.Get("X-Amz-Decoded-Content-Length"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			xmlError(w, errInvalid("Invalid x-amz-decoded-content-length header: %q.", v))
			return false
		}
		decoded = n
	}
	r.Body = io.NopCloser(newAWSChunkedReader(r.Body, decoded))
	r.ContentLength = decoded // -1, unknown, when none was sent
	if enc == "" {
		r.Header.Del("Content-Encoding")
	} else {
		r.Header.Set("Content-Encoding", enc)
	}
	return true
}

// awsChunkedEncoding reports whether Content-Encoding enc names
// aws-chunked, and the encodings in enc other than aws-chunked.
func awsChunkedEncoding(enc string) (chunked bool, rest string) {
	var others []string
	for e := range strings.SplitSeq(enc, ",") {
		switch e = strings.TrimSpace(e); {
		case strings.EqualFold(e, "aws-chunked"):
			chunked = true
		case e != "":
			others = append(others, e)
		}
	}
	return chunked, strings.Join(others, ",")
}

// awsChunkedReader reads the data of an aws-chunked body. decoded is the
// x-amz-decoded-content-length the data must have, or -1 if none was sent.
type awsChunkedReader struct {
	br      *bufio.Reader
	decoded int64
	n       int64 // data bytes read so far
	left    int64 // data bytes left in the current chunk
	done    bool
	err     error
}

func newAWSChunkedReader(body io.Reader, decoded int64) *awsChunkedReader {
	return &awsChunkedReader{br: bufio.NewReaderSize(body, awsChunkedLineMax), decoded: decoded}
}

// errAWSChunked is wrapped by every error for a malformed body, which an
// upload reports as a 400.
var errAWSChunked = errors.New("malformed aws-chunked body")

func (a *awsChunkedReader) Read(p []byte) (int, error) {
	if a.err != nil {
		return 0, a.err
	}
	for a.left == 0 && !a.done {
		if a.err = a.nextChunk(); a.err != nil {
			return 0, a.err
		}
	}
	if a.done {
		a.err = io.EOF
		if a.decoded >= 0 && a.n != a.decoded {
			a.err = fmt.Errorf("%w: %d bytes of data, but x-amz-decoded-content-length is %d", errAWSChunked, a.n, a.decoded)
		}
		return 0, a.err
	}
	if int64(len(p)) > a.left {
		p = p[:a.left]
	}
	n, err := io.ReadFull(a.br, p)
	a.n += int64(n)
	a.left -= int64(n)
	if err != nil {
		a.err = fmt.Errorf("%w: a chunk ends early", errAWSChunked)
		return n, a.err
	}
	if a.decoded >= 0 && a.n > a.decoded {
		a.err = fmt.Errorf("%w: more data than x-amz-decoded-content-length %d", errAWSChunked, a.decoded)
		return n, a.err
	}
	if a.left == 0 {
		if line, err := a.line(); err != nil || len(line) != 0 {
			a.err = fmt.Errorf("%w: no CRLF after a chunk's data", errAWSChunked)
			return n, a.err
		}
	}
	return n, nil
}

// nextChunk reads a chunk header; for the final, zero-size chunk it also
// reads the trailer through its blank line.
func (a *awsChunkedReader) nextChunk() error {
	line, err := a.line()
	if err != nil {
		return err
	}
	size, _, _ := bytes.Cut(line, []byte(";"))
	n, err := strconv.ParseInt(string(bytes.TrimSpace(size)), 16, 64)
	if err != nil || n < 0 {
		return fmt.Errorf("%w: chunk size %q", errAWSChunked, size)
	}
	if n > 0 {
		a.left = n
		return nil
	}
	for {
		line, err := a.line()
		if err != nil {
			return err
		}
		if len(line) == 0 {
			a.done = true
			return nil
		}
	}
}

// line reads one CRLF-terminated line, without the CRLF.
func (a *awsChunkedReader) line() ([]byte, error) {
	line, err := a.br.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return nil, fmt.Errorf("%w: a line is longer than %d bytes", errAWSChunked, awsChunkedLineMax)
	case err != nil:
		return nil, fmt.Errorf("%w: the body ends before its final chunk", errAWSChunked)
	case !bytes.HasSuffix(line, []byte("\r\n")):
		return nil, fmt.Errorf("%w: a line ends without CRLF", errAWSChunked)
	}
	return line[:len(line)-2], nil
}
