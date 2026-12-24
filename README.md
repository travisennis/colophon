# Colophon

A metadata-first EPUB library and OPDS server for a directory of books.

**Status — slice 01.** The executable scans top-level EPUBs, serves OPDS navigation and acquisition feeds, and downloads verified original EPUB bytes. Search, covers, persistent caching, background refresh and the web catalog are planned. Follow the [implementation slices](docs/implementation.md) for progress and the [design](docs/design.md) for decisions.

## Run from source

With Go 1.27 installed, run these commands in the checkout.

```sh
CGO_ENABLED=0 go build -o colophon .
./colophon -check "$HOME/Books"
./colophon "$HOME/Books"
```

Open the [OPDS catalog](http://127.0.0.1:8766/opds) or run `curl -fsS http://127.0.0.1:8766/opds` in another terminal. The navigation feed links to the acquisition feed at `/opds/books`, whose entries link to original EPUB downloads at `/books/{id}/download`. The [health check](http://127.0.0.1:8766/healthz) stays available for scripts. Stop with Ctrl-C. To install on this machine, run `CGO_ENABLED=0 go install .` with your Go bin directory on PATH.

At startup the server reads each candidate's declared package document to build an immutable list with title, creators, public edition ID, modification time and a verified source reference. A broken sibling produces a warning and is skipped without affecting valid books. Downloads reopen the file through the library root and verify that it is still the same regular file with the same size, modification time and inode change time (falling back to a streaming SHA-256 check where change time is unavailable or falls on a whole second). Missing files, symlinks and detected changes return 503 before conditional, HEAD, range and ordinary downloads. This check depends on filesystem timestamp precision. It cannot prevent edits during an active transfer.

`-check` counts regular, non-hidden files ending in .epub, case-insensitively, directly inside the directory. It skips symlinks and leaves file contents unopened. The list is held in memory only; persistent caching and background rescans arrive in later slices.

## Install on a Linux server

Build for the server's processor on your development machine. For an ARM64 server change amd64 to arm64.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/colophon .
```

Copy just `dist/colophon` to the server. Make it executable and run it as a user with read access to the books. The default listener is loopback. Use `-listen 192.168.1.20:8766` with the server's own address only on a trusted LAN. No authentication or TLS is built in.

## Develop

Run `gofmt -l .`, `go test ./...`, `go vet ./...`, `go test -race ./...` and `CGO_ENABLED=0 go build -o colophon .`. Use generated fixtures in temporary directories. Keep books, personal records and generated caches out of Git.
