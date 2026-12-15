#!/bin/sh
# Copies glibc's loader and the libraries ffmpeg and the NVIDIA driver need
# from this Linux system, to be carried inside the plugin. On Windows run it
# in WSL.
set -eu
cd "$(dirname "$0")"
[ "$(uname -s)" = Linux ] || { echo "run sh gather-libs.sh in a Linux shell (WSL) first" >&2; exit 1; }
lib=/usr/lib/x86_64-linux-gnu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for f in libc.so.6 libm.so.6 libmvec.so.1 libdl.so.2 libpthread.so.0 librt.so.1 libgcc_s.so.1 libstdc++.so.6; do
	cp -L "$lib/$f" "$tmp/"
done
tar -czf libs.tar.gz -C "$tmp" .
cp -L /lib64/ld-linux-x86-64.so.2 ld.so
