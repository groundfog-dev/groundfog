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

// UploadStep is a point in a resumable upload's requests.
type UploadStep = uploadStep

// The steps SetAtUploadStep reports.
const (
	UploadLocking   = uploadLocking
	UploadAdopted   = uploadAdopted
	UploadCommitted = uploadCommitted
)

// SetAtUploadStep runs f at each step of a resumable upload's requests.
func (s *Service) SetAtUploadStep(f func(UploadStep)) { s.atUploadStep = f }

// UploadLocked reports whether a request for the upload session id that
// arrived now would wait for another.
func (s *Service) UploadLocked(id string) bool {
	sess := s.session(id, false)
	if !sess.mu.TryLock() {
		return true
	}
	sess.mu.Unlock()
	return false
}

type jsonRaw = json.RawMessage
