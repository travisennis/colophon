# Colophon

A metadata-first EPUB library and OPDS server for a directory of books.

**Status — slice 02.** The executable scans top-level EPUBs, preserves EPUB 2 and 3 publication metadata, serves OPDS navigation and acquisition feeds, and downloads verified original EPUB bytes. Search, covers, persistent caching, background refresh and the web catalog are planned. Follow the [implementation slices](docs/implementation.md) for progress and the [design](docs/design.md) for decisions.

## Run from source

With Go 1.27 installed, run these commands in the checkout.

```sh
CGO_ENABLED=0 go build -o colophon .
./colophon -check "$HOME/Books"
./colophon -check -json "$HOME/Books"
./colophon "$HOME/Books"
```

Open the [OPDS catalog](http://127.0.0.1:8766/opds) or run `curl -fsS http://127.0.0.1:8766/opds` in another terminal. The navigation feed links to the acquisition feed at `/opds/books`, whose entries link to original EPUB downloads at `/books/{id}/download`. The [health check](http://127.0.0.1:8766/healthz) stays available for scripts. Stop with Ctrl-C. To install on this machine, run `CGO_ENABLED=0 go install .` with your Go bin directory on PATH.

At startup the server resolves `META-INF/container.xml`, reads the declared package document and manifest relative to it, and builds an immutable list with title, creators, public edition ID, modification time and a verified source reference. EPUB 3 refinements and EPUB 2 legacy attributes are preserved separately from derived display values:

- ordered titles keep main, subtitle, alternate-script, language, file-as and display-sequence values; display adds compatible explicitly labeled subtitles to the main title. Search includes every variant, including translations.
- creators and contributors stay separate with roles, sort names and alternate scripts; a translator remains a contributor;
- all identifiers retain schemes, the package primary identifier and work references, distinct from Colophon's opaque edition ID;
- dates retain original text and year, month, day or full-timestamp precision, while package modification and filesystem modification remain separate fields;
- EPUB 3 collection memberships resolve `collection-type` and `group-position` by refinement target, with Calibre pairs as fallback, numeric decimal positions, blank unnumbered memberships and conflict warnings;
- publisher, multiple languages, rights, subjects and plain-text descriptions are retained;
- cover references prefer a declared EPUB 3 `cover-image`, then the EPUB 2 cover ID, then a supported guide cover;
- multiple renditions and malformed refinements produce per-book warnings; a missing title uses a marked filename fallback.

Acquisition entries emit bibliographic date as Dublin Core `dcterms:issued` at its declared precision, and omit Atom `published` unless a reliable full timestamp exists. Entry summaries include contributors and series for clients ignoring extension elements. A book without creators keeps the `by unknown author` fallback.

`-check` inspects every regular, non-hidden top-level `.epub` file (skipping symlinks, directories, dotfiles and other extensions) without opening a server. It prints a line per problem file with `warning:` for a usable book with recoverable issues or `error:` for a fatal archive/package failure, followed by totals. `-check -json` writes the same report to standard output as JSON with per-file `status`, `fatal`, `error` and `warnings` fields plus `totals` (`files`, `books`, `warnings`, `errors`). `-json` requires `-check`. Neither output contains the absolute library path.

Normalized, case-folded, accent-insensitive search inputs over titles, people, series, identifiers, subjects and filename are prepared per edition; there is no search endpoint yet. Search indexes both raw and compact identifier forms (for example ISBN with and without hyphens).

A broken sibling produces a startup warning and is skipped without affecting valid books. Downloads reopen the file through the library root and verify that it is still the same regular file with the same size, modification time and inode change time (falling back to a streaming SHA-256 check where change time is unavailable or falls on a whole second). Missing files, symlinks and detected changes return 503 before conditional, HEAD, range and ordinary downloads. This check depends on filesystem timestamp precision. It cannot prevent edits during an active transfer.

The list is held in memory only; persistent caching, background rescans, cover delivery and search arrive in later slices. Observed-addition and indexing timestamps will be added with the persistent cache; current metadata keeps package modification and filesystem change separate. Date parsing accepts ISO-style year, year-month, year-month-day and RFC 3339 timestamps; unrecognized values are preserved with a warning. Markup in descriptions is reduced to plain text, and accent folding covers common Latin characters and ligatures.

## Install on a Linux server

Build for the server's processor on your development machine. For an ARM64 server change amd64 to arm64.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/colophon .
```

Copy just `dist/colophon` to the server. Make it executable and run it as a user with read access to the books. The default listener is loopback. Use `-listen 192.168.1.20:8766` with the server's own address only on a trusted LAN. No authentication or TLS is built in.

## Develop

Run `gofmt -l .`, `go test ./...`, `go vet ./...`, `go test -race ./...` and `CGO_ENABLED=0 go build -o colophon .`. Use generated fixtures in temporary directories. Keep books, personal records and generated caches out of Git.
