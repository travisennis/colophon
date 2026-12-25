# Implementation slices

Each slice ends in a runnable build and a demonstration. Check the box only after the acceptance checks pass. The [design](design.md) defines behavior across slices. Work in order unless the dependency line allows earlier delivery. Keep repository tests offline with generated EPUBs and fictional CSVs.

## [x] 00 · Install and launch

Root Go module, directory check, explicit listen address, graceful shutdown and health route. Build without CGO. Exercise missing roots, invalid arguments, hidden files, symlinks and unknown routes. Run the README commands. This establishes the deployment contract only.

## [x] 01 · Download the first book

**Requires 00.** Generate a tiny EPUB fixture in Go with a container, OPF, XHTML and deliberately unrelated filename. Resolve the declared package using archive/zip and encoding/xml with size limits. Build an immutable startup list with title, creators, public ID, modification time and verified source reference. Mount /opds, /opds/books and the download route. Keep the list behind library queries so later storage changes stay local.

**Done when** an HTTP test follows navigation to a book and retrieves identical bytes by acquisition link. Assert media types, escaped XML, HEAD, range 206, unknown IDs and an empty directory. A broken sibling yields a warning and leaves the valid book usable. Replacing a file with a symlink must never serve its target.

## [x] 02 · Preserve what the editor verified

**Requires 01.** Implement the publication rules in the design. Parse ordered elements and a refinement map, then derive display values. Keep raw precision, roles and multiple languages. Expand -check with per-file warnings, totals and optional JSON. Add a fixture builder for EPUB 2 and 3 packaging variants.

**Done when** fixtures cover a decoy OPF, split title and subtitle, translator, multiple identifiers, publisher, incomplete date, omnibus, conflicting series, decimal position, unnumbered series and multiple renditions. Verify emitted XML and search inputs, including a title absent from the filename. Distinguish a warning from a fatal package error in diagnostics.

## [x] 03 · Restart without rereading the library

**Requires 02.** Qualify the pure-Go SQLite dependency on Linux amd64/arm64 and macOS. Record stripped size, build time and license. Move the startup list to the private cache. Add schema versions, source fingerprints, normalized tables, edition identity and a transactional generation. Implement a disposable cache reset with explicit scope. Keep source opens countable in tests.

**Done when** a second startup opens zero unchanged EPUB contents. Verify one-file replacement, duplicate copies, unambiguous rename, changed primary ID, deletion, corrupt cache recovery and cache loss without source changes. A clean rebuild preserves bibliographic results. Document identity and added-date limits.

See [SQLite qualification](sqlite.md) for the build and startup measurements. Regression tests cover these cases across restarts with the same cache.

- **Stable duplicate identity.** Index one book and save its Atom ID and acquisition URL. Add a byte-identical copy whose filename sorts before the original. Both entries must have distinct IDs and working URLs. The original must retain its ID and URL when the copy appears and after it is removed. Removing the original instead must preserve the surviving copy's identity. Reject duplicate public IDs before publishing a generation.
- **Feed freshness.** Persist the committed catalog change time independently of file modification times. Verify that the root feed, its All Books entry and the acquisition feed advance their serialized Atom `updated` values when adding or removing an older book, deleting the newest book and deleting the last book. An initially empty library gets a real creation time. Unchanged restarts and failed scans keep the previous timestamp. Use a controlled clock to cover successive changes within one second.

## [x] 04 · Keep serving while books change

**Requires 03.** Add background reconciliation, bounded work, cancellation, readiness, retries, full verification and unavailable-file handling. Separate filesystem discovery from archive reads. Add platform-specific cloud checks. Make failures observable through local diagnostics.

**Done when** adding a book requires no restart, a partially copied book recovers, concurrent requests see coherent results and temporary root failure leaves cached metadata available. Exercise stale downloads, disconnected storage, sleep/wake and SIGTERM. Confirm placeholder behavior manually with an isolated macOS test directory before claiming iCloud support.

