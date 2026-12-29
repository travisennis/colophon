# Colophon design

This document describes the target. The [work list](implementation.md) tracks what ships today.

## Product contract

One command, `colophon DIRECTORY`, turns a flat collection of EPUBs into a searchable library. A reader can find a book by its embedded title, author, translator, subject or series, inspect its cover and acquire the original bytes. A phone browser and an OPDS client see the same ordering and metadata. No account, import, source edits, internet lookups or directory reorganization. The directory alone is sufficient.

The first release targets one owner, one library per process and a trusted network. No acquisition from external catalogs, metadata editing, conversion, DRM processing, ratings writes, sync of reading positions or remote administration. Preserve the existing browser reader as a separate tool until a safe in-browser reading design exists. Defer OPDS 2 until real client demand.

## Why Go

Go gives us ZIP, XML, HTTP range serving, templating, embedding, testing and cross-compilation with a small build surface. Use net/http, html/template, embed.FS and a little browser JavaScript. Compile templates, CSS, JS and migrations into the executable. No runtime package manager, external image converter or frontend build server. Build with CGO_ENABLED=0. Verify each target before promising support.

Python offers direct reuse of book-agent's tools but makes standalone distribution more involved. Rust can meet the deployment goal, with more implementation work for this team's small HTTP and indexing workload. Go's tradeoff is implementing EPUB semantics explicitly and qualifying a pure-Go SQLite driver. Prototype modernc.org/sqlite and a Go image scaler against the release matrix, binary size and memory budgets before pinning dependencies. SQLite is a private cache file. The server requires no database installation.

## Process and storage

- Default listener 127.0.0.1:8766 leaves the existing catalog server running alongside Colophon. An explicit -listen selects a trusted LAN address. Print the catalog URL when ready. Support -check for offline diagnostics, -version, -cache-dir, -rescan-interval and optional -config, which defaults to colophon/colophon.json under ~/.config (or XDG_CONFIG_HOME) when that file exists; an explicit empty -config disables configuration. Explicit flags override config and defaults. Reject unknown keys and cache paths inside the library. Prepare the root and cache before printing catalog URLs, and omit filesystem paths from startup errors.
- Resolve the root once. Enumerate top-level regular EPUB files only. Skip dotfiles, symlinks, unrelated extensions and subdirectories. Open through a rooted filesystem handle, reject link substitution and verify file identity at use. Never expose a filesystem listing. A future recursive mode must be explicit.
- Use a per-root cache under the OS user cache directory with owner-only permissions. Separate SQLite metadata from immutable thumbnail files. Lock out a second writer. Version the schema, extractor and thumbnail recipe independently. Compare canonical filesystem identities when rejecting cache paths inside the library and when deriving per-root keys, so case variants share containment, key and lock behavior. Store persisted times as seconds plus nanoseconds rather than a single Unix-nanosecond integer so filesystem dates outside that range round-trip without wrapping. A failed migration can rebuild derived state in a new directory and switch after validation. Never recursively clear a user-supplied path.
- Serve the last committed generation during refresh. On cold start expose health immediately and return 503 with Retry-After on catalog routes until the first generation commits. Empty libraries are valid. Distinguish readiness from liveness. Handle SIGINT and SIGTERM by cancelling indexing and draining requests.
- Reconcile at startup and every 60 seconds by default. One scan at a time, bounded workers, coalesce overlapping triggers. Compare relative name, file identity, size and nanosecond mtime before opening books. Recheck after extraction and retry unstable copies later. Provide a full verification pass for changes that preserve stat fields. Catalog requests never initiate a scan.
- Commit inserts, replacements, joins and removals together. Only infer deletion from a successful enumeration. Treat a disconnected mount or unexpectedly empty previously populated root as suspect and require confirmation by a subsequent healthy scan. Preserve last-good data with a visible stale flag for unreadable files. Never deliver a changed file under stale metadata.
- On macOS check cloud availability before opening data. Skip known placeholders during background work, keep cached entries and mark unavailable downloads with a retryable error. Show uncached placeholders in diagnostics. On unsupported filesystems opening files may cause hydration. Document that limitation. No automatic bulk download.

## Modules and data flow

