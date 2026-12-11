# A seed file's paths stay inside its own directory

Seed file fields that name files (GCS objects' `path`, certs' and Secret Manager's `*File`, Pub/Sub's `definitionFile`, Load Balancing's `dataFile`, Cloud SQL's `initSQL.file`, IAM's `keyFile`) took absolute paths and `..`. A seed file is Untrusted input (CONTEXT.md): it often comes from a repository someone else wrote, and the developer who loads it expects a data file to be safe to load in a way they wouldn't expect of a Makefile. So a seed file could copy any readable file into a bucket or a secret that the API then served, or overwrite any file through `keyFile` (GHSA-w4cc-7jcw-6j6p).

We decided that every path a seed file names must resolve inside the seed file's own directory. Paths are opened through an `os.Root` on that directory, which refuses absolute paths, `..` that escapes, and symlinks that lead out. Reads and writes are both contained, so `keyFile` writes only beside the seed file. The helpers are `emu.ReadSeedFile`, `WriteSeedFile` and `OpenSeedDir`.

An uploaded seed file, such as one sent from the Web console's State page, has no directory of its own, so it may name no files at all. Until now its paths resolved against the Instance's directory, and that directory holds the Admin token: containing an upload there would still have let a stranger's seed copy the token into a bucket. Content given inline, such as `content` or `contentBase64`, still uploads. To use files, start gcpemu with `--seed FILE`, or POST `/_emu/v1/seed?path=FILE`, so that the paths resolve beside the seed file.

## Considered options

- **Contain an uploaded seed in the Instance's directory.** That's where its relative paths used to resolve, but the directory holds the Admin token.
- **Contain only uploaded seeds.** This would keep `--seed` working with absolute paths, but a seed file from a cloned repository is just as untrusted as an uploaded one.
- **Absolute paths behind an opt-in flag.** A flag that a README tells people to pass protects no one.
- **Check paths with `filepath.IsLocal` before opening them.** This misses symlinks inside the directory that point out of it. `os.Root` checks every component at open time.

## Consequences

- This is a breaking change, released in v0.19.0. A seed file with an absolute or escaping path now fails to apply, and the error names the path: move the file beside the seed file. An uploaded seed that names a file fails the same way: apply it by path instead.
- A new seed field that names a file must be opened through these helpers. `TestSeedFilesStayInTheirDirectory` (internal/devtool) fails when a Service's seed code opens a file directly.
