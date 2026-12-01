package gcs

import "encoding/json"

// SetRewriteChunk overrides the default bytes-per-rewrite-call for tests.
func SetRewriteChunk(n int64) func() {
	old := defaultRewriteChunk
	defaultRewriteChunk = n
	return func() { defaultRewriteChunk = old }
}

// SetAfterOverwriteLookup runs f between an object write's overwrite
// lookup and its commit transaction.
func (s *Service) SetAfterOverwriteLookup(f func()) { s.afterOverwriteLookup = f }

type jsonRaw = json.RawMessage