| Module | Interface and responsibility |
| --- | --- |
| cmd or root main | Parse settings, own lifetime, connect modules. Keep the installable main package at the repository root. |
| internal/epub | Read a sized random-access source into a publication and warnings. Resolve the cover separately. Hide ZIP, namespaces, refinements and resource paths. |
| internal/library | Refresh a root, list a typed query, get a publication, open a verified edition or image. Own identity, ordering, SQLite, generations, thumbnails and source validation. |
| internal/bookagent | Load an optional coherent snapshot of classification and reading records. Return matches, uncertainty and diagnostics. No dependency on Python at runtime. |
| internal/opds | Translate library results into Atom, OpenSearch and navigational links. |
| internal/web | Render the same queries as HTML and small JSON responses. Embed assets here. |
| internal/httpserver | Mount handlers, serve shared resources, enforce request limits, caching, availability and safe errors. |

Start with concrete packages. Add Go interfaces at the consuming seam when two implementations actually need to vary. Both presentations use the same query and download logic. Neither reads EPUBs or CSVs directly.

## Publication fidelity

Follow [EPUB 3.3](https://www.w3.org/TR/epub-33/) and handle EPUB 2 legacy metadata, including `<dc-metadata>` and `<x-metadata>` wrappers. Resolve META-INF/container.xml, then the declared package and manifest relative to it. Flag multiple renditions for review. Preserve original ordered values and derived display values separately.

| Field | Interpretation |
| --- | --- |
| Titles | Keep main, subtitle, alternate titles, language, file-as and display sequence. Use each title's display sequence when present and document position otherwise, with document position breaking ties, and pair subtitles with the selected main title rather than collecting subtitles from another main title. Search all variants. Never concatenate translations blindly. |
| People | Keep creators and contributors separately, including roles, sort names and refinements. Index each person. A translator remains a translator. |
| Dates | Preserve original text and year, month or day precision. For book-agent, dc:date means first publication, including its omnibus convention. For arbitrary EPUBs label it publication date. Keep package modification, observed addition, filesystem change and indexing time separate. |
| Identifiers | Retain all identifiers, schemes, primary package identifier and work references. Distinguish edition from work. Never merge books solely by title or ISBN. |
| Series | Resolve EPUB 3 collection-type and group-position by refinement target. Accept Calibre pairs as fallback, inheriting a matching Calibre position for an unnumbered EPUB 3 series. Keep multiple memberships, distinguish sets, report conflicts. Sort decimal positions numerically and leave blanks unnumbered. |
| Other | Preserve publisher, languages, rights, subjects and description with provenance. Render untrusted markup as plain text. Prefer declared EPUB 3 cover-image, then EPUB 2 cover ID, then a supported guide reference; deduplicate by resolved archive path, bound the ordered candidates with a truncation warning, and let the first usable cover win. Decode container, package and cover-page XML from UTF-8, UTF-16 or a declared prolog encoding. |

Report missing fields and malformed packages per book. Use a marked filename fallback only when no usable title exists. Preserve dates like 1895 without manufacturing January 1. Atom updated is the entry's actual change timestamp. Emit bibliographic date separately with its precision. Omit optional Atom published when no reliable full timestamp exists.

## Identity, index and search

Give each file instance an opaque public edition ID, distinct from bibliographic identifiers. Seed it from a digest of the initial bytes, disambiguating identical copies by relative name. Preserve it for an unambiguous rename by digest and for a metadata edit with matching primary identifier at the same path. Assign a fresh ID on ambiguous replacement. Keep digest and public ID separate. Seed Recently Added from file creation time or modification time on initial import. Use first observation for new editions after that. Cache loss re-estimates added dates and can break continuity across edits. Never use a mutable filename or a work key as the Atom ID. Keep the same ID in search and browse.

Store editions, source fingerprints, ordered title/person/identifier rows, series memberships, subjects, cover references, warnings and optional overlays. Index sort keys and foreign keys. Keep normalized search text per edition. Begin with case-folded, accent-insensitive substring matching over titles, contributors, series, identifiers, subjects and filename. Measure before adding full-text indexing. Preserve display text. Use deterministic title and ID tie-breakers, missing values last. Page after filtering and ordering. Cache validators incorporate generation, normalized query, page and representation. Image validators depend only on source and recipe. No cover bytes in list responses.

## Delivery

Follow [OPDS 1.2](https://specs.opds.io/opds-1.2.html) and [Atom](https://www.rfc-editor.org/rfc/rfc4287). Keep navigation and acquisition feeds separate. Use Atom namespace, stable absolute urn IDs, UTC updates, feed author, correct profile and kind, self/start/up/search links and first/previous/next/last where applicable. Preserve filters and query parameters on links. Use relative same-origin links unless a configured public base URL is required by a reader. Never construct public links from unchecked headers. Evaluate `If-Match` before `If-None-Match` consistently across catalog feeds, downloads and images: use strict entity-tag list parsing, strong comparison for `If-Match` with 412 on failure, weak comparison for `If-None-Match` with 304 on GET/HEAD matches, and strip the evaluated headers before delegating range and date handling. Emit strong ETags for catalog feeds and downloads, reject malformed precondition lists instead of matching them, and set cache headers consistently on errors as well as successful responses.

| Route | Result |
| --- | --- |
| /opds | Navigation to all books, recent additions, authors, series, subjects and available enriched shelves |
| /opds/authors, /opds/series, /opds/subjects | Navigation to opaque group IDs with counts |
| /opds/books, /opds/recent, /opds/series/{id}, /opds/authors/{id}, /opds/subjects/{id} | Acquisition feeds with complete entries, 30 entries per page by default, cap 100 |
| /opds/search.xml, /opds/search?q=… | OpenSearch description and paged acquisition results |
| /books/{id}/download | Original application/epub+zip, safe UTF-8 attachment name, GET/HEAD, conditional and byte-range requests |
| /books/{id}/cover, /books/{id}/thumbnail | Separate display and small reader images, proper media type, conditional caching |
| /, /books/{id}, /api/books, /api/books/{id} | Browser grid, details and paged JSON. Share filters, sorting and book links. HTML detail list context is advisory: unparseable, invalid or unavailable context falls back to the default Back link instead of rejecting the book, while unknown IDs remain 404. API detail ignores list-context query parameters. Validate detail list context without building a catalog page. |
| /healthz, /readyz | Liveness and ability to query a committed generation |

Use standard acquisition, image and image/thumbnail relations. Include series and contributor details in human-readable summaries for clients ignoring extensions. Reject invalid list page numbers and unsupported sorts with 400. Unknown IDs return 404. Unavailable files return 503. Empty results remain valid feeds. No private paths, raw diagnostics or reading notes in responses.

## Optional book-agent integration

Configure individual read-only CSV paths relative to the config file. A missing configuration means no personal data. Match library and shortlist by exact filename. Keep EPUB values alongside classification, label conflicts and prefer explicit classification for personal shelves. Never let an empty cell erase embedded data. Honor genre lists, work keys, form, length, print versus estimated pages and first publication year. Accept plain decimal series positions only. Refresh overlays independently from EPUB extraction. Validate headers, duplicate keys and incomplete updates. Derive catalog validators and change timestamps from the matched classifications visible on books, keeping the raw CSV digest for reload detection so formatting, row order and unmatched rows do not invalidate caches. Persist only a digest of the visible overlay projection and its timestamps as private cache metadata so warm restarts retain validators without feeding cached metadata into classification rows or reading records; cache rebuilds discard it. Reject same-size CSV rewrites that restore mtime by comparing inode change time around the read, with a second-read fallback for coarse or unavailable change times. Retain last good data on parse failure and drop disabled sources immediately.

Use book-agent's confirmed versus possible match semantics for history and set-aside events. Validate parity on synthetic shared cases. A possible match is a separate review state. Confirmed set-aside takes precedence over possible set-aside for the same work, and year `0000` is rejected in reading dates. Never infer completion from a rating or a skipped series number. Keep shortlist, read status, ratings and history private by default. Require explicit exposure of personal shelves on a shared listener. Never export notes or set-aside reasons. Do not read inboxes, archives, credentials or case files.

The [reading allowlist](../README.md#private-reading-shelves) applies equally to every listener. Disabled inputs stay unopened. Project allowed fields before computing validators or rendering either interface. Never persist reading records in the EPUB cache. A changed configuration revokes the old projection at the next poll. A malformed configuration fails closed for reading data. Same-path edits to the data files retain the last validated snapshot until a coherent update is ready.

## Resource and privacy constraints

Bound ZIP entry count, XML bytes, decompression, decoded image dimensions, concurrent jobs and request duration. Reject archive paths escaping the package, external fetches, unsupported image formats and unsafe markup. No archive extraction to disk. Use escaped templates, restrictive browser content policy, same-origin requests and no analytics. Keep logs free of personal queries and absolute book paths by default. Disable arbitrary path downloads. LAN users with access can download the collection. Recommend a private network or authenticated TLS proxy for remote use. No direct public exposure.
