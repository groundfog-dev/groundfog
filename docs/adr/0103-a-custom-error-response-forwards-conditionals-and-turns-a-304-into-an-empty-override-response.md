# A Custom error response forwards conditionals and turns a 304 into an empty override response

GCP passes a request's conditional headers on to a Custom error response's fetch of its page. When that fetch answers `304`, the override code turns it into, for example, an empty `200`. Measured 2026-12-06 on a backend bucket behind Cloud CDN, it blanks a SPA whose `index.html` is cached (#1369). The emulator first removed conditionals (#844), which hid this. We copy GCP's behaviour, bug included, so that the failure can be reproduced locally. The fetch takes `If-None-Match`, `If-Modified-Since`, `If-Match` and `If-Unmodified-Since` from the request that reaches the error policy: the client's own without Cloud CDN, the cache's revalidation with it. `Range` and `If-Range` are still removed.

## Considered options

- **Keep removing conditionals, as since #844.** Every response is a full page, which is what a developer wants, but a SPA that works against the emulator goes blank in GCP, and nothing local shows why.

## Consequences

- A `304` with no override code is passed to the client as it is. This hasn't been checked against GCP. If GCP differs, the emulator follows GCP.
- A `304` is now a served page, not one of ADR 0048's non-2xx failed fetches. A `412` or any other non-2xx answer is still a failed fetch.
- A backend bucket's error object never answers `412`: Cloud Storage's website serving in the emulator checks only `If-None-Match` and `If-Modified-Since`.
- With Cloud CDN, a stale Custom error response entry is revalidated against the error page and can be replaced by an empty body, as in GCP.
