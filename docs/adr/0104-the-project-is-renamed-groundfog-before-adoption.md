# The project is renamed groundfog before adoption

The project was called gcpemu. "GCP" is a listed Google trademark, and Google's brand guidelines forbid putting its marks into a product's name, whole or shortened, which `gcpemu` does (#1293, #1297). With no stars, forks or importers yet, a rename would never be cheaper. We renamed it **groundfog**, a cloud at ground level, so a cloud on your own machine, and moved the repository to the `groundfog-dev` organisation (#1298). The first groundfog release is **v0.20.0**; the last gcpemu release is v0.19.2 (#1319, #1324).

Everything that carries the name changed in one pull request (#1322):

- **Go module path** `github.com/linuxuser586/gcpemu` → `groundfog.dev`, served by the site's `go-import` tag (#1302).
- **Binary** `gcpemu` → `groundfog`, and release assets `groundfog-<os>-<arch>`, `groundfog.intoto.jsonl`, `groundfog-<os>-<arch>.spdx.json`.
- **Environment variables** `GCPEMU_*` → `GROUNDFOG_*`, with no aliases.
- **Universe domain** `gcpemu.invalid` → `groundfog.invalid`, and the `gcpemu.dev/` labels and annotations → `groundfog.dev/`.
- **Images** `ghcr.io/groundfog-dev/groundfog` and `docker.io/linuxuser586/groundfog`, and `docker.io/linuxuser586/groundfog-echo`.
- **Repository** `github.com/linuxuser586/gcpemu` → `github.com/groundfog-dev/groundfog`, and the in-tree Action `setup-gcpemu` → `setup-groundfog`.
- **Names the emulator gives things on the host and in the runtime:** container, network and volume names, runtime labels, `X-Groundfog-*` headers, iptables chains, the `groundfog-dnsN` resolver link, CA file names and NSS nicknames, the launchd label `dev.groundfog.loopback`, temp-dir and lock-file prefixes, and the default state directory.
- **Kept on purpose:** derived project numbers still hash `"gcpemu-project:" + id`, so every project keeps its number across the rename.
- **Docs:** the SRS moves from `GCP Local Emulator Software.md` to `docs/srs.md`, and the README footer and the release notes template carry a trademark notice.

## Considered options

- **Keep gcpemu.** It describes the tool well, but the name itself misuses the mark, and every later step (a docs site, packages, an organisation) would grow the cost of fixing it.
- **Accept the old `GCPEMU_*` names as aliases for a while.** That would spare existing scripts a change, but it keeps the mark in the interface, doubles every lookup and needs a removal release later. With so few users, the release notes' table of old and new names was judged enough, and the minor version moves to v0.20.0 to signal the break.

## Consequences

- Scripts, CI files and seed configs that set `GCPEMU_*`, read `GCPEMU_*` from `groundfog env`, use the `gcpemu.invalid` domain or the `gcpemu.dev/` labels must be updated; the old names are silently ignored.
- groundfog doesn't recognise what gcpemu put on a host. Before switching, run `gcpemu stop` and `gcpemu prune`, and remove host integrations with the old binary: `gcpemu ca uninstall`, `sudo gcpemu loopback uninstall` and `gcpemu dns uninstall`. Instance state under the old default state directory is not moved.
- Releases up to v0.19.2 keep their names and their signer `linuxuser586/gcpemu`. Cosign identities and setup-groundfog accept either repository. Their attestations stay under the old owner and verify with `--owner linuxuser586` online, or `--repo linuxuser586/gcpemu` from their bundle (#1307); `docs/release.md` and the README say which is which.
- setup-groundfog installs groundfog releases only: a gcpemu release has no `groundfog-<os>-<arch>` asset and exports `GCPEMU_*`. Pinned `linuxuser586/gcpemu/setup-gcpemu@v0` keeps installing gcpemu.
- ADRs before this one, past release notes and closed issues keep the name gcpemu and the old identifiers. Read them with this mapping in mind.
