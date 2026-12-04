# Go fuzz tests explore in an advisory workflow, and their seeds run with every test

Nothing exercised gcpemu's parsers of untrusted input with input nobody wrote down, and the OpenSSF Scorecard shown at the open-source launch has a Fuzzing check that counts Go native fuzz tests (#1303). We decided (#1311):

- **A starter set of Go native fuzz tests** (`func Fuzz…`, no OSS-Fuzz) on the parsers most exposed to untrusted data, each with a seed corpus and a property beyond "doesn't panic":
  - `FuzzV4Signature` (`services/gcs`): under enforce, by the API gateway, its `/storage/` mount and Cloud Storage's own port, a request signed without the HMAC key's secret, as a signed URL or in its Authorization header, gets a 4xx, and no request gets a 5xx; a request with no Credentials is the Default principal's, who may read the object, so the refusals are not vacuous.
  - `FuzzAWSChunkedReader` and `FuzzAWSChunkedRoundTrip` (`services/gcs`): the XML API's aws-chunked body decoder returns no more than it was sent, fails only with its own error, keeps `x-amz-decoded-content-length`, decodes the same however it is read, and round-trips any framing. The XML API's other body, CompleteMultipartUpload's, goes straight into a fixed struct through `encoding/xml` and has no target yet.
  - `FuzzCondition` (`services/iam`): an IAM Condition setIamPolicy refuses, or one whose evaluation errs, never allows; a cached program decides as a fresh one did; and a condition and its negation never decide alike.
  - `FuzzSeed` (`internal/instance`): a seed file the Instance accepts exports, its export applies back, and exporting again gives the same file. It covers the sections the core owns; each Service's own Seeder is left to a target of its own.
- **Their seeds run with every `go test`**, in `just test` and `just race`, so ci-ok blocks a merge that breaks one, as it does any test. A failing input that fuzzing finds is committed under its package's `testdata/fuzz/`, where it becomes a seed.
- **`just fuzz [fuzztime]` explores**, one target after another, since `go test -fuzz` takes one at a time. `internal/devtool` finds the targets (ADR 0061), so a new one needs no list kept.
- **The `fuzz` workflow runs it** for 30s a target on pull requests and pushes to main, and for 5m a target weekly. On a failure it uploads the failing inputs.
- **ci-ok doesn't wait on it.** Fuzzing is not deterministic: it can find a crash on a pull request that changed nothing near the parser. That fails only the `fuzz` workflow, whose finding is then fixed or filed, without blocking the merge.
- **It uses no secrets**, so it runs on fork pull requests too.
- **A test holds this.** `TestFuzzAdvisory` in `internal/devtool/workflows_test.go` fails when the workflow stops running `just fuzz` on pull requests or weekly, uses a secret, or ci-ok comes to need it, or when fewer than 3 fuzz tests are left.

## Considered options

- **A job in `ci.yml`, required by ci-ok.** Any new finding would block every open pull request until someone fixed it, whatever each one changed.
- **Weekly only.** Cheaper, but a pull request that changes a parser would not be fuzzed before it merged.
- **OSS-Fuzz.** Continuous and longer, but it needs an application and a project build for its infrastructure. #1303 left it out of the launch.

## Consequences

- The first `FuzzSeed` run found a fault rule with `probability: .nan`, which a YAML seed file can spell: `fault.Set.Add`'s range check let NaN through, and the Instance could then no longer export a seed file. `Add` now refuses it.
- A red `fuzz` run is a finding to triage: fix it with its input as a seed, or file an issue that names the input.
- `FuzzV4Signature` starts an Instance per fuzzing worker, as the gcs tests do. It is the slowest target per input.
- The weekly run's 45-minute limit holds about 8 targets at 5m each; a target past that raises the limit or shortens the weekly fuzztime.
