# Installing Colophon

Use a trusted build for Linux x86-64 (amd64), Linux ARM64, Intel Mac (darwin-amd64) or Apple silicon (darwin-arm64). Verify the downloaded archive against the matching line in SHA256SUMS before extracting. For example, with the archive and manifest in one directory, substitute the actual version for vX.Y.Z.

```sh
archive=colophon-vX.Y.Z-linux-amd64.tar.gz
awk -v file="$archive" '$2 == file' SHA256SUMS | shasum -a 256 -c - &&
  tar -xzf "$archive"
```

Checksums detect damaged files. Obtain the manifest from a trusted source. These builds are unsigned. Keep THIRD-PARTY.txt with the distribution. The dependency notices cover their respective components only. Colophon is distributed under the included MIT license.

Enter the extracted directory and run `./colophon -version`, then `./colophon -cache-dir "$HOME/.cache/colophon" "$HOME/Books"`. Only the executable is required at runtime. Use an unprivileged account with read access to books and a private writable cache outside the library. Visit http://127.0.0.1:8766/opds and http://127.0.0.1:8766/ locally. Ctrl-C or SIGTERM stops the server. Keep the default loopback binding on untrusted networks. Without `-config`, Colophon reads `colophon/colophon.json` from the account's user config directory (`~/.config` or `$XDG_CONFIG_HOME`) when that file exists.

## Optional startup services

Install the executable at /usr/local/bin/colophon with mode 0755 and edit the example paths first.

* On Linux, create an unprivileged colophon account with read and traversal access to /srv/books. Copy colophon.service to /etc/systemd/system/, run `sudo systemctl daemon-reload` and `sudo systemctl enable --now colophon`. Check `journalctl -u colophon`. Stop with `sudo systemctl stop colophon`.
* On macOS, replace OWNER with your short username, then copy io.github.travisennis.colophon.plist to ~/Library/LaunchAgents/. Run `launchctl bootstrap gui/$(id -u) "$HOME/Library/LaunchAgents/io.github.travisennis.colophon.plist"` as the logged-in user. To stop, use `launchctl bootout gui/$(id -u)/io.github.travisennis.colophon`. This example uses the default user cache.

## Upgrade, rollback and recovery

1. Verify the new archive and check its version. Stop the service and wait for exit. Save the old executable, configuration and a private copy of the stopped cache base if edition continuity or first-seen times matter.
2. Replace the executable and restart with the same account, root and cache settings. Check the startup scan summary, feed, browser and a known download. Schema or extractor changes can trigger a rebuild.
3. To roll back, stop again, restore the old executable and configuration and point that version at the saved cache copy. Restart and repeat the checks.
4. For a lock or permission error, check running instances and cache ownership first. For persistent cache corruption, ensure the original books are available, stop the service and run `colophon -reset-cache -cache-dir /path/to/cache /path/to/books` as the service account. Omit -cache-dir for the default location. Restart to rebuild. This loses cached images, first-seen times and potentially IDs across edits. Never delete the library.
