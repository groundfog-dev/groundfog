# The Admin API answers only the developer, on loopback too

Amends ADR 0006.

ADR 0006 left the Admin API and the Web console open on loopback, on the grounds that only the developer can reach a loopback port. Two other parties can. A web page open in the developer's browser can send `/_emu/` a cross-site request: a `text/plain` POST needs no CORS preflight, and the Admin API parses JSON whatever the `Content-Type`. A Workload caller reaches the API gateway through the workload Service endpoint, which served `/_emu/` for any `Host` once the TLS server name was a Google API name. Either could POST a seed file that read host files into a bucket (GHSA-xjqw-9m4g-r8v7, GHSA-6fg3-j98p-r2jp). A third route went through the console's own origin. The API gateway served GCS objects with their uploader's `Content-Type`, so HTML that a Workload caller or a LAN peer uploaded ran with the console's rights when the developer opened it (GHSA-789m-hpv9-p359).

We decided that the Admin API and the Web console answer only the developer, wherever the API gateway is bound:

- **They refuse cross-site requests.** `/_emu/` and `/console/` sit behind Go's `http.CrossOriginProtection`, which refuses a non-safe request whose `Sec-Fetch-Site` or `Origin` names another origin. The CLI sends neither header, so it is unaffected. The public GCP API paths stay outside it, because browser apps call GCS with CORS, as they do on GCP.
- **A Google front end never serves them.** Every front-end listener refuses `/_emu` and `/console`, as the LAN front end already did. On GCP `storage.googleapis.com/_emu` doesn't exist, and nothing in gcpemu reaches the Admin API through a front end.
- **The console's origin serves no Untrusted input as active content.** Every response the API gateway's port serves on the console's origin carries `Content-Security-Policy: sandbox` and `X-Content-Type-Options: nosniff`. That covers GCS media and XML object reads, a Delegated Project's forwarded responses, and any service added later. The console and the Admin API themselves are left out, and so is gRPC, which no browser renders. Responses through a Google front end or to a Host mode hostname stay header-for-header like GCP's, because those origins aren't the console's.

## Considered options

- **The Admin token on loopback too.** This closes the cross-site and Workload routes, but every script, test and the setup-gcpemu Action would need the token, and ADR 0006 kept loopback token-free for that reason. Uploaded HTML would still run with the cookie the console set.
- **A separate origin for the console and the Admin API.** A port of their own would make uploaded content cross-origin by construction, which is cleaner than a header. But every printed URL, the CLI's discovery and the Action change with it, which is too large for a patch release. It stays open if the headers turn out not to be enough.
- **Checking `Content-Type: application/json` on Admin API bodies.** This forces a CORS preflight on JSON POSTs, but each handler must check it, and a new one that forgets is open again. The origin check sits at one point in front of every route. Safe methods (GET, HEAD) pass both checks, so an Admin API GET must keep having no side effects.

## Consequences

- Clients of the API gateway's port now see two headers GCP doesn't send, on every response but the console's and the Admin API's. SDKs ignore them. Only a browser opening HTML straight from the gateway behaves differently.
- Covering the whole origin rather than GCS's object routes alone was chosen because the gateway shouldn't need to know which routes serve uploaded content. A future service that does gets the headers without anyone having to remember.
- ADR 0006's note that the Admin token guards the Google front end's path into the API gateway no longer applies: a front end doesn't reach the Admin API at all, with or without the token.
- A new route under `/_emu/` or `/console/` gets these protections without extra work. A new listener that forwards to the API gateway must refuse them as the front ends do.
