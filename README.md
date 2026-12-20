# scoifactl

Command-line toolkit for provisioning, diagnosing, and operating SCOIFA
infrastructure. It runs on Linux AMD64 and ARM64.

## Start here

Clone this repository and use its pinned Nix flake.

```sh
nix run . -- version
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

## Bash completion

From the checkout, enable completion for `scoifactl` in your current Bash
session:

```bash
source completions/scoifactl.bash
```

The Nix package also includes the completion script. To load it explicitly
from the package output, run `nix build .` and then source it:

```bash
source result/share/bash-completion/completions/scoifactl
```

Type `scoifactl node va` and press Tab to complete `validate`. After the
subcommand, type `--` and press Tab twice to see the available flags.
Completion uses the local script and does not run `scoifactl`.

## Inspect cluster services

```sh
nix run . -- services list --kubeconfig /path/to/private/kubeconfig
nix run . -- services inspect project-site --namespace scoifa-hosting \
  --kubeconfig /path/to/private/kubeconfig
```

`services list` shows Kubernetes Services labeled `app.kubernetes.io/part-of=scoifa`.
It queries `scoifa-system` and `scoifa-hosting` by default. Use `--namespace`
to query a single namespace. `services inspect` takes an explicit namespace
and reports ports plus ready, not ready, unknown, and terminating EndpointSlice
entries. Unknown means that the API omitted the Ready condition. Counts
describe entries, so a dual-stack backend can appear in more than one slice.
The JSON output omits cluster and endpoint addresses.

### Service JSON output

Both commands print JSON that scripts can read. The examples below are synthetic;
they use the same field names as the real output, with no cluster addresses.

`services list` (a port `name` is left out when the Service has none):

```json
{
  "context": "test-local",
  "services": [
    {
      "namespace": "scoifa-hosting",
      "name": "project-site",
      "type": "ClusterIP",
      "ports": [{ "name": "http", "port": 8080, "protocol": "TCP" }]
    }
  ]
}
```

`services inspect project-site --namespace scoifa-hosting`:

```json
{
  "context": "test-local",
  "service": {
    "namespace": "scoifa-hosting",
    "name": "project-site",
    "type": "ClusterIP",
    "ports": [{ "name": "http", "port": 8080, "protocol": "TCP" }]
  },
  "endpoints": { "ready": 1, "notReady": 1, "unknown": 1, "terminating": 1 }
}
```

Each EndpointSlice entry is counted once, in the first matching group:

- `terminating`: the entry is terminating, even if it is still ready.
- `unknown`: the API did not report a Ready condition.
- `ready`: Ready is true.
- `notReady`: Ready is false.

The counts are entries, not unique endpoints. A dual-stack backend, or a backend
listed in more than one slice, can add up to more than the number of pods.

Use a read-only kubeconfig scoped to the intended namespaces. The credential
needs `list` on `services` for listing, and `get` on `services` plus `list` on
`endpointslices` in `discovery.k8s.io` for inspection. Endpoint conditions report
the Kubernetes control plane's view. Verify HTTP availability separately when
checking a deployment. [Kubernetes EndpointSlices](https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/)

## Prepare and inspect nodes

`node prepare` prints a Nix module by default. Pass `--output` explicitly to
create a new private file. `node validate --flake PATH` evaluates the selected
infrastructure checkout using a private NixOS module outside that checkout. The
[Node Kit guide](https://github.com/scoifa/infra/blob/main/docs/node-kit.md) walks
through these operations and physical commissioning prerequisites.

Offline inspection recognizes the [pinned NixOS nftables service](https://github.com/NixOS/nixpkgs/blob/66c57d8321982360dbdfea29dc7815778ae28b97/nixos/modules/services/networking/nftables.nix)
when its `ExecStart` points to a top-level `*-nftables-rules` file in the
guest store. It reads the `input` and `input-allow` chains of the
[generated `inet nixos-fw` table](https://github.com/NixOS/nixpkgs/blob/66c57d8321982360dbdfea29dc7815778ae28b97/nixos/modules/services/networking/firewall-nftables.nix)
for the input hook, drop policy and explicit TCP rules covering port 22.
Counts describe the recognized generated rules. Includes, custom expressions,
and the running firewall are outside the offline check. Unsupported layouts
report `unrecognized`.

## Build and test

```sh
nix build .
nix develop --command go vet ./...
nix develop --command go test -race ./...
```

The CI workflow verifies the pinned package, Go formatting, race tests, and
static Linux AMD64 and ARM64 builds. See [CONTRIBUTING.md](CONTRIBUTING.md)
for test boundaries and review instructions. `version` prints the tool and Go
versions and target architecture. Git builds also report the revision when
available and flag local source modifications.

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

## Memory fields in `node inspect`

`scoifactl node inspect` reads `/proc/meminfo` on the target Linux machine and
multiplies the reported kibibyte counts by `1024` to expose two byte fields in
its JSON report (`LiveReport` in `internal/node/live.go`):

- `memoryTotalBytes` (`MemTotal`): total usable physical RAM reported by the
  kernel. Use this when comparing hardware capacity across lab machines.
- `memoryAvailableBytes` (`MemAvailable`): the kernel's estimate of how much
  memory is available for starting new workloads without swapping (including
  free RAM plus reclaimable page cache and slab). Prefer this over raw free
  memory when checking headroom on small lab machines.

### Synthetic example and binary-unit conversion

```json
{
  "memoryTotalBytes": 8589934592,
  "memoryAvailableBytes": 3221225472
}
```

Divide by powers of `1024` for binary units (`MiB = bytes / 1024^2`,
`GiB = bytes / 1024^3`):

- `8589934592 / 1024^3 = 8.0 GiB` (`8192 MiB`) total RAM
- `3221225472 / 1024^3 = 3.0 GiB` (`3072 MiB`) available for new workloads
