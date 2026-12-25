# URL map path matches use the path as the client sent it

The URL map matched every path rule and route rule against the fully decoded request path, so a client's `%2F` counted as a `/`: `/a%2Fb` matched `fullPathMatch: "/a/b"`, and `/x/a%2Fb` missed `pathTemplateMatch: "/x/{v}"` (#1508). We decided that every path match uses the path as the client sent it, with no percent-encoding decoded. A path template therefore splits only at the `/` the client sent literally, and a `{v}` or `*` takes exactly one Path segment (CONTEXT.md).

GCP's docs say, for path templates, "Requests are not percent-encoding normalized" and "a URL with a percent-encoded slash character (%2F) is not decoded". GCP's load balancer is built on Envoy, which matches the raw `:path` by default. The docs say nothing about decoding for `prefixMatch`, `fullPathMatch`, `regexMatch` or path rules, and we apply the same rule to all of them. This has not been checked against GCP; #1509 has a case for each kind of match.

- **Every kind of match**: prefix, full path, regex, template and path rules' `paths`. `regexMatch` gets the same input as `regexRewrite.pathPattern` (#1507), so one regex can both pick the route and rewrite the path.
- **`ignoreCase`** lowercases the path as sent, so `%2f` matches `%2F`, but `%44` doesn't match `d`. Without it, `%2f` and `%2F` differ.
- **A template rewrite** takes each captured value straight from the client's path, encoding and all.
- **Every path the URL map is given is read as the client sent it**: requests, the admin test-route endpoint and the URL map's `tests[].path`. A test path behaves like the same bytes on the wire.
- **A path with a Dot-dot segment** never reaches matching: the load balancer redirects it first (ADR 0109).

## Considered options

- **Decode everything except `%2F` (and `%25`) before matching**, so that `/ol%64/x` still matches `prefixMatch: "/old/"`. It was chosen at first, then dropped once GCP's "not percent-encoding normalized" was read: it has no source behind it, and needs a matching form of the path that no client or GCP doc describes.
- **Raw matching for templates only**, where the docs speak, and decoded matching elsewhere. Two rules for one path, with no source for the second.
- **Keep matching on the decoded path**, and keep encoding only in what is forwarded. `%2F` would still count as a segment boundary, which is the bug.

## Consequences

- A client that percent-encodes an ordinary character gets a different route: `/ol%64/x` doesn't match `prefixMatch: "/old/"`, and `/ap%69/x` doesn't match `regexMatch: "/api/.*"`. #1505's criteria for a prefix the client percent-encoded hold only until #1508 lands.
- A route can match a client's `%2F` only by writing `%2F` with the same hex case, by `ignoreCase`, or with `regexMatch`.
- The admin test-route endpoint and URL map tests reject a path with an invalid percent-escape, which a real request can't reach the URL map with.
