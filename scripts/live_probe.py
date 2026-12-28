#!/usr/bin/env python3
"""Probe a live Colophon server for strong catalog ETags and precondition handling.

The probe builds the current checkout by default (or accepts an existing binary),
starts it against a temporary library of synthetic EPUBs with an isolated cache,
and exercises catalog feeds, malformed conditional headers and a live rescan.
"""
import argparse
import http.client
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlsplit
from xml.sax.saxutils import escape
import zipfile

TITLE = "Live Probe Book"
SECOND_TITLE = "Live Probe Second"
AUTHOR = "Probe Author"
SECOND_AUTHOR = "Second Probe Author"
SUBJECT = "Probe Subject"
RESCAN_INTERVAL = "250ms"
STARTUP_TIMEOUT = 20.0
RESCAN_TIMEOUT = 15.0
REQUEST_TIMEOUT = 5.0


class ProbeError(RuntimeError):
    pass


class Response:
    __slots__ = ("status", "etag", "body")

    def __init__(self, status, etag, body):
        self.status = status
        self.etag = etag
        self.body = body


class Probe:
    def __init__(self, base):
        parsed = urlsplit(base)
        if parsed.scheme != "http" or not parsed.hostname or not parsed.port:
            raise ProbeError(f"invalid server URL: {base!r}")
        self.host = parsed.hostname
        self.port = parsed.port
        self.precondition_checks = 0

    def get(self, path, headers=()):
        conn = http.client.HTTPConnection(self.host, self.port, timeout=REQUEST_TIMEOUT)
        try:
            conn.putrequest("GET", path)
            for name, value in headers:
                conn.putheader(name, value)
            conn.endheaders()
            response = conn.getresponse()
            body = response.read()
            return Response(response.status, response.getheader("ETag") or "", body)
        finally:
            conn.close()

    def expect(self, path, current_tag, name, headers, want, baseline):
        result = self.get(path, headers)
        self.precondition_checks += 1
        label = f"{path} {name}"
        check(result.status == want, f"{label}: status={result.status}, want {want}")
        check(result.etag == current_tag, f"{label}: ETag={result.etag!r}, want {current_tag!r}")
        if want == 200:
            check(
                baseline is not None and result.body == baseline,
                f"{label}: 200 body differs from baseline ({len(result.body)} vs {len(baseline or b'')} bytes)",
            )
        elif want == 304:
            check(not result.body, f"{label}: 304 response has {len(result.body)} body bytes")
        elif want == 412:
            check(b"precondition failed" in result.body, f"{label}: 412 body = {result.body!r}")


def check(condition, message):
    if not condition:
        raise ProbeError(message)


def assert_strong_etag(context, tag):
    check(bool(tag), f"{context}: missing ETag")
    check(not tag.startswith("W/"), f"{context}: ETag {tag!r} is weak, want strong")
    check(
        len(tag) >= 2 and tag[0] == '"' and tag[-1] == '"',
        f"{context}: ETag {tag!r} is not a quoted strong entity-tag",
    )
    for ch in tag[1:-1]:
        code = ord(ch)
        check(
            code >= 0x21 and code != 0x7F and ch != '"',
            f"{context}: ETag {tag!r} contains invalid opaque-tag byte {code:#04x}",
        )


def write_epub(path, title, creator, identifier, subject):
    container = """<?xml version="1.0" encoding="utf-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="book.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
"""
    package = f"""<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="id">{escape(identifier)}</dc:identifier>
    <dc:title>{escape(title)}</dc:title>
    <dc:creator>{escape(creator)}</dc:creator>
    <dc:language>en</dc:language>
    <dc:subject>{escape(subject)}</dc:subject>
  </metadata>
  <manifest>
    <item id="content" href="p.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="content"/>
  </spine>
</package>
"""
    chapter = f"""<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml">
  <head><title>{escape(title)}</title></head>
  <body><p>{escape(title)}</p></body>
</html>
"""
    with zipfile.ZipFile(path, "w") as archive:
        archive.writestr("mimetype", "application/epub+zip", compress_type=zipfile.ZIP_STORED)
        archive.writestr("META-INF/container.xml", container)
        archive.writestr("book.opf", package)
        archive.writestr("p.xhtml", chapter)


def read_log(path):
    try:
        return path.read_text(encoding="utf-8", errors="replace")
    except FileNotFoundError:
        return ""


