# Transcode Test

A developer-mode plugin that checks what a transcoding plugin needs from HolyArrs: the graphics card, ffmpeg (jellyfin-ffmpeg, carried inside the program) and several encodes at once.

## Build

    sh build.sh

The first build downloads ffmpeg and checks its hash. The result is in `dist/transcode-test/`.

## Try it

1. Copy `holyarrs-plugin.json` and `plugin` from `dist/transcode-test/` into `<config>/plugins/_dev/transcode-test/` on your server.
2. In HolyArrs, open Plugins, find Transcode Test, choose Install from folder and approve it.
3. Open Transcode tests and press each button from left to right.

After a new build, copy the two files again and reload the plugin.

The hardware buttons need the `gpu` image and the NVIDIA runtime.
