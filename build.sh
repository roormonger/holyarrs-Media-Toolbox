#!/bin/sh
# Builds dist/media-toolbox/: the two files HolyArrs' developer folder takes.
set -eu
cd "$(dirname "$0")"

# ffmpeg and glibc come in through their own Go module, listed in go.mod.
out=dist/media-toolbox
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/plugin" .
# The developer folder takes only the two files, so the logo goes in the manifest.
icon=$(base64 <icon.png | tr -d '\n')
sed "s|\"icon_file\": \"icon.png\"|\"icon\": \"data:image/png;base64,$icon\"|" holyarrs-plugin.json >"$out/holyarrs-plugin.json"
ls -l "$out"
