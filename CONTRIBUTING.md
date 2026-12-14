# Contributing to scoifactl

Check the [issue list](https://github.com/scoifa/scoifactl/issues) for work
and ask to claim an available issue before starting. Use a feature branch and
include the issue, checks you ran, and any test limits in the pull request.

- Use `nix develop` for the pinned Go toolchain and format changes with `gofmt`.
- Run `go vet ./...`, `go test -race ./...`, and
  `nix flake check --all-systems --no-build --no-update-lock-file` before review.
- Verify command changes with filesystem fixtures, a loopback TLS test server,
  or a disposable cluster. Include the architecture and environment in your results.
- Keep real kubeconfigs, keys, node details, and credentials outside Git. Use
  synthetic fixtures and keep inspection commands read-only.