**Verified** with generated EPUBs, a paused and resumed server process, a detached directory, and a synthetic book in an isolated macOS iCloud Drive folder. See [live updates](../README.md#live-updates) for operations and platform limits.

## [x] 05 · Browse and search the collection

**Requires 03.** Implement shared typed queries, field normalization, pagination and navigation. Add author, series, subject, recent and search feeds plus OpenSearch. Use identical entry rendering everywhere. Implement conditional GET before expensive rendering. Display active filters and preserve them in page links.

**Done when** searching a subtitle, accented name, translator or ISBN finds the same ID and acquisition link as browsing. Test positions 0.5, 2, 2.5, 10 and blank. Traverse a multi-page fixture without omissions or duplicates on a fixed generation. Validate links with spaces, ampersands and Unicode. A matching ETag returns 304 without reading EPUBs.

## [x] 06 · Deliver covers at reader scale

**Requires 03 and 05.** Resolve EPUB 2 and 3 covers safely. Provide a small JPEG thumbnail and separate larger image. Start with 160 and 720 pixel longest edges, preserve proportions and avoid upscaling. Bound decoded pixels, coalesce concurrent requests and atomically cache derivatives. Invalidate on content or recipe change. Omit broken image links where known.

**Done when** a test client fetches both image relations, confirms dimensions and revalidates independently. A bad image never prevents acquisition. Replacing one cover regenerates only its derivatives. No external executables are installed.

**Build check.** Slice 06 uses the pure Go scaler and WebP decoder in `golang.org/x/image` v0.45.0 (BSD-3-Clause). With the [same stripped build flags](sqlite.md), Go 1.27.5 produced 11.20 MiB on macOS ARM64, 11.81 MiB on Linux AMD64 and 11.13 MiB on Linux ARM64. Both Linux binaries were cross-compiled and inspected for static linkage. Runtime tests ran on macOS.

On an Apple M5, `go test -run '^$' -bench CoverPair -benchtime=3x ./internal/library` averaged 35.7 ms and 37.0 MiB allocated per pair for a synthetic solid 1200×1800 JPEG. This includes decoding, resizing and JPEG encoding. It excludes ZIP access, disk I/O and HTTP. Allocations measure total bytes allocated per operation. Reader latency and peak process memory remain Slice 07 checks.

## [x] 07 · Prove the reader workflow

**Requires 04–06. First OPDS milestone.** Add a repeatable compatibility checklist and synthetic test shelf. Validate namespace, relation, profile, update, identity and navigation rules against the linked specifications. Test with a general OPDS reader and a physical CrossPoint X3 on a trusted LAN. Record firmware, client version and observed limitations separately from conformance.

**Done when** a reader can open the root, navigate two pages, see a cover, download and open an EPUB, then find a newly added book. Test search where supported and retain browse paths for clients without search. Log any unsupported actions explicitly. Measure memory, feed size and image latency before tuning defaults. Do not mark hardware checks passed from automated tests alone.

The [compatibility log](reader-compatibility.md) includes the generator, protocol checks, Knossos results and baseline measurements. The CrossPoint X3 running firmware 2.1.0 reached page two, displayed covers, downloaded and opened Beacon 30, and showed Beacon 33 first in Recently Added without a server restart. On-device search found Beacon 31.

## [x] 08 · Replace the monolithic web catalog

**Requires 05–06.** Embed templates, CSS and JavaScript. Implement a responsive cover grid, URL-backed search and filters, reversible sorts, book details, accessible pagination and download links. Use paged JSON for progressive enhancement and lazy image URLs. Keep readable HTML without JavaScript. Include source attribution for descriptions and separate author and translator credits.

**Done when** the first response contains one page with no inline covers or local paths. Phone and desktop can download original bytes. Verify keyboard navigation, back/forward, narrow screens, empty shelves, broken images and text escaping. Changing one book leaves other cached images reusable.

**Verification.** Tested the [synthetic shelf](reader-compatibility.md) in headless Chrome at 1280, 375 and 320 CSS pixels with JavaScript enabled and disabled. Search, group selection, reversing order, paging, detail navigation, browser back and forward and byte-identical downloads passed. Also checked keyboard focus, empty results, blocked cover requests and escaped input. The narrow checks used mobile emulation. Physical phone browsers remain untested. The original book-agent catalog stays available through the migration.

## [x] 09 · Use optional classifications

**Requires 08.** Add strict configuration parsing and a book-agent CSV adapter with independent refresh. Map filename, kind, semicolon-separated genre, form, word count, length class, page fields, first publication year, series fields, work key and source. Add classification facets to both presentations. Preserve original values for conflict reporting.

**Done when** a CSV edit updates shelves without opening an EPUB. Test quoted commas, missing cells, duplicate filenames, unmatched rows, conflicting series positions, partial writes and absent configuration. A clean directory-only install continues to work.

**Verification.** See [configuration and CSV rules](../README.md#optional-book-agent-classifications). With a warm synthetic shelf and an hourly EPUB scan, editing the table changed the genre feed and its validator with zero source opens. Disabling the source removed all five extra shelves. Tested malformed and partial updates, exact matching, data isolation, series conflicts, header validation, CSV fuzzing and command-line overrides. Chrome checks covered classification navigation and word-count sorting at 1280 pixels and at 320 pixels without JavaScript.

## [x] 10 · Add private reading context

**Requires 09.** Implement opt-in shortlist, read, unread, uncertain, set-aside and reading history views. Mirror confirmed and possible matching with synthetic regression cases. Add last-read sort and owned-series context. Treat ratings as optional. Expose only explicitly enabled shelves. Keep user notes and match evidence local.

**Done when** ambiguous matches stay out of definitive shelves, rereads retain multiple events and removing configuration hides data immediately. Verify anonymous default responses, search, navigation counts, validators and logs do not reveal disabled data. Compare results with the existing catalog locally before retiring its refresh step. Leave book-agent unchanged until that migration is approved.

**Verification.** [Reading setup and visibility](../README.md#private-reading-shelves) cover each opt-in. Compared per-book confirmed and possible completion and set-aside counts and shortlist membership locally with both the saved catalog and book-agent recomputed on its metadata. Both comparisons agreed. The existing refresh step remains in place. Automated checks cover duplicate and undated events, ISBN conflicts, reviewed aliases, privacy across routes and validators, cache isolation, edited and removed configuration, and rating-only use. Chrome checks used synthetic books at 320 and 1280 pixels.

## [x] 11 · Package and release

**Requires 07–10 for full v1.** Start continuous checks in 01 and extend them as dependencies land. Build tagged artifacts for Linux amd64/arm64 and macOS arm64. Include version and commit metadata, SHA-256 checksums, dependency notices, upgrade and rollback instructions, cache recovery, and examples for systemd and launchd. Resolve project licensing before public distribution. Keep platform managers optional.

**Done when** a clean host runs the downloaded executable with a read-only library and writable cache, no compiler or extra assets. Test restart, graceful shutdown and upgrade. Benchmark 100, 1,000 and 10,000 generated books. Report cold and warm startup, peak memory, cache footprint and p50/p95 feed times with hardware details. Require zero unchanged archive reads for warm browsing and no dependence on external networking.

**Verification.** [Release checks and measurements](release.md) cover the three builds, macOS archive execution, shutdown, warm restart and upgrade. MIT selected. [GitHub Actions](https://github.com/travisennis/colophon/actions/runs/51794089531) verified the packaged executables on Linux AMD64, Linux ARM64 and macOS ARM64 at `faf9b2b`.

## [x] 12 · Final refinement — clean up obsolete images automatically

**Requires 06 and 11.** Reclaim superseded cover and thumbnail files in the background after successful catalog commits. Keep every digest and recipe still needed by the current catalog, including duplicate editions and temporarily unavailable books. Protect active requests, in-progress writes and recent files with a grace period. Bound work per pass and retry failures without delaying catalog availability. Only remove recognized managed files inside this library’s private image cache. Never follow symlinks or touch originals, metadata, first-seen dates, other libraries or unrelated files.

**Done when** replacement, removal and recipe upgrades eventually reclaim unused files without a cache reset. Test duplicate sources, interrupted writes, concurrent readers, offline roots, failed scans, permission errors, unexpected names and symlinks. Verify cleanup survives restart, skips incomplete scans and never opens EPUBs. Report reclaimed files and bytes without exposing book paths.

**Verification.** [Automatic cleanup](../README.md#covers-and-thumbnails) runs after publication. Tests cover shared digests, replacement during a live request, restart, stale recipes, old and recent temporary files, bounded progress, failed commits, incomplete scans, offline roots, retry after permission failures, unexpected names, symlinks and separate libraries. The packaged warm-start check verifies reclamation, source hashes and zero scan opens.

## Verification for each slice

- Run gofmt, go test ./..., go vet ./... and native go test -race ./... where supported. Build with CGO disabled separately from race tests.
- Exercise the user-visible workflow through the public interface. Record manual checks, skipped platforms and regressions in the change summary.
- Use bounded fuzz tests for ZIP paths, XML refinements, query parsing and CSV joins. Compare source digests before and after integration tests.
- Update README status, flags, examples and this checklist together. Do not commit personal metadata, downloaded works or compiled releases.
