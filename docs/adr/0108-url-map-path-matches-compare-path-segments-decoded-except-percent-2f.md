# URL map path matches compare Path segments, decoded except %2F

The URL map matched every path rule and route rule against the fully decoded request path, so a client's `%2F` counted as a `/`: `/a%2Fb` matched `fullPathMatch: "/a/b"`, and `/x/a%2Fb` missed `pathTemplateMatch: "/x/{v}"` (#1508). We decided that path matches compare Path segments (CONTEXT.md): the path is cut only at the `/` the client sent literally, and the rest of its percent-encoding is decoded. `regexMatch` is the exception and sees the path as the client sent it.

- **Prefix, full-path and path-rule matches** compare strings against the path with every percent-escape decoded except `%2F` and `%25`, which stay encoded with uppercase hex. `%25` stays encoded too, so that `/a%252Fb` doesn't become the same text as `/a%2Fb`. `/ol%64/x` still matches `prefixMatch: "/old/"`, and `/a%2Fb` doesn't match `/a/b`.
- **Template matches** split that same form on `/`, so a `{v}` or `*` takes exactly one Path segment. A template rewrite takes each captured value from the client's percent-encoded segments at the same positions.
- **`regexMatch`** runs on the path as the client sent it, the same input as `regexRewrite.pathPattern` (#1507). A regex can't tell a decoded `%2F` from a `/`, and this way one regex can both pick the route and rewrite the path.
- **Every path the URL map is given is read as the client sent it**: requests, the admin test-route endpoint and the URL map's `tests[].path`. A test path behaves like the same bytes on the wire.

This rests on GCP's docs ("%2F is not decoded" for path templates) and on GCP's load balancer being built on Envoy. It has not been checked against GCP; #1509 has a case for each kind of match.

## Considered options

- **Match on the path as the client sent it, with no decoding**, as Envoy does by default. Then `/ol%64/x` would no longer match `prefixMatch: "/old/"`, `ignoreCase` would miss `%44`, and a client that encodes an ordinary letter would get a different route than a person reading the URL expects. It would also contradict #1505, which cuts a client-encoded prefix such as `/ol%64/` off the path sent to the backend.
- **Keep matching on the decoded path**, and keep encoding only in what is forwarded. `%2F` would still count as a segment boundary, which is the bug.

## Consequences

- A route rule can't match a `%2F` by writing a `/`. It has to write `%2F` (any hex case matches) or use `regexMatch`.
- A `regexMatch` written for decoded text misses a path where the client encoded part of it (`/ap%69/x` doesn't match `/api/.*`).
- The admin test-route endpoint and URL map tests reject a path with an invalid percent-escape, which a real request can't reach the URL map with.
