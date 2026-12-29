# Colophon

A metadata-first EPUB library and OPDS server for a directory of books.

Colophon scans top-level EPUBs, preserves EPUB 2 and 3 publication metadata, serves OPDS navigation and acquisition feeds, and downloads verified original EPUB bytes. A private per-root SQLite cache now stores normalized metadata and source fingerprints so a restart with unchanged files opens zero EPUB contents. The server picks up changes in the background. OPDS readers can fetch JPEG covers and thumbnails. The browser catalog and all of its assets ship inside the same executable. An optional book-agent CSV adds classification shelves to both interfaces. Personal reading shelves require an explicit allowlist. Follow the [implementation slices](docs/implementation.md) for progress and the [design](docs/design.md) for decisions.

## Install

On macOS (Intel and Apple silicon) or Linux (x86-64 and ARM64), install from the
[Homebrew tap](https://github.com/travisennis/homebrew-tap).

```sh
brew install travisennis/tap/colophon
colophon "$HOME/Books"
```

Open [the library](http://127.0.0.1:8766/) or use
`http://127.0.0.1:8766/opds` in your OPDS reader. Stop with Ctrl-C.
Upgrade with `brew upgrade travisennis/tap/colophon`.

Standalone archives and SHA-256 checksums are available on the
[releases page](https://github.com/travisennis/colophon/releases/latest).
See [installation, optional services, upgrades and rollback](packaging/INSTALL.md) and [release builds and benchmarks](docs/release.md). Run `./colophon -version` without a library to check the version and commit. Colophon uses the [MIT license](LICENSE).

## Run from source

With Go 1.27 installed, run these commands in the checkout.

```sh
CGO_ENABLED=0 go build -o colophon .
./colophon -check "$HOME/Books"
./colophon -check -json "$HOME/Books"
./colophon -cache-dir /var/tmp/colophon-cache "$HOME/Books"
./colophon -reset-cache -cache-dir /var/tmp/colophon-cache "$HOME/Books"
./colophon "$HOME/Books"
```

Open the [browser library](http://127.0.0.1:8766/) or point an OPDS reader at the [OPDS catalog](http://127.0.0.1:8766/opds) or run `curl -fsS http://127.0.0.1:8766/opds` in another terminal. The navigation feed links to the acquisition feed at `/opds/books`, whose entries link to original EPUB downloads at `/books/{id}/download`. The [health check](http://127.0.0.1:8766/healthz) stays available for scripts. Stop with Ctrl-C. To install on this machine, run `CGO_ENABLED=0 go install .` with your Go bin directory on PATH.

The optional `-config` flag loads settings from JSON; an explicitly empty `-config ""` disables configuration. When it is omitted, Colophon uses the default user configuration file if present (see [Optional book-agent classifications](#optional-book-agent-classifications)). `-listen` selects the listen address (default `127.0.0.1:8766`), `-cache-dir` selects the base directory for private per-root caches, `-reset-cache` removes the cache for the given library directory and exits, `-check` runs offline diagnostics and `-json` formats `-check` as JSON. `-json` requires `-check`; `-reset-cache` cannot be combined with `-check`. Unknown keys and a cache path inside the library are rejected.

See the [reader compatibility checklist](docs/reader-compatibility.md) for the synthetic shelf, measured performance and observed client limitations.

## Browser library

The [library](http://127.0.0.1:8766/) shows one page at a time. Select Authors, Series or Subjects, then a group to narrow the shelf. Search within the group or select Books to start over. Sort by title, author, publication date or date added, and use the arrow to reverse the order. Author sorting uses the first author's EPUB filing name when present. The address captures the current group, search, order and page for bookmarks and browser history.

Open a book for its full cover, author and translator credits, embedded description and publication details. Download from either the shelf or detail page. Navigation, search, sorting, pagination and downloads work without JavaScript. With JavaScript, the search field previews five matches and the browser remembers the grid or list preference locally. No external scripts, fonts or image services are required. Detail links preserve the current list context for the Back link; if that context is invalid or unavailable, the HTML detail page falls back to the default Back link instead of rejecting the book. `/api/books/{id}` ignores list-context query parameters.

The JSON list at [`/api/books`](http://127.0.0.1:8766/api/books) accepts the browser's query string. For example, try [the first ten books ordered by author](http://127.0.0.1:8766/api/books?sort=author&limit=10). Follow `next` and `previous` for JSON pages. A book's `url` opens its HTML detail page. Use `/api/books/{id}` for the detail object. Use `shelf=authors`, `shelf=series` or `shelf=subjects` for a paged directory. Each group's browser URL includes its opaque `group` value.

## Browse and search

Point an OPDS reader at `/opds`. Choose All Books, Recently Added, Authors, Series or Subjects. Recently Added uses [file dates for the first import](#identity-change-time-and-added-date-limits) and discovery time for later additions. Within a series, numeric positions sort first, including fractions, followed by unnumbered books.

Readers can discover search through `/opds/search.xml`. To try a search directly, run

```sh
curl -fsSG --data-urlencode 'q=Café & Thé' http://127.0.0.1:8766/opds/search
```

Search uses a case- and accent-insensitive substring across titles, contributors, series, identifiers, subjects and filenames. The same `q` filter works on book lists and group directories. Directory counts reflect the filter. Follow the returned group links to see matching books.

Pages start at 1 and contain 30 entries by default. Use `limit` from 1 to 100 and follow the feed's `next` links to preserve the query. Book lists accept `sort=title`, `sort=author`, `sort=published` and `sort=recent`. An individual series also accepts `sort=position`. Add `reverse=1` to reverse the order. Missing dates, author names and series positions stay last. A refresh can change page boundaries between requests. Catalog feeds, downloads and images share strict entity-tag preconditions: evaluate `If-Match` first with strong comparison and return 412 when it fails, then evaluate `If-None-Match` with weak comparison and return 304 on a match. Malformed entity-tag lists never match. Byte ranges use the strong validator separately after these checks pass.

## Optional book-agent classifications

Running `colophon DIRECTORY` without a configuration file uses the EPUBs alone. To opt in, use the [example configuration](colophon.example.json) from a checkout next to book-agent. The following commands check the data locally and then start the server.

```sh
./colophon -config colophon.example.json -check "$HOME/Books"
./colophon -config colophon.example.json "$HOME/Books"
```

For other layouts, create a local JSON file such as `colophon.local.json`. All keys are optional. Paths resolve relative to the configuration file. Explicit command-line flags override the corresponding settings.

Without `-config`, Colophon reads `colophon/colophon.json` from the user config directory when that file exists: `$XDG_CONFIG_HOME/colophon/colophon.json` when `XDG_CONFIG_HOME` is set to an absolute path, and `~/.config/colophon/colophon.json` otherwise, including on macOS. An explicit `-config` path takes precedence over the default file, and an explicitly empty `-config ""` disables configuration instead of loading the default. A missing default file, or a non-directory `colophon` parent directory, means no configuration, and creating it while the server is running takes effect on a later poll. An invalid default file stops startup. Relative paths in the default file resolve against its directory.

```json
{
  "listen": "127.0.0.1:8766",
  "cacheDir": "./cache",
  "rescanInterval": "1m",
  "libraryCSV": "../book-agent/library.csv"
}
```

Use a cache directory outside the EPUB library. The JSON object must be valid UTF-8, at most 64 KiB, with unique, case-sensitive keys and nonblank string values. Unknown keys are rejected. Book-agent paths and reading visibility can change while running. Restart to change server settings.

**Visibility.** Anyone who can reach the server can browse enabled classifications. Colophon reads the designated CSV locally and does not fetch external descriptions or contact Open Library. Reading shelves require a [separate opt-in](#private-reading-shelves). To disable the classification source, remove the `libraryCSV` key and save a valid configuration, such as `{}`. The next poll removes the classification views. Deleting the configuration file also disables them. A missing CSV alone keeps the last good data in memory.

**Table format.** Use the 13 headers below in any order. Match the exact filename including case and extension. Quote commas using standard CSV rules. Keep empty fields in the row, including trailing fields.

```csv
filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source
"River, North.epub",fiction,adventure; mystery,novel,65400,novel,218,240,1998,Orbit,2.5,OL123W,curated+derived
```

- Once at least one book matches, browse Kinds, Genres, Forms, Length classes and First publication years. First publication years sort numerically while keeping their original labels. OPDS exposes these under `/opds/kinds`, `/opds/genres`, `/opds/forms`, `/opds/lengths` and `/opds/years`. The browser and JSON API use the corresponding `shelf` parameter. Use `sort=length` for word count.
- Explicit series and numeric positions control the series shelf. `series_index` accepts plain decimal positions only; hexadecimal floats, digit separators, and exponents are rejected. A blank position keeps the position of the matching embedded series. A blank series name keeps the EPUB series. First publication year takes priority for year grouping and publication sorting. Details retain the original publication date and distinguish print from estimated pages. Differences appear in book details and local diagnostics.
- `-check` and `-check -json` report matched books, unmatched rows and books with conflicts. Unmatched rows never create books. Duplicate filenames, missing columns, incomplete records, invalid numbers and header-only files reject the whole update. The CSV must be UTF-8 and at most 32 MiB.
- Colophon checks for changes at least once per second during normal operation, independently of EPUB scans. Live edits need two identical reads before publication. Invalid updates keep the previous valid table for that source until corrected. Use atomic replacement when writing the CSV, since a paused write ending at a complete row can look like a valid shorter table. Each read verifies file identity, size, modification time and inode change time before and after reading, falling back to a second read where change times are coarse or unavailable, so a same-size rewrite that restores mtime is rejected instead of exposing a torn CSV. Classification data stays in memory and never changes an EPUB or its cached metadata. Catalog validators and change timestamps follow only the matched classifications visible on books, so row reordering, CSV quoting or whitespace changes, and edits to unmatched rows do not alter ETags or timestamps.

## Private reading shelves

**Any client that can reach Colophon can see everything you enable.** There is no sign-in. Keep the default loopback listener for personal use. Opting in also puts the selected information on book cards, details, search results, JSON and OPDS feeds. A reader may keep copies of content it has already downloaded.

Save this example as `colophon.local.json` next to the executable in a checkout beside book-agent, or as `colophon/colophon.json` in the [user config directory](#optional-book-agent-classifications) (`~/.config` or `$XDG_CONFIG_HOME`) without `-config` (adjusting relative paths to that directory). It shares the shortlist and confirmed read status on loopback. Add only the other views you want to `exposeReading`. Omit unused paths.

```json
{
  "listen": "127.0.0.1:8766",
  "historyCSV": "../book-agent/reading-log.csv",
  "shortlistCSV": "../book-agent/reading-shortlist.csv",
  "setAsideCSV": "../book-agent/did-not-finish.csv",
  "ratingsCSV": "../book-agent/reading-ratings.csv",
  "aliasesJSON": "../book-agent/identity-aliases.json",
  "exposeReading": "shortlist,read"
}
```

```sh
./colophon -config colophon.local.json -check "$HOME/Books"
./colophon -config colophon.local.json "$HOME/Books"
```

Paths alone leave reading data disabled. The same policy applies on loopback and LAN listeners. Use the names below with `/opds/NAME`, `/?shelf=NAME` or `/api/books?shelf=NAME`. Disabled shelves return 404.

| Name | Source | Visible information |
|---|---|---|
| `shortlist` | `shortlistCSV` | Exact filename matches, including case and extension |
| `read` | `historyCSV` | Confirmed completions and counts of owned and read editions in each series |
| `unread` | `historyCSV` | No confirmed or possible completion in the log |
| `uncertain` | `historyCSV` or `setAsideCSV` | Possible completion without a confirmed one, or a possible set-aside |
| `set-aside` | `setAsideCSV` | Confirmed set-asides, independent of completion status |
| `history` | `historyCSV` | One entry per owned edition with every confirmed completion date, newest first, including repeated and undated events |

The optional `ratings` setting adds 1–5 stars from `ratingsCSV` to matching books. It has no shelf and implies no completion. Confirmed set-asides take precedence over possible set-asides for the same work. The history shelf enables `sort=last-read` on book lists. Unknown dates sort last in both directions. In JSON, an empty date string represents an undated event. Opening a series shows the positions as stored. Gaps imply nothing about ownership or reading.

Use book-agent's CSV headers and month/day/year dates. Year `0000` is rejected. Colophon checks ISBN validity, accepts matching titles or title variants with a shared creator, and can use explicitly reviewed pairs from `aliasesJSON`. Conflicting ISBN metadata and title-only matches require review. Each event file and `aliasesJSON` is capped at 10,000 entries; larger sources are rejected as invalid reading data. No notes, reasons, alias evidence or unmatched log entries appear in catalog responses. Personal records are kept in memory and never written to the EPUB cache.

Save changes by atomic file replacement. Colophon checks the enabled files together and accepts edits after two stable polls. Invalid updates at the same paths keep the last valid data. Remove `exposeReading` or the configuration file to hide all reading data at the next poll (at most one second under normal operation). Invalid configuration also hides reading data. A source or visibility change clears the previous reading snapshot while its replacement is validated. Deleting a CSV alone does not revoke access.

## Covers and thumbnails

Follow the OPDS image links on a book to fetch `/books/{id}/thumbnail` (160 pixels) or `/books/{id}/cover` (720 pixels). These are maximum lengths of the longer edge. Both JPEGs preserve proportions, leave smaller images at their original dimensions and flatten transparency onto white. Each URL supports GET, HEAD and its own ETag.

Colophon reads JPEG, PNG, GIF and WebP covers. XHTML, HTML and SVG cover pages may point to one archive-local raster image via an `img` or SVG `image` element; media types are matched case-insensitively and non-XML HTML markup is parsed tolerantly. Cover selection tries up to 16 distinct declared EPUB 3 `cover-image`, EPUB 2 cover ID and supported guide references in order until one is usable. Candidates are deduplicated by resolved archive path, and truncating a longer candidate list produces a per-book warning. Colophon never fetches remote images or renders arbitrary SVG artwork. Each source image must be at most 16 MiB after ZIP decompression, 8192 pixels per edge and 16 million pixels in total.

The scan checks the header. The first image GET that needs bytes decodes the original and caches both sizes; one decode runs at a time. Cached images answer matching `If-None-Match` and HEAD requests from metadata without reading or re-encoding the JPEG, and an uncached conditional or HEAD request validates the cover without resizing or encoding it before answering, so 404 and 503 responses retain precedence over 304. Known broken covers are omitted from feeds, and the original EPUB stays downloadable. A damaged image that passes the header check can return 404 on first use. Colophon then hides its links for the rest of the process.

Cached images can be served while a source is offline. Cache keys include the EPUB digest and the conversion settings, so even a metadata-only edit can regenerate that book's images. Unrelated books keep their cached images. After publishing a complete scan, including an unchanged restart, the background indexer checks up to 256 entries in this library’s private `thumbs` directory. It removes obsolete JPEGs and interrupted image writes older than 24 hours. A shared digest stays live until its last copy disappears. A recipe change retires the old sizes.

Cleanup skips failed or incomplete scans, unavailable roots and active image operations. It retries on later passes, so large caches may take several scan intervals. A persistently unreadable EPUB can defer cleanup. The log reports file and byte totals without paths. No extra EPUB reads or cache reset are required. Cleanup leaves the metadata database and first-seen dates alone.

## Live updates

Colophon scans at startup and every minute. For a shorter interval run `./colophon -rescan-interval 10s "$HOME/Books"`. Each request uses one committed snapshot. One scan runs at a time, with up to three concurrent EPUB readers. Incomplete copies and unreadable files are retried on later scans. Scan summaries and changes to warnings go to the local console.

- `GET /healthz` reports that the HTTP server is alive. `GET /readyz` succeeds as soon as a committed catalog is available, including an empty catalog. Before that, readiness, feeds and downloads return 503 with `Retry-After`.
- With a warm cache the last generation is available while the first scan runs. The configured directory must resolve at startup. If it disappears or is replaced while running, metadata stays browsable and affected downloads return 503. Restore the original directory to resume. Restart to switch deliberately to a different root identity.
- A previously populated catalog needs two consecutive successful empty scans before the last entries are removed. Known unreadable books stay listed as “Temporarily unavailable” until a successful read. A file that has never been read appears only in local diagnostics until it can be indexed.
- Use `-verify` at startup or send SIGHUP to the running process to re-read all locally available EPUBs even if file fingerprints match. Multiple verification requests during a scan coalesce. A delayed timer after sleep triggers a scan without replaying every missed interval.
- SIGTERM and Ctrl-C drain HTTP requests and stop the indexer. A failed or canceled transaction leaves the previous generation intact.

### Cloud files

On macOS the server checks the Darwin dataless flag and treats a nonempty regular file with zero allocated blocks as unavailable. This conservative fallback can also skip a sparse local file. Scans, full verification, downloads and `-check` skip detected placeholders. Diagnostics report `unavailable` separately from malformed books. Use Finder to download a selected book and let the next scan pick it up.

This was tested with a synthetic EPUB evicted from an isolated iCloud Drive folder on macOS. The cached listing survived, scans and a rejected download left it evicted, and an explicit restore made the original link work again. Other providers and platforms can fetch data when a file is opened. A metadata check cannot prevent eviction between the check and the open.

## Private cache and warm startup

The default cache base is `$XDG_CACHE_HOME/colophon` on Linux and `~/Library/Caches/colophon` on macOS (`os.UserCacheDir` plus `colophon`). Each resolved library root gets a private subdirectory named from a SHA-256 digest of the canonical root path, with mode `0700`. Existing path components use their actual on-disk spelling, so differently cased paths to the same root share one cache key and writer lock. SQLite metadata (`catalog.sqlite`) and the writer lock (`lock`) are created with mode `0600`; a separate private `thumbs` directory stores immutable JPEGs. `-cache-dir` overrides the base, never the per-root naming scheme, and is rejected when it resolves inside the library, including by filesystem identity across case variants.

At startup the executable enumerates top-level regular `.epub` files and compares each file's relative name, file identity, size and nanosecond modification and change times with the cached source fingerprint. Matching files reuse cached rows without opening EPUB contents; tests assert zero source opens on unchanged restarts. Changed or new files are hashed, parsed with the EPUB extractor, rechecked for stability, then one transaction writes a complete new generation: normalized edition, title, person, identifier, date, series, subject, cover, warning and search-term tables plus source fingerprints. The transaction switches the current generation pointer and prunes the retired generation; a failed scan or commit leaves the last committed generation and its catalog change time intact.

Schema and extractor versions are stored independently in the cache. Filesystem and catalog timestamps are stored as seconds plus nanoseconds, preserving dates outside the Unix-nanosecond range without wraparound. Colophon rebuilds its managed cache files from the EPUBs on a version mismatch, detected database corruption or inconsistent cached records. Other errors such as lock contention or permission failures stop startup without clearing the cache. A digest of the visible overlay projection and its timestamps are kept as private cache metadata so warm restarts preserve `Updated`, `CatalogUpdated` and catalog validators without storing classification rows or reading records; cache rebuilds discard this metadata. See the [SQLite qualification](docs/sqlite.md) for build measurements and licensing. Cache loss preserves bibliographic extraction results and deterministic single-book IDs, but re-estimates added dates and resets change timestamps and may reset continuity across edits. A second process opening the same root is refused by the writer lock (`ErrCacheLocked`).

A previously populated root that suddenly enumerates as empty is treated as suspicious when the directory identity changed (for example a disconnected or replaced mount); startup refuses to remove the cached catalog. With the same root identity, a repeated empty enumeration confirms deletion and commits a valid empty generation, so deleting the last book advances the feeds. A changed file that can no longer be read keeps its last-good metadata with a stale flag and a warning; downloads for it return 503 until the source matches the persisted fingerprint again. A broken new sibling only produces a warning.

`-reset-cache` removes Colophon's managed files for one root under the explicit cache base. It never recursively clears the supplied cache base, leaves unknown files in the per-root directory untouched, does not follow symlinks at managed names, refuses to run while the library holds the writer lock, and requires the library path to resolve so the per-root directory can be located.

## Identity, change time and added-date limits

Each file instance receives an opaque public edition ID (`urn:colophon:edition:…`) seeded from the initial content digest; bibliographic identifiers and work keys remain separate fields. IDs are persisted with each generation and reused across warm restarts.

- Byte-identical copies receive distinct IDs. When a copy appears next to an existing book, the existing book keeps its Atom ID and acquisition URL, and adding or removing the copy never changes the original. If the original is removed instead, the surviving copy keeps the ID it was assigned. Duplicate public IDs are rejected before any generation is published.
- An unambiguous rename (one disappeared path and one new path with the same digest) preserves the ID and added time.
- Identical bytes at the same path keep the ID. If the bytes change, a same-path replacement preserves the ID only when both versions declare the same nonempty package primary identifier. A changed or missing primary identifier, an ambiguous multi-file rename, or an unrelated replacement gets a fresh ID.
- A mutable filename or work key is never the Atom ID. Cache loss may reset ID continuity across edits and duplicate-copy history.

**Recently Added** sorts by the stored `Added` date, newest first. On the first scan, Colophon estimates when each book arrived using the same file dates as book-agent. On macOS it prefers creation time. When that is missing or later than the scan, it tries modification time. Linux uses modification time. If neither is usable, Colophon uses the scan time. Copying or syncing a library can change these dates.

After the first scan, a new edition gets the time Colophon discovers it, even if its file is years old. Restarts, unambiguous renames and edits that preserve the edition ID keep its date. A cache rebuild estimates dates from files again.

**Upgrading from v0.0.1 to v0.0.2** requires no cache reset. Keep the same library path and cache. On the first successful scan Colophon recovers dates for the initial import without opening unchanged EPUBs. The old cache retained only the latest catalog. When every generation still has an addition, the earliest timestamp identifies the original import. Otherwise Colophon estimates it from the oldest shared timestamp preceding the latest catalog change. This may miss a lone survivor or misidentify an older batch if all originals were removed. Later timestamps stay intact.

**Upgrading from v0.0.2, or from v0.0.1 while skipping v0.0.2**, keeps the same library path and cache, but the first startup after upgrading rebuilds the managed cache once because the cache schema and extractor versions changed. The rebuild reopens every EPUB, re-estimates `Added` dates from file dates, clears cached cover images, and resets `Updated`, `CatalogUpdated` and catalog validators. It may also reset ID continuity across edits. Later startups reuse the rebuilt cache.

`Updated` tracks changes to the edition for Atom entries. `CatalogUpdated` tracks committed catalog changes, including additions, removals and corrected ordering. Both use the scan clock independently of file dates. Unchanged restarts and failed scans keep the prior times.

## Metadata and downloads

At startup the server resolves `META-INF/container.xml`, reads the declared package document and manifest relative to it, and builds an immutable snapshot with title, creators, public edition ID, modification time and a verified source reference. EPUB 3 refinements, EPUB 2 legacy attributes and legacy `<dc-metadata>`/`<x-metadata>` wrappers are preserved separately from derived display values:

- ordered titles keep main, subtitle, alternate-script, language, file-as and display-sequence values; display pairs compatible explicitly labeled subtitles with the selected main title using each title's display sequence when present and document position otherwise, with document position breaking ties, never attaching another main title's subtitle. Search includes every variant, including translations;
- creators and contributors stay separate with roles, sort names and alternate scripts; a translator remains a contributor;
- all identifiers retain schemes, the package primary identifier and work references, distinct from Colophon's opaque edition ID;
- dates retain original text and year, month, day or full-timestamp precision, while package modification and filesystem modification remain separate fields;
- EPUB 3 collection memberships resolve `collection-type` and `group-position` by refinement target, with Calibre pairs as fallback, including Calibre positions for an unnumbered same-named EPUB 3 series, numeric decimal positions, blank unnumbered memberships and conflict warnings;
- publisher, multiple languages, rights, subjects and plain-text descriptions are retained;
- cover references prefer a declared EPUB 3 `cover-image`, then the EPUB 2 cover ID, then a supported guide cover, trying later candidates if an earlier cover is unusable; duplicate resolved paths keep their first source, and at most 16 distinct candidates are retained with a warning when more are omitted;
- container, package and cover-page XML accept UTF-8, UTF-16 with or without a BOM, and encodings declared in the XML prolog, while unknown or malformed encodings fail cleanly;
- multiple renditions and malformed refinements produce per-book warnings; a missing title uses a marked filename fallback.

Acquisition entries emit bibliographic date as Dublin Core `dcterms:issued` at its declared precision, and omit Atom `published` unless a reliable full timestamp exists. Entry content includes contributors and series for clients ignoring extension elements. A book without creators keeps the `by unknown author` fallback.

`-check` inspects every regular, non-hidden top-level `.epub` file (skipping symlinks, directories, dotfiles and other extensions) without opening a server or using the cache. It prints a line per problem file with `warning:` for a usable book with recoverable issues, `unavailable:` for a file whose contents are not local, or `error:` for a fatal archive/package failure, followed by totals. Unavailable files count toward the warnings total. `-check -json` writes the same report to standard output as JSON with per-file `status`, `fatal`, `error` and `warnings` fields plus `totals` (`files`, `books`, `warnings`, `errors` and, when present, `unavailable`). Neither output contains the absolute library path.

Normalized, case-folded, accent-insensitive search inputs over titles, people, series, identifiers, subjects and filename are prepared per edition and cached in normalized tables. Search indexes both raw and compact identifier forms (for example ISBN with and without hyphens).

A broken sibling produces a warning and is skipped without affecting valid books. Downloads reopen the file through the library root and verify that it is still the same regular file with the same size, modification time and change time (falling back to a streaming SHA-256 check where change time is unavailable or falls on a whole second). Missing files, symlinks and detected changes return 503 before conditional, HEAD, range and ordinary downloads. This check depends on filesystem timestamp precision. It cannot prevent edits during an active transfer. A changed, unreadable file keeps its cached metadata marked stale rather than serving changed bytes under old metadata.

Date parsing accepts ISO-style year, year-month, year-month-day and RFC 3339 timestamps; unrecognized values are preserved with a warning. Markup in descriptions is reduced to plain text, and accent folding covers common and extended Latin characters and ligatures.

## Install on a Linux server

Build for the server's processor on your development machine. For an ARM64 server change amd64 to arm64.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/colophon .
```

Copy just `dist/colophon` to the server. Make it executable and run it as a user with read access to the books and write access to its cache directory. The default listener is loopback. Use `-listen 192.168.1.20:8766` with the server's own address only on a trusted LAN. No authentication or TLS is built in. SQLite is provided by the pure-Go `modernc.org/sqlite` driver, so CGO is not required; the database is only a private disposable cache and needs no database installation.

## Develop

Run `gofmt -l .`, `go test ./...`, `go vet ./...`, `go test -race ./...` and `CGO_ENABLED=0 go build -o colophon .`. Run `python3 scripts/live_probe.py` for a live HTTP probe that builds a temporary binary by default and checks strong catalog ETags, malformed preconditions and rescan validator changes against a temporary library; pass an executable path to probe an existing build. Use generated EPUB fixtures in temporary directories and pass temporary cache directories in tests; never point tests at a user library or the real user cache. Keep books, personal records and generated caches out of Git.
