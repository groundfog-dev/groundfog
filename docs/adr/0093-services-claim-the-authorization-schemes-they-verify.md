# Services claim the Authorization schemes they verify

The API gateway resolves a Principal only from a Bearer token. Any other Authorization header, such as `Basic !!!` or `Token xyz`, was the Default principal's at every IAM level, `enforce` included, while an unknown Bearer token was refused (#1264). That contradicts Credentials, which are any non-empty Authorization header: credentials that resolve to no Principal have failed, and failed credentials are refused when IAM enforces. The gateway can't simply refuse every other scheme, though. Cloud Storage verifies its own V4 request signatures (`GOOG4-HMAC-SHA256`, `AWS4-HMAC-SHA256`, `GOOG4-RSA-SHA256`) after the gateway has passed the request on, and attributes them to the signing service account.

We decided that a Service claims the Authorization schemes it verifies itself, request by request: the gateway asks the Service that owns the route whether it verifies this request's Authorization header. A claimed request goes on as the Default principal's, and the Service resolves or refuses it. Under `enforce`, an unclaimed non-Bearer header, or a bare `Bearer` with no token, is refused as an unknown Bearer token is: 401 `UNAUTHENTICATED` with reason `ACCESS_TOKEN_TYPE_UNSUPPORTED`, over HTTP and gRPC alike. Under `audit` and `off` it stays the Default principal's. The Bearer scheme is matched case-insensitively (RFC 9110 §11.1), and `Bearer owner` is still no credentials (ADR 0092). Only Cloud Storage claims a scheme today, and only V4 signatures on XML API paths, as real GCS accepts them: in the Authorization header or, on a request without one, in the query string of a signed URL (#1353).

## Considered options

- **A global prefix allowlist** (`GOOG4-`, `AWS4-`) in the gateway. Simplest, but a signed header sent to Pub/Sub or to Cloud Storage's JSON API would be the Default principal's under `enforce`, where GCP refuses it.
- **Refuse every non-Bearer scheme under `enforce`.** Breaks header-signed Cloud Storage requests.
- **Leave non-Bearer schemes as the Default principal's.** Any client can skip IAM under `enforce` by sending a scheme the gateway doesn't read.
- **Make a request signature its own term, not Credentials.** It would need an exception in every rule about Credentials. Instead a signature is Credentials that the Service verifying it resolves.

## Consequences

- A new Service that verifies its own Authorization scheme must claim it, or its requests are refused under `enforce`.
- The LAN front end already asks Cloud Storage the same question before refusing a request, so both listeners agree on what a signature is.
- A request a Linked Instance forwarded keeps its asserted Principal; the gateway reads no scheme on it.
- A signed URL's query signature is Credentials too (#1353). A Workload caller that sends one is not a request without credentials (ADR 0092), so the signature alone decides it, and the Request log names the Principal the Service resolved, the signer, not the Default principal the gateway passed the request on as. A signed URL beside an Authorization header that isn't a signature is still decided by that header. For a Delegated Project, the Linked Instance verifies the signature and its Request log names the signer; the forwarding Instance's line names the Principal it asserted.
