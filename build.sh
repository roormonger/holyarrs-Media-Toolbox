#!/bin/sh
# Builds dist/transcode/: the two files HolyArrs' developer folder takes.
set -eu
cd "$(dirname "$0")"

name=jellyfin-ffmpeg_8.1.3-2_portable_linux64-gpl.tar.xz
url=https://github.com/jellyfin/jellyfin-ffmpeg/releases/download/v8.1.3-2/$name
sum=1df84d04c4322902dba81c290508cdf3d89524d210b9fe03154bea6c4e3bfbb6

if [ ! -f ffmpeg.gz ] || [ ! -f ffprobe.gz ]; then
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	curl -fsSL -o "$tmp/$name" "$url"
	echo "$sum  $tmp/$name" | sha256sum -c -
	tar -xf "$tmp/$name" -C "$tmp" ffmpeg ffprobe
	gzip -9 -c "$tmp/ffmpeg" > ffmpeg.gz
	gzip -9 -c "$tmp/ffprobe" > ffprobe.gz
fi

# glibc comes from the build machine's own system; see gather-libs.sh.
if [ ! -f ld.so ] || [ ! -f libs.tar.gz ]; then
	sh gather-libs.sh
fi

out=dist/transcode
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/plugin" .
# The developer folder takes only the two files, so the logo goes in the manifest.
icon=$(base64 <icon.png | tr -d '\n')
sed "s|\"icon_file\": \"icon.png\"|\"icon\": \"data:image/png;base64,$icon\"|" holyarrs-plugin.json >"$out/holyarrs-plugin.json"
ls -l "$out"
