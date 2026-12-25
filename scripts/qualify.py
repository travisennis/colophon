"""Run an extracted Unix binary against read-only generated books, using loopback only."""
import argparse
import hashlib
import http.client
import os
from pathlib import Path
import resource
import subprocess
import sys
import tempfile
import time
import zipfile


def generate(root, count):
    root.mkdir()
    for i in range(count):
        path = root / f"{i}.epub"
        with zipfile.ZipFile(path, "w") as z:
            z.writestr("mimetype", "application/epub+zip")
            z.writestr("META-INF/container.xml", """<container version="1.0"
                xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
                <rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>""")
            z.writestr("book.opf", f"""<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="id">
              <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
              <dc:identifier id="id">urn:test:{i}</dc:identifier><dc:title>Volume {i:05}</dc:title>
              <dc:creator>Writer {i % 50}</dc:creator><dc:language>en</dc:language></metadata>
              <manifest><item id="p" href="p.xhtml" media-type="application/xhtml+xml"/></manifest>
              <spine><itemref idref="p"/></spine></package>""")
            z.writestr("p.xhtml", '<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Test</title></head><body/></html>')
        path.chmod(0o444)
    root.chmod(0o555)


def digests(root):
    return {p.name: hashlib.sha256(p.read_bytes()).digest() for p in root.iterdir()}


def exercise(binary, root, cache, count, cold):
    log = root.parent / "log"
    with log.open("w") as out:
        start = time.monotonic()
        proc = subprocess.Popen([binary, "-listen", "127.0.0.1:0", "-cache-dir", cache, root],
                                cwd=root.parent, env={"PATH": ""}, stdout=out)
        try:
            while True:
                lines = log.read_text()
                if "scan complete:" in lines:
                    break
                if proc.poll() is not None or time.monotonic() - start > 120:
                    raise RuntimeError(lines[-500:])
                time.sleep(.002)
            startup = (time.monotonic() - start) * 1000
            assert f"{count} books, {count if cold else 0} source opens," in lines, lines[-500:]
            conn = http.client.HTTPConnection(lines.split("http://")[1].split("/")[0], timeout=10)

            def get(path):
                conn.request("GET", path)
                response = conn.getresponse()
                data = response.read()
                assert response.status == 200 and data
                return data

            assert b"Volume" in get("/")
            assert b"feed" in get("/opds")
            times = []
            for _ in range(100):
                start = time.monotonic()
                data = get("/opds/books")
                times.append((time.monotonic() - start) * 1000)
                assert b"Volume 00000" in data
            times.sort()
            conn.close()
        finally:
            proc.terminate()
            try:
                _, status, usage = os.wait4(proc.pid, 0)
                proc.returncode = os.waitstatus_to_exitcode(status)
            except ChildProcessError:
                pass
        assert proc.returncode == 0
        rss = usage.ru_maxrss / (2**20 if sys.platform == "darwin" else 1024)
        size = sum(p.stat().st_size for p in cache.rglob("*") if p.is_file()) / 2**20
        print(count, "cold" if cold else "warm", f"{startup:.1f} ms, {rss:.1f} MiB RSS, "
              f"{size:.2f} MiB cache, p50 {times[49]:.2f} ms, p95 {times[94]:.2f} ms", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--previous", type=Path)
    parser.add_argument("--sizes", nargs="+", type=int, default=[100])
    args = parser.parse_args()
    binary = args.binary.resolve()
    subprocess.run([binary, "-version"], check=True)
    for count in args.sizes:
        with tempfile.TemporaryDirectory() as tmp:
            root, cache = Path(tmp) / "books", Path(tmp) / "cache"
            generate(root, count)
            try:
                before = digests(root)
                exercise((args.previous or binary).resolve(), root, cache, count, True)
                # A warm, unchanged scan must also retire abandoned images.
                thumbs = next(cache.glob("*/catalog.sqlite")).parent / "thumbs"
                thumbs.mkdir(mode=0o700, exist_ok=True)
                orphan = thumbs / ("0" * 64 + "-jpeg-v1-80-400-q50-cover.jpg")
                orphan.write_bytes(b"orphan")
                os.utime(orphan, (1, 1))
                exercise(binary, root, cache, count, False)
                assert not orphan.exists()
                assert "1 files, 6 bytes reclaimed" in (root.parent / "log").read_text()
                assert before == digests(root)
            finally:
                root.chmod(0o755)
