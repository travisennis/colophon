# Release checks

Run `scripts/release.sh` from a checkout for a local preview. For release builds, check out a clean vX.Y.Z tag and run `scripts/release.sh vX.Y.Z`. The script checks the tag against HEAD. Use Go 1.27, Bash, tar and shasum. Each dist/VERSION directory contains four archives and SHA256SUMS. Each archive contains one CGO-disabled executable, build metadata, the MIT license, notices from Go and linked modules, example configuration, optional services and [installation and recovery instructions](../packaging/INSTALL.md).

CI builds the archives once, then downloads, verifies and tests them on each target. Check all four platform jobs and review THIRD-PARTY.txt against build.txt before distributing. CI stores workflow artifacts only. Publishing a release is a separate decision.

To add a platform to an existing release, dispatch “Check and package” on main with the original `source_tag`. CI runs the current packaging script against a clean checkout of that tag. Publish only the new platform archive and its own checksum file. Leave previously published assets unchanged.

To reproduce, verify the manifest from the output directory with `shasum -a 256 -c SHA256SUMS`, extract the matching archive, then run from the checkout:

```sh
python3 scripts/qualify.py /path/to/extracted/colophon --sizes 100 1000 10000
python3 scripts/qualify.py /path/to/extracted/colophon --previous /path/to/old/colophon
```

## Local measurements

Apple M5, macOS 27.2.1 ARM64, Go 1.27.5, local temporary storage. Packaged build e1f9f25 with automatic cleanup. One process per row. Cold means empty Colophon cache with no OS cache flush. Warm reuses the previous row's cache. Startup measures launch through the first completed scan with 2 ms polling. Warm feeds can be available earlier. Peak RSS comes from wait4 after SIGTERM. Cache includes logical file sizes after shutdown. Feed times measure 100 sequential loopback GETs of /opds/books (30 entries) over one connection after visiting / and /opds.

| Books | Cache state | Startup ms | Peak MiB | Cache MiB | p50 ms | p95 ms |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 100 | Cold | 18.8 | 25.9 | 0.43 | 0.17 | 0.33 |
| 100 | Warm | 10.1 | 24.7 | 0.43 | 0.18 | 0.37 |
| 1,000 | Cold | 89.4 | 34.3 | 2.25 | 0.19 | 0.34 |
| 1,000 | Warm | 21.1 | 34.5 | 2.25 | 0.19 | 0.40 |
| 10,000 | Cold | 909.3 | 102.4 | 20.64 | 0.53 | 1.76 |
| 10,000 | Warm | 137.6 | 110.4 | 20.64 | 0.53 | 1.91 |

These are small generated EPUBs without images or overlays. The child runs with an empty PATH, a read-only shelf and a separate writable cache. Each warm scan reported zero archive opens and reclaimed a planted obsolete image. HTTP regression tests also check source counters during browsing. All source hashes matched after shutdown. A separate upgrade run reused a cache from Slice 10 (60f6b00). An isolated test tag produced all three archives with matching checksums, MIT license and version metadata.

## Native package verification

[Run 51794089531](https://github.com/travisennis/colophon/actions/runs/51794089531) passed at `faf9b2b`. Each runner downloaded the archives, checked SHA-256 sums and ran the matching executable on a read-only 100-book library. All three passed browser and feed requests, SIGTERM shutdown, warm restart with zero scan opens, obsolete image cleanup and source hash comparison.

- [Linux AMD64](https://github.com/travisennis/colophon/actions/runs/51794089531/job/160124195345)
- [Linux ARM64](https://github.com/travisennis/colophon/actions/runs/51794089531/job/160124195310)
- [macOS ARM64](https://github.com/travisennis/colophon/actions/runs/51794089531/job/160124195335)
