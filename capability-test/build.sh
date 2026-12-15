#!/bin/sh
# Builds dist/transcode-test/: the two files HolyArrs' developer folder takes.
set -eu
cd "$(dirname "$0")"

name=jellyfin-ffmpeg_8.1.3-2_portable_linux64-gpl.tar.xz
url=https://github.com/jellyfin/jellyfin-ffmpeg/releases/download/v8.1.3-2/$name
sum=1df84d04c4322902dba81c290508cdf3d89524d210b9fe03154bea6c4e3bfbb6

if [ ! -f ffmpeg.gz ]; then
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	curl -fsSL -o "$tmp/$name" "$url"
	echo "$sum  $tmp/$name" | sha256sum -c -
	tar -xf "$tmp/$name" -C "$tmp" ffmpeg
	gzip -9 -c "$tmp/ffmpeg" > ffmpeg.gz
fi

[ -f ld.so ] && [ -f libs.tar.gz ] || { sh ../gather-libs.sh && cp ../ld.so ../libs.tar.gz .; }

out=dist/transcode-test
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/plugin" .
cp holyarrs-plugin.json "$out/"
ls -l "$out"
