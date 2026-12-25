# SQLite qualification

Slice 03 uses [modernc.org/sqlite v1.64.0](https://pkg.go.dev/modernc.org/sqlite@v1.64.0). The Go module includes SQLite, so the server runs without an external database, C compiler or SQLite command-line tool. The cache is derived data. The book directory stays authoritative.

## Build measurements

These are single local measurements on macOS ARM64 with Go 1.27.5. The baseline is Slice 02 (491a185). Both revisions used downloaded modules and a separate empty Go build cache per revision. Targets built in the order shown. Times include compilation and linking. They exclude downloads. Sizes use MiB (1,048,576 bytes). The difference includes all of Slice 03.

| Target | Slice 02 size | Slice 02 time | Slice 03 size | Slice 03 time |
| --- | ---: | ---: | ---: | ---: |
| macOS ARM64 | 6.67 | 3.25 s | 10.74 | 5.07 s |
| Linux AMD64 | 7.05 | 3.12 s | 11.32 | 6.33 s |
| Linux ARM64 | 6.56 | 3.03 s | 10.69 | 7.80 s |

To reproduce, set GOCACHE to a fresh directory, then build each target with the corresponding GOOS and GOARCH values.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o colophon .
```

The original Slice 03 measurements used native macOS ARM64 tests and Linux cross-compilation. [Slice 11 verification](release.md#native-package-verification) subsequently exercised cold indexing and warm cache reuse on all three targets.

## Startup check

A local macOS ARM64 run with 586 small synthetic EPUBs took 60 ms from process launch to the catalog URL on first start and 14 ms on each of two unchanged restarts. The first restart after editing one book took 70 ms. These observations include process startup and filesystem enumeration. They do not predict performance on iCloud or network drives.

Unchanged indexed books require no archive opens. When the catalog changes, the process extracts only new or changed EPUBs but writes the complete normalized generation inside one transaction. Revisit that write cost when profiling background refresh.

## Licensing and release packaging

The driver's LICENSE identifies BSD-3-Clause and LICENSE-SQLITE records SQLite's public-domain dedication. The module ships additional notices, including LICENSE-3RD-PARTY.md. For releases, retain the driver's copyright, conditions and disclaimer and review the bundled third-party notices against the exact pinned build. Recheck these files on dependency upgrades.

```sh
driver=$(go list -m -f '{{.Dir}}' modernc.org/sqlite)
ls "$driver"/LICENSE*
go version -m ./colophon
```
