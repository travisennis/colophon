# Colophon

A metadata-first EPUB library and OPDS server for a directory of books.

**Status — slice 00.** The executable checks a directory and serves a health endpoint. Book feeds, downloads and the web catalog are planned. Follow the [implementation slices](docs/implementation.md) for progress and the [design](docs/design.md) for decisions.

## Run from source

With Go 1.27 installed, run these commands in the checkout.

```sh
CGO_ENABLED=0 go build -o colophon .
./colophon -check "$HOME/Books"
./colophon "$HOME/Books"
```

Open [the health check](http://127.0.0.1:8766/healthz) or run `curl -fsS http://127.0.0.1:8766/healthz` in another terminal. Stop with Ctrl-C. To install on this machine, run `CGO_ENABLED=0 go install .` with your Go bin directory on PATH.

The check counts regular, non-hidden files ending in .epub, case-insensitively, directly inside the directory. It skips symlinks and leaves file contents unopened. It cannot validate book metadata yet.

## Install on a Linux server

Build for the server's processor on your development machine. For an ARM64 server change amd64 to arm64.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/colophon .
```

Copy just `dist/colophon` to the server. Make it executable and run it as a user with read access to the books. The default listener is loopback. Use `-listen 192.168.1.20:8766` with the server's own address only on a trusted LAN. No authentication or TLS is built in.

## Develop

Run `go test ./...` and `go vet ./...`. Use generated fixtures in temporary directories. Keep books, personal records and generated caches out of Git.
