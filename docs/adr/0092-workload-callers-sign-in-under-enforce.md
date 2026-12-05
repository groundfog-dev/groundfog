# Workload callers sign in under enforce

A request with no credentials, or with the `owner` token, is the Default principal on the API gateway, and with #1244 on the registry's loopback listener too. That rule is meant for the person at the keyboard. Pods and Cloud Build steps reached the same listeners through the relays the Instance put in their way, so under `enforce` a workload that didn't sign in got the Default principal's rights, and Workload Identity and service account grants could be skipped without anyone noticing (#1263). We decided that a Workload caller is never the Default principal under `enforce`. Its request without credentials, or with `owner` as a Bearer token or a Basic password, gets 401: GCP's `UNAUTHENTICATED` "Request is missing required authentication credential…" with reason `CREDENTIALS_MISSING` on the gateway, and a Bearer challenge on the registry. Under `audit` the request is still the Default principal, and the would-be refusal is logged. `off` is unchanged.

The Instance tells Workload callers apart by the listener they arrive on, as it already does for LAN listeners (ADR 0011). The Google front end and Artifact Registry each get a second endpoint, which marks every request that reaches it as a Workload caller's. The relays the Instance runs for workloads use those endpoints: a GKE node's port 443 and registry proxy, and the Build agent's. Host mode, the Registry relay (ADR 0043), kube-apiserver's admission webhook calls and host processes keep the existing endpoints, because they carry Host clients' traffic.

A GKE node's registry proxy adds the node service account's token only to the node's own requests, which are containerd's image pulls. A pod's request passes through as it was sent, as the Build agent's proxy already does with each step's own token. On GCP only node image pulls run as the node service account.

## Considered options

- **Tell nothing apart.** This was #1244's first brief: the registry's loopback listener couldn't tell relay traffic from host traffic, and the gateway already let pods through as the Default principal. Rejected because it leaves Workload Identity untestable under `enforce` for every API.
- **A PROXY-protocol header from each relay.** One listener, with each relay saying where a connection came from. It needs parsing on every connection and trusts the relay no more than a separate listener does.
- **Refuse `owner` only in the registry proxies.** Cheap, but anonymous requests by real hostname through port 443 skip those proxies, and the gateway is untouched.
- **Registry only.** Leaves GCS, Pub/Sub and every other API open to the same bypass.

## Consequences

- This is about behaving like GCP, not about stopping a hostile workload. The workload endpoints sit on the services network beside the Host-client ones, so a workload that dials the Instance's internal addresses directly can still reach a Host-client listener. Stopping that would take network policy on the services network.
- The OAuth2 refresh token grant follows the same rule (#1284). gcpemu issues no refresh tokens, so the one a client sends only names a Principal. Under `enforce` a Workload caller is refused every refresh token grant with `400 invalid_grant` ("Bad Request", as Google answers a refresh token it didn't issue), and under `audit` the would-be refusal is logged. Host clients, the Web console's policy simulator among them, keep the grant.
- Workloads that relied on anonymous calls under `enforce` now need credentials: Workload Identity, a node service account, or a key.
- Cloud Storage decides a bucket's existence before any permission (#1354), so a request on a bucket the Instance doesn't have gets 404 for every caller, as on GCP, and the README's advice for public buckets such as proxy.golang.org's holds. A signature Cloud Storage verifies is still checked first, as on GCP. An unclaimed one, such as the V2 signed URL proxy.golang.org redirects to, gets 404 too, unlike GCP's `SignatureDoesNotMatch`: the Instance cannot verify Google's signature, and a 404 lets clients fall back.
