#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
commit=$(git rev-parse HEAD)
version=${1:-dev-${commit:0:12}}
if [[ $# -gt 0 ]]; then
  if [[ ! $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] ||
     [[ $(git rev-parse "refs/tags/$version^{commit}") != "$commit" || -n $(git status --porcelain) ]]; then
    echo "Expected a clean checkout at the supplied vX.Y.Z tag" >&2
    exit 1
  fi
elif [[ -n $(git status --porcelain) ]]; then
  version=$version-dirty
fi
mkdir -p dist
stage=$(mktemp -d dist/build.XXXXXXXX)
trap 'rm -rf "$stage"' EXIT
export CGO_ENABLED=0 COPYFILE_DISABLE=1
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  export GOOS=${target%/*} GOARCH=${target#*/}
  name="colophon-$version-$GOOS-$GOARCH"
  dir="$stage/$name"
  mkdir "$dir"
  go build -buildvcs=false -trimpath -ldflags="-s -w -X main.version=$version -X main.commit=$commit" -o "$dir/colophon" .
  cp -R packaging/. "$dir/"
  cp README.md colophon.example.json "$dir/"
  cp LICENSE "$dir/"
  go version -m "$dir/colophon" > "$dir/build.txt"
  # Include only modules linked for this target, including transitive ones.
  go list -buildvcs=false -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u > "$stage/modules"
  {
    echo "Go $(go env GOVERSION)"
    goroot=$(go env GOROOT)
    if [[ -f $goroot/LICENSE ]]; then
      cat "$goroot/LICENSE"
    else
      cat "$goroot/../LICENSE" # Homebrew
    fi
    while read -r module path; do
      test -f "$path/LICENSE"
      for file in "$path"/LICENSE* "$path"/NOTICE*; do
        if [[ -f $file ]]; then
          printf '\n\n%s / %s\n\n' "$module" "${file##*/}"
          cat "$file"
        fi
      done
    done < "$stage/modules"
  } > "$dir/THIRD-PARTY.txt"
  tar -czf "$stage/$name.tar.gz" -C "$stage" "$name"
done
(cd "$stage" && shasum -a 256 *.tar.gz > SHA256SUMS)
mkdir -p "dist/$version"
mv "$stage"/*.tar.gz "$stage/SHA256SUMS" "dist/$version/"
echo "dist/$version"
