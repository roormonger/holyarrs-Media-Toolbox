# Media Transcoder

Re-encodes video and tidies audio and subtitle tracks, for new downloads before HolyArrs imports them, or by hand. Uses jellyfin-ffmpeg, carried inside the program. The probe, plan, encode and check code comes from [Balun](https://github.com/roormonger/balun).

## Needs

- HolyArrs with both patches. No system libraries are needed in the image: the plugin carries glibc.
- For NVIDIA encoders: the NVIDIA runtime and `HOLYARRS_PLUGIN_GPU=true`.

## Build

    sh build.sh

The first build downloads ffmpeg and checks its hash. glibc is copied from the build machine by `gather-libs.sh`; on Windows run that in WSL first. The result is in `dist/transcode/`.

Before publishing it: take glibc from a pinned source rather than the build machine, and include its licence notices.

## Install

1. Copy `holyarrs-plugin.json` and `plugin` from `dist/transcode/` into `<config>/plugins/_dev/transcode/`.
2. In HolyArrs, open Plugins, find Media Transcoder and choose Install from folder.
3. Give it the folders, as paths inside the HolyArrs container, and approve it:
   - **downloads**: the folder HolyArrs imports from. Working files go in a `.transcode` folder inside it.
   - **folder 1** to **folder 7**: optional. Media and output folders for manual jobs. Press Add folder to see them.
4. To have it in the sidebar, switch on **In the sidebar** in the plugin's details.
5. Open **Media Transcoder**, go to **Profiles** and check the Default profile.
6. On **Jobs**, add an auto job. New downloads are only worked on if one matches.

After a new build, copy the two files again and reload the plugin.

The test plugin (Transcode Test) is no longer needed. Its source is in `capability-test/`.

## Try it

1. Open **Media Transcoder**, go to **Jobs**, choose **Run a file now**, pick a film and choose **Save to a folder**. Play the result.
2. Then try **Replace the original** on a file you can lose.
3. When you are happy, add an auto job on **Jobs**.

## What it does

- HolyArrs says which files it would import. Only those are worked on, so the rest of a season pack is left alone. If it would not import every wanted part, nothing is done.
- A new download is checked with ffprobe. If no file needs a change, the original is imported as usual.
- Otherwise the import waits. Videos that need work are re-made, the other listed files are copied, and HolyArrs imports the result. If it would not accept the result, it imports the originals. The download is not touched.
- The new files are removed from `.transcode` once HolyArrs has moved them, or about ten minutes after it is finished with the download without taking them.
- If it fails, the original is imported, or held for review if you choose.
- Encoding choices live in profiles, on the Profiles tab. Each job names one. Each has its own working folder. Video already in the chosen codec is copied.
- **Dashboard** shows recent transcodes, totals, running and finished jobs.
- **Jobs** holds saved jobs. An auto job picks new downloads by movie or show and by Library folder; the first one that matches wins. An auto job can instead look in a folder once in each hour you tick. A manual job works on a folder or Library folder when you press Run now, and leaves alone what it has done.
- A job can be held to hours of the day. A download waiting for them is imported when it is done, or as the original after 48 hours.
- A profile has the choices of Balun's profile page, except embedding the subtitle files beside a video: those are copied along as they are.
- The plugin settings page holds what applies to the whole plugin: what to do when a download cannot be processed, files at once, job history and logging. Files at once can also be changed on the Dashboard.
- The plugin reads titles, downloads, Library folders and artwork from HolyArrs, to match jobs and to draw the Dashboard.
- A plugin page may not send a form, so the profile editor passes its values to the plugin in the address of the next page. This relies on HolyArrs letting a page navigate itself.

## Limits

- The stereo track setting is on by default, so most surround-only files are processed even when their video is fine.
- Music, archives (rar) and imports of 100 or more files are left as they are.
- Dolby Vision files are left alone.
- Replacing a file keeps its name, so a name may still say x264 after the video became H.265. Refresh the title in HolyArrs if it shows old details. A replaced file that is hardlinked to a download saves no space until the download is removed.
- HolyArrs stops waiting after 48 hours and imports the original.

## Tests

    go test ./...

They make short clips with the machine's ffmpeg.

## License

AGPL-3.0; see `LICENSE`. The fonts in `fonts/` have their own license there. The ffmpeg and glibc that a build carries keep their own licenses.
