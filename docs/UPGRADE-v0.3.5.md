# Verify v0.3.5 dashboard packages

**Local review only.** This checks files without installing the candidate. The [v0.3.4 upgrade guide](UPGRADE-v0.3.4.md) is specific to dev.9 → rc.1. Its original 17 blocks and single-line reader remain unchanged. Use this reader for **both** package formats when preparing v0.3.5. The [rc.1 rehearsal plan](milestones/v0.3.5-rehearsal.md) is approved for local preparation only. The [reviewer runbook](REHEARSAL-v0.3.5.md) has separate gates for publication and live work. No v0.3.5 VPS installation is authorized.

## Build from a clean source revision

Use the [candidate source](milestones/v0.3.5-rc.1.md) at `5249829` for v0.3.5-rc.1, the [Step C source](milestones/v0.3.5-step-c.md) at `a059fea` for dev.3, the [Step B source](milestones/v0.3.5-step-b.md) at `3d78d1a` for dev.2 or the [Step A source](milestones/v0.3.5-step-a.md) at `95bed5a` for dev.1, a clean checkout, Go 1.26.12 and Python 3.9 or later. Default Go builds need no Node, package manager, container engine or generated assets. Verify `keelstead-api version` ends in `dashboard=unbuilt`. The development stub returns HTTP 503 on dashboard navigation.

```bash
set -euo pipefail
go mod verify
go build ./...
go test ./...
go vet ./...
go run ./cmd/keelstead-api version
```

For a release use a Linux arm64 container builder on the build machine. [The builder](../scripts/dashboard.py) uses Podman by default. Set `CONTAINER_ENGINE=docker` for an equivalent Docker builder. Only the dependency installation needs registry access. The build copies tracked web inputs into two independent scratch directories. It verifies the pinned npm archive, runs `npm ci --ignore-scripts` with no dependency script exceptions and disables networking for each explicit build and type check. Both builds must produce identical sorted asset sizes and hashes. The generated directory under `cmd/keelstead-api/dist` is reserved for this build and gets replaced. For a fork set `KEELSTEAD_SOURCE` to the HTTPS source tree prefix before building.

```bash
set -euo pipefail
python3 scripts/dashboard.py
go build -tags dashboard ./...
go test -tags dashboard ./...
go vet -tags dashboard ./...
go run -tags dashboard ./cmd/keelstead-api version
python3 -B scripts/test_package.py
python3 scripts/package_release.py amd64 build
python3 scripts/package_release.py arm64 build
```