def build_binary(repo_root, destination):
    env = os.environ.copy()
    env["CGO_ENABLED"] = "0"
    result = subprocess.run(
        ["go", "build", "-o", str(destination), "."],
        cwd=repo_root,
        env=env,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        raise ProbeError(f"go build failed (exit {result.returncode}):\n{result.stdout}{result.stderr}")
    return destination


def wait_for_base(stdout_path, proc, timeout):
    deadline = time.monotonic() + timeout
    while True:
        if proc.poll() is not None:
            raise ProbeError(f"server exited before listening (exit {proc.returncode})")
        match = re.search(r"^Library: (http://\S+)$", read_log(stdout_path), re.MULTILINE)
        if match:
            return match.group(1).rstrip("/")
        if time.monotonic() >= deadline:
            raise ProbeError("timed out waiting for the server listen address")
        time.sleep(0.02)


def wait_for_text(probe, path, text, timeout):
    needle = text.encode()
    deadline = time.monotonic() + timeout
    last = "no response"
    while True:
        try:
            result = probe.get(path)
            if result.status == 200 and needle in result.body:
                return result
            last = f"status={result.status}, body={len(result.body)} bytes"
        except (OSError, http.client.HTTPException) as exc:
            last = str(exc)
        if time.monotonic() >= deadline:
            raise ProbeError(f"timed out waiting for {text!r} at {path}: {last}")
        time.sleep(0.05)


def wait_for_etag_change(probe, path, old_tag, text, timeout):
    needle = text.encode()
    deadline = time.monotonic() + timeout
    last = "no response"
    while True:
        try:
            result = probe.get(path)
            if result.status == 200 and result.etag != old_tag and needle in result.body:
                return result
            last = f"status={result.status}, ETag={result.etag!r}, contains {text!r}={needle in result.body}"
        except (OSError, http.client.HTTPException) as exc:
            last = str(exc)
        if time.monotonic() >= deadline:
            raise ProbeError(f"timed out waiting for ETag change at {path}: {last}")
        time.sleep(0.05)


def stop_server(proc):
    if proc.poll() is None:
        proc.terminate()
    try:
        return proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()
        raise ProbeError("server did not stop within 5 seconds of SIGTERM") from None


def stop_server_quiet(proc):
    try:
        stop_server(proc)
    except Exception:
        pass


def hdr(name, value):
    return ((name, value),)


def multi_hdr(name, *values):
    return tuple((name, value) for value in values)


def surface_cases(tag):
    return [
        ("If-Match current tag", hdr("If-Match", tag), 200),
        ("If-Match weak current tag", hdr("If-Match", "W/" + tag), 412),
        ("If-Match malformed tag suffix", hdr("If-Match", tag + "garbage"), 412),
        ("If-Match malformed wildcard suffix", hdr("If-Match", "*garbage"), 412),
        ("If-None-Match current tag", hdr("If-None-Match", tag), 304),
        ("If-None-Match weak current tag", hdr("If-None-Match", "W/" + tag), 304),
        ("If-None-Match malformed tag suffix", hdr("If-None-Match", tag + "garbage"), 200),
        ("If-None-Match malformed wildcard suffix", hdr("If-None-Match", "*garbage"), 200),
        ("If-None-Match mixed wildcard list", hdr("If-None-Match", "*, " + tag), 200),
    ]


def detailed_cases(tag):
    return [
        ("If-Match current tag", hdr("If-Match", tag), 200),
        ("If-Match wildcard", hdr("If-Match", "*"), 200),
        ("If-Match wildcard with OWS", hdr("If-Match", "  *  "), 200),
        ("If-Match quoted comma before tag", hdr("If-Match", '"a,b", ' + tag), 200),
        ("If-Match empty list elements", hdr("If-Match", ', , "other", ' + tag + " ,"), 200),
        ("If-Match multiple header lines", multi_hdr("If-Match", '"other"', tag), 200),
        ("If-Match weak current tag", hdr("If-Match", "W/" + tag), 412),
        ("If-Match stale tag", hdr("If-Match", '"stale"'), 412),
        ("If-Match malformed wildcard suffix", hdr("If-Match", "*garbage"), 412),
        ("If-Match malformed tag suffix", hdr("If-Match", tag + "garbage"), 412),
        ("If-Match malformed adjacent tags", hdr("If-Match", tag + tag), 412),
        ("If-Match malformed mixed wildcard", hdr("If-Match", "*, " + tag), 412),
        ("If-Match malformed lowercase weak prefix", hdr("If-Match", "w/" + tag), 412),
        (
            "If-Match multiple header lines with malformed line",
            multi_hdr("If-Match", tag, "garbage"),
            412,
        ),
        (
            "stale If-Match precedes matching If-None-Match",
            (("If-Match", '"stale"'), ("If-None-Match", tag)),
            412,
        ),
        (
            "wildcard If-Match precedes matching If-None-Match",
            (("If-Match", "*"), ("If-None-Match", tag)),
            304,
        ),
        (
            "current If-Match precedes matching If-None-Match",
            (("If-Match", tag), ("If-None-Match", tag)),
            304,
        ),
        ("If-None-Match current tag", hdr("If-None-Match", tag), 304),
        ("If-None-Match weak current tag", hdr("If-None-Match", "W/" + tag), 304),
        ("If-None-Match list with quoted comma", hdr("If-None-Match", '"a,b", ' + tag), 304),
        ("If-None-Match list with weak current tag", hdr("If-None-Match", '"other", W/' + tag), 304),
        ("If-None-Match empty list elements", hdr("If-None-Match", ', , "other", ' + tag + " ,"), 304),
        (
            "If-None-Match multiple header lines",
            multi_hdr("If-None-Match", '"other"', "W/" + tag),
            304,
        ),
        ("If-None-Match wildcard", hdr("If-None-Match", "*"), 304),
        ("If-None-Match wildcard with OWS", hdr("If-None-Match", "  *  "), 304),
        ("If-None-Match stale tag", hdr("If-None-Match", '"stale"'), 200),
        ("If-None-Match malformed wildcard suffix", hdr("If-None-Match", "*garbage"), 200),
        ("If-None-Match malformed tag suffix", hdr("If-None-Match", tag + "garbage"), 200),
        ("If-None-Match malformed adjacent tags", hdr("If-None-Match", tag + tag), 200),
        ("If-None-Match malformed mixed wildcard", hdr("If-None-Match", "*, " + tag), 200),
        ("If-None-Match malformed lowercase weak prefix", hdr("If-None-Match", "w/" + tag), 200),
        (
            "If-None-Match multiple header lines with malformed line",
            multi_hdr("If-None-Match", '"other"', "garbage"),
            200,
        ),
    ]


def mutation_cases(old_tag, new_tag):
    return [
        ("old tag If-Match after rescan", hdr("If-Match", old_tag), 412),
        ("new tag If-Match after rescan", hdr("If-Match", new_tag), 200),
        ("weak new tag If-Match after rescan", hdr("If-Match", "W/" + new_tag), 412),
        ("old tag If-None-Match after rescan", hdr("If-None-Match", old_tag), 200),
        ("new tag If-None-Match after rescan", hdr("If-None-Match", new_tag), 304),
    ]


def run_probe(binary, tmp):
    library = tmp / "library"
    cache = tmp / "cache"
    library.mkdir()
    write_epub(
        library / "probe.epub",
        title=TITLE,
        creator=AUTHOR,
        identifier="urn:isbn:9780000000101",
        subject=SUBJECT,
    )

    stdout_path = tmp / "server.stdout"
    stderr_path = tmp / "server.stderr"
    server_env = os.environ.copy()
    server_env["HOME"] = str(tmp / "home")
    server_env["XDG_CONFIG_HOME"] = str(tmp / "xdg-config")
    server_env["XDG_CACHE_HOME"] = str(tmp / "xdg-cache")
    stdout_file = stdout_path.open("wb")
    stderr_file = stderr_path.open("wb")
    proc = None
    try:
        proc = subprocess.Popen(
            [
                str(binary),
                "-config",
                "",
                "-listen",
                "127.0.0.1:0",
                "-cache-dir",
                str(cache),
                "-rescan-interval",
                RESCAN_INTERVAL,
                str(library),
            ],
            cwd=tmp,
            env=server_env,
            stdout=stdout_file,
            stderr=stderr_file,
        )
    finally:
        stdout_file.close()
        stderr_file.close()

    try:
        try:
            base = wait_for_base(stdout_path, proc, STARTUP_TIMEOUT)
            probe = Probe(base)
            initial = wait_for_text(probe, "/opds/books", TITLE, STARTUP_TIMEOUT)
            assert_strong_etag("/opds/books", initial.etag)
            old_tag = initial.etag

            surfaces = [
                "/opds",
                "/opds/books",
                "/opds/authors",
                "/opds/subjects",
                "/opds/recent",
                "/opds/search.xml",
                "/opds/search?q=Probe",
            ]
            expected_text = {
                "/opds/books": TITLE,
                "/opds/authors": AUTHOR,
                "/opds/subjects": SUBJECT,
                "/opds/recent": TITLE,
                "/opds/search.xml": "Search the Colophon library",
                "/opds/search?q=Probe": TITLE,
            }
            for endpoint in surfaces:
                first = probe.get(endpoint)
                check(first.status == 200, f"GET {endpoint}: status={first.status}, want 200")
                assert_strong_etag(f"GET {endpoint}", first.etag)
                check(bool(first.body), f"GET {endpoint}: empty body")
                want_text = expected_text.get(endpoint)
                if want_text:
                    check(
                        want_text.encode() in first.body,
                        f"GET {endpoint}: body does not contain {want_text!r}",
                    )
                repeat = probe.get(endpoint)
                check(
                    repeat.status == 200
                    and repeat.etag == first.etag
                    and repeat.body == first.body,
                    f"repeat GET {endpoint} changed: status={repeat.status}, "
                    f"ETag={repeat.etag!r} (first {first.etag!r}), "
                    f"equal body={repeat.body == first.body}",
                )
                if endpoint == "/opds/books":
                    check(
                        first.etag == old_tag and first.body == initial.body,
                        "initial /opds/books baseline changed before mutation",
                    )
                for name, headers, want in surface_cases(first.etag):
                    probe.expect(endpoint, first.etag, name, headers, want, first.body)

            for name, headers, want in detailed_cases(old_tag):
                probe.expect("/opds/books", old_tag, name, headers, want, initial.body)

            write_epub(
                library / "second.epub",
                title=SECOND_TITLE,
                creator=SECOND_AUTHOR,
                identifier="urn:isbn:9780000000102",
                subject=SUBJECT,
            )
            updated = wait_for_etag_change(
                probe, "/opds/books", old_tag, SECOND_TITLE, RESCAN_TIMEOUT
            )
            assert_strong_etag("updated /opds/books", updated.etag)
            check(updated.etag != old_tag, "updated /opds/books ETag did not change")
            check(
                TITLE.encode() in updated.body,
                "updated /opds/books lost the original book",
            )
            new_tag = updated.etag
            for name, headers, want in mutation_cases(old_tag, new_tag):
                probe.expect("/opds/books", new_tag, name, headers, want, updated.body)

            exit_code = stop_server(proc)
            check(exit_code == 0, f"server exit code {exit_code}, want 0")
            stderr_text = read_log(stderr_path)
            check(not stderr_text.strip(), f"unexpected server stderr:\n{stderr_text}")

            print(f"base URL: {base}")
            print(f"catalog surfaces checked: {len(surfaces)} ({', '.join(surfaces)})")
            print(f"initial /opds/books ETag: {old_tag} (strong)")
            print(f"updated /opds/books ETag: {new_tag} (strong, changed after adding a book)")
            print(f"precondition requests checked: {probe.precondition_checks}")
            print("server shutdown: clean (exit 0, empty stderr)")
            print("LIVE PROBE PASSED")
        except ProbeError as exc:
            stop_server_quiet(proc)
            stdout_text = read_log(stdout_path)
            stderr_text = read_log(stderr_path)
            raise ProbeError(
                f"{exc}\n--- server stdout ---\n{stdout_text}\n--- server stderr ---\n{stderr_text}"
            ) from None
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "binary",
        nargs="?",
        type=Path,
        help="existing colophon binary to probe (default: build the current checkout)",
    )
    args = parser.parse_args()
    repo_root = Path(__file__).resolve().parent.parent
    try:
        with tempfile.TemporaryDirectory(prefix="colophon-live-probe-") as tmp_name:
            tmp = Path(tmp_name)
            if args.binary is None:
                binary = build_binary(repo_root, tmp / "colophon")
            else:
                binary = args.binary.resolve()
                if not binary.is_file():
                    raise ProbeError(f"binary not found: {binary}")
                if not os.access(binary, os.X_OK):
                    raise ProbeError(f"binary is not executable: {binary}")
            run_probe(binary, tmp)
    except (ProbeError, OSError, subprocess.SubprocessError) as exc:
        print(f"live probe failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
