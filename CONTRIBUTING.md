# Contributing

1. Open or pick a GitHub issue and agree on what the change should accomplish.
2. Implement the change on a feature branch. Open a pull request against `main` with `Closes #<issue>` and summarize the change and verification results.
3. Ask a reviewer other than the implementer to inspect the diff and test evidence. Address their findings, resolve review conversations, and wait for the required `verify` check before merging.

## Continuous integration

The [CI workflow](.github/workflows/ci.yml) runs `verify` for pull requests targeting `main` and pushes to `main`. It checks Go formatting, runs `go vet` and the race tests (`make test`), then checks the production image and automatic Docker restart with `make verify`. Run the same commands from a Linux or WSL checkout with LF line endings.

## Release and deployment

To publish a release, an authorized maintainer pushes a new `vX.Y.Z` tag on a reviewed commit from `main`. The `verify` job confirms the tagged commit is reachable from `main` before running the remaining checks. On success, CI publishes the Linux amd64 and arm64 binaries and `SHA256SUMS` on GitHub Releases.

Download both binaries and `SHA256SUMS` into the same directory, then run `sha256sum -c SHA256SUMS`. Make the binary for your architecture executable with `chmod +x`. Set `VERSION` to the release tag when running it to display that version in the greeting.

Deployment requires separate approval. Give the operator the approved commit or tag, the `verify` run, and the previous known-good release for rollback. The operator follows the [OCI runbook](docs/oci.md) to build and start the Compose service, verify it over the approved private route, and roll back if needed.
