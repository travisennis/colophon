# Reader compatibility

Use this shelf to distinguish server behavior from a particular reader's controls, cache and firmware. It contains only fictional stories. The generator is a development tool. The installed Colophon server is still one executable.

## Prepare a clean shelf

Run from the repository root. Use a new temporary directory for each run. The generator publishes complete files without overwriting existing books.

```sh
work=$(mktemp -d)
go run ./cmd/readershelf "$work/books"
CGO_ENABLED=0 go build -o "$work/colophon" .
"$work/colophon" -check "$work/books"
printf 'Test directory %s\n' "$work"
"$work/colophon" -cache-dir "$work/cache" -rescan-interval 2s \
  -listen 127.0.0.1:8767 "$work/books"
```

For a physical device on a trusted LAN, replace 127.0.0.1 with the server's private LAN address in the command and catalog URL. The test server offers unauthenticated HTTP. Share only the temporary shelf. Keep the server running through the refresh step, then stop it with Ctrl-C.

## Client checklist

Record the date, Colophon revision, device, firmware or app version, OS, network and whether the client started with a cached catalog. Mark each step passed, failed, unsupported or untested. Record error messages, workarounds and manual refreshes.

1. Add `http://127.0.0.1:8767/opds`. Verify All Books, Recently Added, Authors, Series and Subjects. Series is intentionally empty.
2. Open All Books. Look for Beacon 01 through 30, then 31 and 32 on the next page. Record whether the client scrolls, offers a button or stops. Go back and forward and check for omissions or duplicates.
3. Inspect Beacon 31. Look for the numbered lighthouse at thumbnail and detail size. Distinguish feed artwork from a cover extracted after download.
4. Download Beacon 31, open it and confirm the heading and first sentence “The lighthouse flashes twice.” The author is Zoë Marin.
5. Search for `Beacon 31` and compare the result with the browsed edition. If search is unavailable, use All Books or browse Authors → Zoë Marin and Subjects → Ships & Signals. Check whether each route reaches page two.
6. In a second terminal at the repository root, set `work` to the printed test directory and run `go run ./cmd/readershelf -add "$work/books"`. Wait for the server's 33-book scan. Refresh Recently Added and confirm Beacon 33 appears first without restarting Colophon. Reopen All Books and check page two. Record any client cache delay.

## Protocol checks

Run `go test -count=1 ./internal/httpserver ./internal/opds` for the offline suite or `go test -count=1 -run '^TestReaderWorkflow$' ./internal/httpserver` for the end-to-end path alone. The tests start local servers and use disposable libraries.

- [Atom §4](https://www.rfc-editor.org/rfc/rfc4287#section-4) defines the feed and entry structure. Check the Atom namespace, feed author, titles, absolute stable IDs and UTC RFC 3339 update times. An addition advances the catalog timestamp and leaves the previous edition ID and update time intact.
- [OPDS 1.2 §§2–3](https://specs.opds.io/opds-1.2.html) distinguish navigation and acquisition profiles. Follow subsection links, check self, start, up and page relations, then follow search to the OpenSearch description and substitute a URL-encoded query into the acquisition template.
- [OPDS 1.2 §§5–6](https://specs.opds.io/opds-1.2.html) cover publication metadata and acquisition. Check Atom category terms, a single rights element, plain-text summaries, the two JPEG relations and an EPUB acquisition link with matching media type and bytes. The tests inspect a chapter inside the downloaded archive.

These are targeted regression checks. A successful suite does not establish interoperability with a physical device.

## Observations

### Knossos 0.2.0 on macOS ARM64

Tested Colophon `c89ce98` on December 24, 2026 with [Knossos revision 3b82029](https://github.com/VoidWalker02/Knossos/tree/3b82029) with Textual 8.2.8 and EbookLib 0.21 in an isolated home directory. Used the application's headless Textual test driver against a running Colophon binary and a fresh cache.

| Action | Result |
| --- | --- |
| Open catalog and All Books | Passed. Five sections, then 30 books in order. |
| Page two | Partial. The parser resolved the next URL. The catalog screen had no next-page control. Calling its own feed loader with that URL showed Beacon 31 and 32. |
| Cover | Both image links parsed. HTTP requests returned JPEGs. The text catalog did not display them. The downloaded EPUB yielded an embedded cover. |
| Acquire and open | Passed after loading page two. Selecting Beacon 31 opened the reader screen. The chapter text matched and the saved EPUB was byte-identical. Calibre 9.15 also read its title, author and subject. |
| Search | Failed in this client. It requested the description URL as a results feed and showed zero entries. The separate OpenSearch protocol test returned the expected edition. |
| Live addition | Passed. Opening Recently Added in a new client session showed Beacon 33 first. The server stayed running and opened one new source. Same-session cache expiry was untested. |

### CrossPoint X3

The [CrossPoint OPDS guide](https://crosspointreader.com/guides/opds-catalogs) describes adding a server through Settings → Connectivity → OPDS Servers or the File Transfer settings page. Menu names may vary by firmware. Leave credentials empty on this test shelf. The physical run used the 32-book shelf on a trusted LAN with the Slice 06 server (d202bbb). The X3 ran CrossPoint firmware 2.1.0.

| Action | Result |
| --- | --- |
| Browse and paginate | Passed. The reader showed Beacon 30 and then Beacon 31 beyond the first page. Finding the pagination controls took some exploration. |
| Download | Passed for Beacon 30. Beacon 31 was visible, but was not downloaded. |
| Open chapter | Passed. Beacon 30 opened on the X3 and displayed “The lighthouse flashes twice.” |
| Catalog artwork | Passed. The X3 displayed covers while browsing. |
| Search | The X3 offers catalog search. Confirm whether searching for `Beacon 31` returns the matching book. |
| Live addition | Passed. The X3 showed Beacon 33 first in Recently Added after Colophon indexed it without restarting. |

## Baseline on the synthetic shelf

Apple M5, macOS ARM64, Go 1.27.5, CGO disabled, stripped executable, loopback HTTP, empty private cache. The server indexed 32 books with 600×900 JPEG covers. Its peak resident memory was 58.0 MiB, measured by the parent process using macOS child resource usage after shutdown. Uncompressed XML sizes were 2,104 bytes for the root, 32,610 bytes for page one and 3,130 bytes for page two.

For each row, issue 30 sequential requests over one persistent connection. Time through reading the full response body. Use the median and the 29th sorted sample. Fetch the thumbnail of each first-page entry once before repeating the same URLs. Each first request also generates the larger JPEG.

| Request | Median | p95 |
| --- | ---: | ---: |
| All Books page one | 0.359 ms | 0.667 ms |
| First thumbnail, both sizes generated | 12.088 ms | 16.807 ms |
| Cached thumbnail | 0.116 ms | 0.147 ms |
| Cached display cover | 0.117 ms | 0.137 ms |

All 32 source SHA-256 digests matched before and after the run. These measurements exclude Wi-Fi, device rendering and client caching. No default was tuned from this sample.