Rebuild after changing the source revision. Keep different builds in separate checkouts to avoid overwriting existing packages. Archive the locked component inventory, notices and [dated release checks](ROADMAP.md#milestone-release-checks) with the release evidence.

## Read both package formats

Use the exact trusted archive hash and commit from the review. Verify on the build machine before transferring, unpacking or executing anything. The [reader](../scripts/package_release.py) checks the outer checksum, exact file set, every internal checksum, source, clean build and Linux architecture. v0.3.4-rc.1 requires a single commit line and its known archive hash. Each dashboard package requires a commit line and `dashboard-sha256=<64 lowercase hex digits>` on line two. The hash covers the exact bytes of `dashboard.json`. That manifest must match the commit and be present in the tagged API binary. Reject missing, additional or malformed lines and unbuilt packages.

```bash
set -euo pipefail
rc=4d8cbcf2058aa31f676af57045b17510a2e89215
dev=95bed5a147b8b99c593cd9f64c2576dddd13433a
verify_package() {
  python3 scripts/package_release.py "$1" verify "bin/$2/keelstead-$2-linux-$1.tar.gz" "$3" "$4"
}
verify_package amd64 v0.3.4-rc.1 "$rc" d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0
verify_package arm64 v0.3.4-rc.1 "$rc" 73e03c51f350e9c1c45eb948f4ade38030162736811deea8bfb1353838af96a2
verify_package amd64 v0.3.5-dev.1 "$dev" 1928a19f4a3386ad68b86f647feb2ec252d0a2265218d43d1b1e3c1d9602e062
verify_package arm64 v0.3.5-dev.1 "$dev" 9df3cb71f1c4e653d5e1c203af8841450936bbf1b4d65426c4abe07d28e983ce
reads=3d78d1a72a51ba1294a8bc08f10f889fbd58dda4
verify_package amd64 v0.3.5-dev.2 "$reads" 6afb4b080b5d8500f3270727aac3c04f2776da91ce4ee6f3bf15ccc6f2f7eca1
verify_package arm64 v0.3.5-dev.2 "$reads" 6c07e35f4657f25b95b53461cc28dc701fc92ad5c3c894d6d5b89d156d2a76e8
backup=a059fea7a5765fa136650888c9ecb9f85a12f9fb
verify_package amd64 v0.3.5-dev.3 "$backup" 6b000950bcd85ef9cd9d1a7f35db8907128fc98cd051ae297fc63aecbca92d22
verify_package arm64 v0.3.5-dev.3 "$backup" 23d704e742e94a1d2830e27eef86a271617eeac3880978bee907789ef926e40d
candidate=5249829db67d0bee5d51542b56779d07d95ba860
verify_package amd64 v0.3.5-rc.1 "$candidate" 0a8c498dee09e3fbecc89586f26faa9990beaca7c03a27ee047de530475fca98
verify_package arm64 v0.3.5-rc.1 "$candidate" 6519646e439a17dcc5074322fc146a60e8ce1919b604a73d37acf163ff855db2
```

## Confirm on matching Linux in a disposable lab

Recheck the trusted outer hash after transfer. In a clean directory containing only the unpacked, verified files, run the following. Confirm program versions **before** installation. Keep the metadata line out of agent version negotiation.

```bash
set -euo pipefail
sha256sum --check --strict SHA256SUMS
case "$(head -n 1 REVISION)" in
  4d8cbcf2058aa31f676af57045b17510a2e89215)
    version=v0.3.4-rc.1
    printf '%s\n' 4d8cbcf2058aa31f676af57045b17510a2e89215 | cmp - REVISION
    test ! -e dashboard.json
    test "$(./keelstead-api version)" = "keelstead-api $version"
    ;;
  95bed5a147b8b99c593cd9f64c2576dddd13433a)
    version=v0.3.5-dev.1
    hash=$(sha256sum dashboard.json | cut -d' ' -f1)
    test "$hash" = 7747ef61d34f54db6efa25dc3826583d5e8ba10e97b3ecbe2287cdb5edb6ebcc
    printf '%s\ndashboard-sha256=%s\n' 95bed5a147b8b99c593cd9f64c2576dddd13433a "$hash" | cmp - REVISION
    test "$(./keelstead-api version)" = "keelstead-api $version dashboard-sha256=$hash"
    ;;
  3d78d1a72a51ba1294a8bc08f10f889fbd58dda4)
    version=v0.3.5-dev.2
    hash=$(sha256sum dashboard.json | cut -d' ' -f1)
    test "$hash" = 886587e2f0bcfffcc81a2b7de41b0e053f14098b69599527279e658dc9960eb9
    printf '%s\ndashboard-sha256=%s\n' 3d78d1a72a51ba1294a8bc08f10f889fbd58dda4 "$hash" | cmp - REVISION
    test "$(./keelstead-api version)" = "keelstead-api $version dashboard-sha256=$hash"
    ;;
  a059fea7a5765fa136650888c9ecb9f85a12f9fb)
    version=v0.3.5-dev.3
    hash=$(sha256sum dashboard.json | cut -d' ' -f1)
    test "$hash" = f0138fa9ba9ed9b154c2873799d1051576afb68e887d9fdc4f59ae5739adb1b6
    printf '%s\ndashboard-sha256=%s\n' a059fea7a5765fa136650888c9ecb9f85a12f9fb "$hash" | cmp - REVISION
    test "$(./keelstead-api version)" = "keelstead-api $version dashboard-sha256=$hash"
    ;;
  5249829db67d0bee5d51542b56779d07d95ba860)
    version=v0.3.5-rc.1
    hash=$(sha256sum dashboard.json | cut -d' ' -f1)
    test "$hash" = 0e4d14367d101e91fab9858f016048c191ff7dfe3737788df5b1e0f9b9584395
    printf '%s\ndashboard-sha256=%s\n' 5249829db67d0bee5d51542b56779d07d95ba860 "$hash" | cmp - REVISION
    test "$(./keelstead-api version)" = "keelstead-api $version dashboard-sha256=$hash"
    ;;
  *) exit 1 ;;
esac
for bin in keelstead keelstead-agent; do
  test "$(./"$bin" version)" = "$bin $version"
done
```

## Lab rollback check

Use one isolated guest. Keep queue 4 and inventory 25. Record the current state and preserve a recovery point. Pause and drain before swapping matching binaries. Exercise the v0.3.4-rc.1 overlay and its upgrade with the newer `keelstead api enable`. Confirm the probe, dashboard, deep links and missing assets. Repeat enable. Use the **new** CLI to disable management before switching back. Repeat disable, verify the exact customer configuration and stop management units and agent. Restore the original matching programs and units. Verify the previous probe and original overlay if re-enabled. Check dispatch, jobs and timer state before resuming. Never replace newer work with a stale queue. The full operational rehearsal remains a separate release gate.
