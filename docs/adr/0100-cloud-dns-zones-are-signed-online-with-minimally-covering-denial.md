# Cloud DNS zones are signed online with minimally covering denial

A managed zone with `dnssecConfig.state = on` must answer signed, so that a validating resolver, or a test of one, can follow the chain from a parent zone's DS to the zone's own records (#1387). Cloud DNS does not document how it signs. Its `isActive` field ("used to sign subsequent changes") suggests it signs when the zone changes, keeping a full NSEC3 chain over every name. We decided (#1387):

- **Answers are signed when they are sent.** A record set's RRSIG is made the first time a query needs it and cached until the record set changes or the signature nears expiry. Nothing is stored for signatures; only the keys are kept, so a zone's DS stays correct across restarts of a Persistent Instance.
- **Denial of existence is minimally covering** (RFC 4470 for NSEC, RFC 7129 for NSEC3). An NXDOMAIN answer, or the "no closer name" part of a wildcard answer, gets an NSEC or NSEC3 record made for that answer, covering only the name asked about: its owner and next name lie just before and just after the name, or the name's hash. A NODATA answer gets the exact record for the name, with the name's real type bitmap. `nonExistence` chooses NSEC or NSEC3. NSEC3 uses Cloud DNS's published parameters: one extra iteration, an 8-byte salt, opt-out off.
- **Signature timing follows Cloud DNS.** Signatures are valid for 21 days and are made again once less than 1,533,600 seconds remain. Inception starts an hour in the past, so small clock differences between machines don't break validation.

## Considered options

- **Precomputed full chain, as Cloud DNS appears to do.** The zone can then be walked through its NSEC or NSEC3 records like a real one. But every change must rebuild and re-sign the chain, and the signatures must be stored and kept in step with the record sets, for a difference no validator sees.
- **Online signing with a full chain computed per answer.** It walks like GCP, but each answer would need every name in the zone, hashed and sorted.

## Consequences

- Walking a signed zone through its NSEC or NSEC3 records finds nothing beyond the name asked about, unlike GCP. Anything that depends on zone walking cannot be tested against gcpemu.
- Every NXDOMAIN answer with the DO bit set costs a signature. That is fine at an emulator's query rates.
- Moving to a precomputed chain later only changes how answers are built. The keys, the `dnsKeys` API and the DS a parent holds stay the same.
