# Only Trusted origins may use the Cloud Storage JSON API from a browser

Amends ADR 0101. Amended by ADR 0112, under which a `--gfe-bind` listener answers preflights, from every origin.

Cloud Storage always allows CORS requests on its JSON API, from every origin and whatever the bucket's CORS configuration says. groundfog answered a JSON API preflight with 404 and sent no CORS headers, so a browser app on another origin worked on GCP and failed locally (#1528). Copying GCP exactly is not safe here. On GCP a page needs an access token, but groundfog attributes a request without credentials, and below `enforce` one with failed credentials, to the Default principal. Any website open in the developer's browser could then read, change and delete everything in Cloud Storage.

We decided that a browser may use the JSON API only from a Trusted origin (CONTEXT.md):

- **Loopback origins are always trusted**: `localhost`, `*.localhost`, `127.0.0.0/8` and `[::1]`, with any scheme and port. An app the developer serves locally works without configuration.
- **`--trusted-origins` adds others**: an exact origin, a subdomain wildcard such as `https://*.example.com`, or `*` for every origin, as on GCP. An invalid value stops the Instance from starting.
- **`Origin: null` is not trusted**, except under `*`, because any website can send it from a sandboxed iframe.
- **A Trusted origin gets Cloud Storage's own answers**, on errors too. The bucket's CORS configuration plays no part, as on GCP.
- **A cross-origin write from any other origin is refused with 403** before it takes effect. Without CORS headers a page can't read an answer, but a `text/plain` POST needs no preflight and would still create a bucket or an object. ADR 0101 left every public API path open to cross-site requests; the JSON API's no longer are.
- **Its other requests get no CORS headers**, its preflights get 404, and the Instance log warns once per origin, naming `--trusted-origins`.

The rule covers the API gateway's port and Cloud Storage's own. The XML API keeps following the bucket's CORS configuration, as on GCP. The Admin API and the Web console keep ADR 0101's rule: a Trusted origin gets no access to them.

## Considered options

- **Every origin by default, with a setting to restrict it.** It matches GCP without setup, but exposes every developer who doesn't know the setting exists.
- **No origin by default.** The usual app on `http://localhost:3000` would fail until configured.
- **CORS headers only for requests with valid credentials.** A preflight never carries credentials, so the browser's `DELETE` would have to be allowed before groundfog could tell. Apps that rely on the Default principal, as other clients do, would fail.
- **Trusting the origins in a bucket's CORS configuration.** A workload may set that configuration, and `*` is common in it.
- **Only withholding CORS headers from other origins.** The blind writes above would still work.
- **One rule for every public API.** No other Service answers CORS requests today, and how their real APIs answer was not checked. The setting's name is general so that they can adopt it.

## Consequences

- An app served from a hostname that isn't loopback works on GCP but fails locally until its origin is added. The browser shows only a generic CORS error, so the warning is what tells the developer.
- Any page served from the developer's own machine is trusted, including one from an unrelated local server.
- Clients that aren't browsers are unaffected, as are the Web console's own calls, which are same-origin.
- A browser on another LAN machine still can't use `--gfe-bind`: that listener refuses a preflight for lacking credentials before this rule applies.
