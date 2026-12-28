#!/bin/sh
# Builds ./wristbridge. Without a recent enough Go, it downloads one into .go/
# in this folder, so nothing on the system changes and sudo isn't needed.
set -eu
cd "$(dirname "$0")"

need=$(sed -n 's/^go 1\.\([0-9]*\).*/\1/p' go.mod)
need_patch=$(sed -n 's/^go 1\.[0-9]*\.\([0-9]*\).*/\1/p' go.mod)

# recent reports whether a go command is new enough, minor and patch. A go
# command may fetch the version go.mod asks for by itself, but a
# distribution's Go often may not.
recent() {
	version=$("$1" env GOVERSION 2>/dev/null)
	minor=$(printf '%s\n' "$version" | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
	patch=$(printf '%s\n' "$version" | sed -n 's/^go1\.[0-9]*\.\([0-9]*\).*/\1/p')
	[ -n "$minor" ] || return 1
	if [ "$minor" -eq "$need" ]; then
		[ "${patch:-0}" -ge "${need_patch:-0}" ]
	else
		[ "$minor" -gt "$need" ]
	fi
}

if command -v go >/dev/null && recent go; then
	go=go
elif [ -x .go/bin/go ] && recent .go/bin/go; then
	go=.go/bin/go
else
	case $(uname -s) in
		Linux) os=linux ;;
		Darwin) os=darwin ;;
		*) echo "This script handles Linux and macOS. Install Go from https://go.dev/dl/ and run: go build -o wristbridge ." >&2; exit 1 ;;
	esac
	case $(uname -m) in
		x86_64 | amd64) arch=amd64 ;;
		arm64 | aarch64) arch=arm64 ;;
		*) echo "No download for $(uname -m). Install Go from https://go.dev/dl/ and run this again." >&2; exit 1 ;;
	esac
	version=$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n 1)
	file=$version.$os-$arch.tar.gz
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	echo "Downloading $version into .go/ ..."
	curl -fL --progress-bar -o "$tmp/$file" "https://dl.google.com/go/$file"
	want=$(curl -fsSL "https://dl.google.com/go/$file.sha256")
	if command -v sha256sum >/dev/null; then
		got=$(sha256sum "$tmp/$file")
	else
		got=$(shasum -a 256 "$tmp/$file")
	fi
	if [ "${got%% *}" != "$want" ]; then
		echo "The download is damaged: its checksum doesn't match. Run this again." >&2
		exit 1
	fi
	tar -xzf "$tmp/$file" -C "$tmp"
	rm -rf .go
	mv "$tmp/go" .go
	go=.go/bin/go
fi

echo "Building ..."
# git describe names the build. A tree without a history is a dev build.
"$go" build -ldflags "-X app/update.Running=$(git describe --tags --dirty 2>/dev/null || echo dev)" -o wristbridge .

echo "Built. Start it, then open the setup link it prints:
  ./wristbridge serve"
