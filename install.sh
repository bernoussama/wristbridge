#!/bin/sh
# Builds ./wristbridge. Without a recent enough Go, it downloads one into .go/
# in this folder, so nothing on the system changes and sudo isn't needed.
set -eu
cd "$(dirname "$0")"

need=$(sed -n 's/^go 1\.\([0-9]*\).*/\1/p' go.mod)

# recent reports whether a go command is new enough. Go 1.21 and later may
# fetch the version go.mod asks for by itself.
recent() {
	minor=$("$1" env GOVERSION 2>/dev/null | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
	[ -n "$minor" ] && [ "$minor" -ge "$need" ]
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
"$go" build -o wristbridge .

browser=
for name in google-chrome google-chrome-stable chromium chromium-browser; do
	command -v "$name" >/dev/null && browser=$name
done
[ -d "/Applications/Google Chrome.app" ] || [ -d /Applications/Chromium.app ] && browser=app
[ -n "$browser" ] || echo "No Chrome or Chromium found. Install one before you sign in."

echo "Built. Next:
  ./wristbridge setup
  ./wristbridge serve"
