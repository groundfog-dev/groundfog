# A path with a Dot-dot segment is redirected before the URL map sees it

The load balancer routed a path with a `..` segment as it was and forwarded the `..` to the backend, so `/x/../api/users` missed a `/api/` route and reached the default service, which might resolve the `..` itself and serve a path the URL map never routed to it (#1514). GCP's URL map concepts page says that for a request with `/../` "the load balancer transforms the URL by removing the path segment before the `..`" and answers with a 302, e.g. `/video/../abc` to `http://example.net/abc`, and that this redirect "isn't logged in Cloud Logging". We decided that every load balancer with a URL map answers a path with a Dot-dot segment (CONTEXT.md) with a 302 to the collapsed path before any host rule, path rule or route rule is matched. The page is silent on everything below; #1509 checks each point against GCP.

- **Only `..`.** `.` segments and repeated slashes are routed and forwarded unchanged. `%2E%2E` and other encoded forms are not Dot-dot segments, following ADR 0108.
- **One redirect** to the fully collapsed path, by RFC 3986's rule for `..`: each `..` removes the segment before it, even a `.` or an empty one, and a `..` at the root is dropped. `/a/b/../../c` goes to `/c`, `/a//../b` to `/a/b`, `/a/..` to `/`.
- **The rest of the URL is kept as the client sent it**: every other segment byte for byte, and the query string. The `Location` is absolute, from the request's scheme and `Host`.
- **Nothing in the URL map applies**: no header action, fault injection or custom error response. Every method gets the same 302 and body as the load balancer's configured redirects.
- **URL map tests and the admin test-route endpoint** report the same 302, since a test path behaves like the same bytes on the wire (ADR 0108).
- **Logging**: left out of the emulated Cloud Logging request log, as GCP does, but kept in the emulator's own request log.

## Considered options

- **Full RFC 3986 dot-segment removal**, `.` included. Envoy, which GCP's load balancer is built on, can do this, but GCP documents only `..`.
- **Also merging repeated slashes.** No GCP source.
- **Removing one segment per redirect**, as the docs' wording could be read. It sends a client through a chain of redirects for `/a/b/../../c` and no doc shows that.
- **Normalizing silently and routing the result**, without a redirect, as Envoy's `normalize_path` does. It contradicts the docs' 302.
