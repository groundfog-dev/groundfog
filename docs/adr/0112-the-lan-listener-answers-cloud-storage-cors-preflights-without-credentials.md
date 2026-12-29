# The LAN listener answers Cloud Storage's CORS preflights without credentials

Amends ADR 0021 and ADR 0111. Amended by ADR 0113, under which a resumable session's chunks need no other credentials.

A `--gfe-bind` listener admits only requests with credentials the Instance issued or Cloud Storage verifies, apart from ADR 0021's two exceptions. Browsers never send credentials on a CORS preflight, so the listener answered it with 401, and a browser app on another machine failed even though it held a valid token (#1531). Cloud Storage answers an anonymous preflight on both of its APIs.

We decided that the listener also passes Cloud Storage's CORS preflights on without credentials:

- **Only a preflight**: an `OPTIONS` request with both `Origin` and `Access-Control-Request-Method`, to `storage.googleapis.com`, or to a JSON API path on `www.googleapis.com`. Every other request is checked as before.
- **It has no Principal.** A LAN caller never gets the Default principal, and the Request log names nobody.
- **It is answered from the Instance's own state.** A preflight for a bucket the Instance doesn't have is never a Read-through.
- **Trusted origins don't apply to LAN callers.** The JSON API answers every origin there, as on GCP, and `--trusted-origins` changes nothing. ADR 0111 restricts origins because a page could act as the Default principal without a token. On this listener a page needs a token of its own.
- **The listener's own 401 for Cloud Storage carries CORS headers**, as Cloud Storage's does, so that a page can tell an expired token from a network failure. The XML API's follow the bucket's CORS configuration.

## Considered options

- **Keep refusing until a user reports a failing client**, the rule by which #708 was declined. That request was for callers without credentials. This refusal breaks callers that have them, whom the listener exists to serve.
- **Apply Trusted origins here too.** It would be one rule everywhere, but it would protect nothing on this listener, and apps that work on GCP would fail until configured.
- **Send preflights for buckets the Instance doesn't have to real Google.** The request that follows usually carries a token, which must never reach Google.

## Consequences

- Anyone on the LAN can test which origins, methods and headers a bucket's CORS configuration allows. They already could, by adding a made-up signature to the preflight's URL. On the XML API, a missing bucket gets the same answer as one whose configuration doesn't match.
- A resumable session's chunks still need credentials on this listener, although Cloud Storage accepts the session URI alone.
