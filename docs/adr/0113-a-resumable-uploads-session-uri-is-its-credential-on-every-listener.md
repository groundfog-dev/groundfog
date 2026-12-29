# A resumable upload's session URI is its credential, on every listener

Amends ADR 0021 and ADR 0112.

Cloud Storage lets whoever holds a resumable upload's session URI use it without further credentials. A server can therefore start an upload and hand a browser only the URI. A `--gfe-bind` listener answered those requests with 401 (#1534). On loopback they worked, but the object belonged to whoever sent the last chunk: the Default principal when the chunk carried no credentials, not the account that started the upload. Under `enforce`, a chunk with failed credentials was refused there too.

We decided that a session URI is a credential on every listener, whatever the IAM enforcement level:

- **It covers one upload only**: its chunks, status queries and cancels, on the XML API and the JSON API, however the session was started. A request that carries a session ID but asks for any other operation is checked as before.
- **Cloud Storage checks the session ID, not the listener.** The listener passes on every request with the form of a session request, and an unknown, cancelled or expired session gets 404, as on GCP. For a Delegated Project's bucket, the Linked Instance that holds the session answers.
- **Other credentials on such a request are ignored**, valid or not.
- **The request is attributed to the Principal that started the session**, which owns the object. When the Instance that answers the caller doesn't know that Principal, the Request log names nobody. A LAN caller still never gets the Default principal.
- **Permissions are checked when the session starts**, and not again.

## Considered options

- **Keep requiring a token on the LAN listener.** It keeps ADR 0021's boundary as it was, but it refuses callers that hold a credential Cloud Storage accepts, whom the listener exists to serve.
- **Have the listener look the session up, and answer 401 for an unknown one.** Fewer anonymous requests would reach Cloud Storage's handler. It differs from GCP, needs a second lookup over a link, and protects little, because a session ID can't be guessed.
- **A flag to turn it on.** Clients that work on GCP would fail until someone found the flag.
- **Attribute the request to whoever sends it.** An anonymous LAN caller has no Principal to give, and the object's owner would depend on who sent the last chunk.

## Consequences

- An anonymous LAN caller can now cause a write, though only of the object a credentialed caller chose when starting the session. Anyone who obtains a session URI can write that object, or cancel the upload, until the session ends.
- After an upload finishes, its session URI still answers with the object's metadata.
- Revoking the starter's permissions doesn't stop a session already started.
- Requests with a made-up session ID reach Cloud Storage's handler from the LAN, so they must leave nothing behind.
- That Cloud Storage gives the object to the Principal that started the session, and ignores other credentials on a real session, is not verified. We observed only that a made-up session ID gets 404 without credentials, and that a status query for one gets 404 with a bad token (2026-12-29). #1186 lists the cases to record.
