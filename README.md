# scoifactl

Command-line toolkit for provisioning, diagnosing, and operating SCOIFA
infrastructure. It runs on Linux AMD64 and ARM64.

## Start here

Clone this repository and use its pinned Nix flake.

```sh
nix run . -- doctor
nix run . -- node inspect
nix run . -- cluster status --kubeconfig /path/to/private/kubeconfig
```

`doctor` checks Nix evaluation and reports SSH and journal reader availability.
`node inspect` reads live Linux health information. `node inspect --root MOUNT`
checks a separately mounted NixOS installation. The intended cluster must have
an HTTPS API with certificate verification. `--context` selects a context from
the explicitly provided kubeconfig. `cluster status` needs permission to read
the API version and list nodes.

`node prepare` prints a Nix module or writes a new private file when given
`--output`. `node validate --flake PATH` evaluates the selected infrastructure
checkout using the supplied private NixOS module outside that checkout. The
[Node Kit guide](https://github.com/scoifa/infra/blob/main/docs/node-kit.md) walks
through these operations and physical commissioning prerequisites.

## Build and test

```sh
nix build .
nix develop --command go vet ./...
nix develop --command go test -race ./...
```

The CI workflow verifies the pinned package, Go formatting, race tests, and
static Linux AMD64 and ARM64 builds. See [CONTRIBUTING.md](CONTRIBUTING.md)
for test boundaries and review instructions.

## Source history

The CLI and its [MIT license](LICENSE) were extracted from `scoifa/infra`.
The imported Git snapshots match the original CLI files byte for byte and
retain their authors and author dates. The extraction limits each commit's
tree to the CLI and license.

| Imported commit | Original commit |
| --- | --- |
| `3cfc585` | [Infrastructure bootstrap and license](https://github.com/scoifa/infra/commit/1a9d24d1c4e7030f967e9d2ffe12ea93c14c3643) |
| `14a0316` | [Initial Go CLI](https://github.com/scoifa/infra/commit/65e389d300351e3d79867747a6836ea0972df230) |
| `16f5ce1` | [Commissioning and offline diagnostics](https://github.com/scoifa/infra/commit/300e521e380401a3ccbeab34c629b12135d3c65c) |
