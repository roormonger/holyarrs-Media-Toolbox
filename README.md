<div align="center">

<img src="icon.png" width="128" alt="Media Toolbox logo">

# Media Toolbox

**Re-encode video and tidy audio and subtitle tracks, right inside HolyArrs.**

[![Version](https://img.shields.io/github/v/tag/roormonger/holyarrs-Media-Toolbox?label=version&color=d6362c)](https://github.com/roormonger/holyarrs-Media-Toolbox/tags)
![HolyArrs 1.4.17+](https://img.shields.io/badge/HolyArrs-1.4.17%2B-333)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

[Install](#install) · [Features](#what-it-does) · [NVIDIA setup](#use-an-nvidia-card) · [Limits](#limits) · [Issues](https://github.com/roormonger/holyarrs-Media-Toolbox/issues)

</div>

![The Dashboard, showing a finished transcode with its size before and after](docs/images/dashboard.png)

Media Toolbox works on new downloads before HolyArrs imports them, or on files you pick yourself. It carries its own build of FFmpeg, so there is nothing else to install.

## Highlights

- **Before import:** new downloads are converted first, and the download itself is never touched.
- **Profiles:** choose the codec, quality, languages, subtitles and container.
- **Jobs:** run automatically for new downloads, on a folder, or on a single file.
- **Track editor:** fix one title or a whole show from its **More** menu.
- **Safety net:** replaced originals go to a trash you can restore from.
- **Hardware:** runs on the processor or an NVIDIA card.

## Install

1. In HolyArrs, open **Add-ons**, then **Plugins**, find **Media Toolbox** and choose **Install**.
2. Give it the folders, as paths inside the HolyArrs container, and approve it:
   - **downloads**: the folder HolyArrs imports from. Working files go in a `.transcode` folder inside it.
   - **folder 1** to **folder 7**: optional. Media and output folders for manual jobs. Press Add folder to see them.
3. To have it in the sidebar, switch on **In the sidebar** in the plugin's details.
4. Open **Media Toolbox**, go to **Profiles** and check the Default profile.
5. On **Jobs**, add an auto job. New downloads are only worked on if one matches.

### Try it

1. Open **Media Toolbox**, go to **Jobs**, choose **Run a file now**, pick a film and choose **Save to a folder**. Play the result.
2. Then try **Replace the original** on a file you can lose.
3. When you are happy, add an auto job on **Jobs**.

## Needs

- HolyArrs 1.4.17 or newer. No system libraries are needed in the image: the plugin carries glibc.
- A 64-bit Intel/AMD or ARM computer. There is no ffmpeg build for 32-bit ARM.
- For NVIDIA encoders: an NVIDIA card and driver, and the settings in [Use an NVIDIA card](#use-an-nvidia-card).

## Screenshots

### Profiles

![Editing a profile: encoder, quality, preset and HDR choices](docs/images/profile.png)

### A title's More menu

On a movie or show, **More → Media Toolbox** lists its files. Reorder, remove, rename and re-tag
audio and subtitle tracks, and choose whether to transcode. A show is listed by season, and one change
can be applied to many episodes at once, with a preview. The result is checked before it replaces the
file, and the original goes to the trash. Protected files and look-only Library folders are never
changed, and files in the downloads folder are not replaced.

![Changing the tracks of all 32 episodes of a show at once](docs/images/title.png)

## What it does

### New downloads

- HolyArrs says which files it would import. Only those are worked on, so the rest of a season pack is left alone. If it would not import every wanted part, nothing is done.
- A new download is checked with ffprobe. If no file needs a change, the original is imported as usual.
- Otherwise the import waits. Videos that need work are re-made, the other listed files are copied, and HolyArrs imports the result. If it would not accept the result, it imports the originals. The download is not touched.
- The new files are removed from `.transcode` once HolyArrs has moved them, or about ten minutes after it is finished with the download without taking them.
- If it fails, the original is imported, or held for review if you choose.

### Jobs, profiles and the Dashboard

- Encoding choices live in profiles, on the Profiles tab. Each job names one. Each has its own working folder. Video already in the chosen codec is copied.
- **Dashboard** shows recent transcodes, totals, running and finished jobs. Its Hardware card names the processor and the graphics card the plugin can use, or **None**.
- **Jobs** holds saved jobs. An auto job picks new downloads by movie or show and by Library folder; the first one that matches wins. An auto job can instead look in a folder once in each hour you tick. A manual job works on a folder or Library folder when you press Run now, and leaves alone what it has done.
- A job can be held to hours of the day. A download waiting for them is imported when it is done, or as the original after 48 hours.

### Video, audio and subtitles

- **Process video** and **Process audio** can be switched off in a profile. That stream is then copied as it is, so a profile with both off only removes unwanted audio and subtitle tracks and sets which ones play by default.
- Audio and subtitles each have their own languages to keep. A profile can set the default audio language, and whether forced, full or no subtitles are on by default.
- A profile has the choices of Balun's profile page.
- Subtitle files beside a video are copied along as they are. A profile can instead keep only those in its languages, embed the text ones in the video, or keep none. The source files are never deleted.
- The container can be MKV, MP4 or the same as the source, where anything but MKV and MP4 becomes MKV.

### The plugin itself

- **Settings** holds what applies to the whole plugin: what to do when a download cannot be processed, files at once, job history, how long replaced originals are kept, track and chapter names, and logging. Saving takes effect at once, without a restart. Files at once can also be changed on the Dashboard.
- The plugin reads titles, downloads, Library folders and artwork from HolyArrs, to match jobs and to draw the Dashboard.
- A plugin page may not send a form, so the profile editor passes its values to the plugin in the address of the next page. This relies on HolyArrs letting a page navigate itself.

### Blocked imports

The **Blocked imports** tab (also a sidebar page) lists downloads HolyArrs did not import because of
their audio language. For each one you can reorder, remove, rename and re-tag audio and subtitle
tracks, set default and forced, and choose whether to transcode: **No transcode** copies every stream,
a profile re-makes the picture (audio and subtitles stay the ones you chose). The result is checked and
imported into your Library; the download is never changed, and a file it replaces goes to HolyArrs'
Recently deleted. It needs the title's Library folder among the plugin's folders.

### Track and chapter names

Two settings, both "Leave as is" by default:

- **Track names: Tidy up** turns a name in another language, such as
  `Inglés DD+ 5.1`, into `English DD+ 5.1`. A name that is not fully
  understood stays.
- **Chapter names: Tidy up** turns numbered chapters in another language, such
  as `Capítulo 01`, into `Chapter 1`. Real chapter titles stay.

They apply to imports, jobs, Blocked imports and a title's page. The editors
also have a **Tidy names** button, whatever the setting, which turns into
**Undo tidy**. Otherwise chapters are
carried over as they are, unless the profile removes them.

## Use an NVIDIA card

> [!IMPORTANT]
> HolyArrs keeps the graphics card from plugins until you turn it on.

<details>
<summary><b>Setup for Docker and for Linux without Docker</b></summary>

HolyArrs keeps the graphics card from plugins unless you turn it on. You need both of these:

- `HOLYARRS_PLUGIN_GPU=true` set for HolyArrs.
- HolyArrs running as a normal user, not root. In rootless Docker, where the install guide uses `PUID=0`, HolyArrs still counts that as root and withholds the card.

You also approve the graphics card when you approve the plugin. How you set the variable depends on how you run HolyArrs.

#### Docker

The host needs the NVIDIA driver and the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html). Add this to the HolyArrs service in your compose file, keeping what is already there:

```yaml
services:
  holyarrs:
    runtime: nvidia
    environment:
      - PUID=1000
      - PGID=1000
      - NVIDIA_VISIBLE_DEVICES=all
      - NVIDIA_DRIVER_CAPABILITIES=compute,video,utility
      - HOLYARRS_PLUGIN_GPU=true
```

Use the `PUID` and `PGID` that own your media folders. Then recreate the container; a plain restart does not pick up new variables:

    docker compose up -d

With `docker run`, add `--runtime=nvidia` and one `-e` for each variable.

#### Linux without Docker

Only `HOLYARRS_PLUGIN_GPU` is needed. The two `NVIDIA_` variables are read by the container toolkit, so they do nothing here. The NVIDIA driver must be installed from your distribution's packages or in the usual system library folders.

HolyArrs does not read a `.env` file by itself. It reads the variables of the program that starts it.

**As a systemd service** (the Proxmox script makes one called `holyarrs`):

1. Make the file `/etc/holyarrs.env` with this line:

       HOLYARRS_PLUGIN_GPU=true

2. Run `sudo systemctl edit holyarrs`, add these lines and save:

       [Service]
       EnvironmentFile=/etc/holyarrs.env

3. Run `sudo systemctl restart holyarrs`.

This adds a drop-in file, so updating HolyArrs does not remove it. The service must run as a user other than root. The Proxmox script's service already does. In a Proxmox or other LXC container, the card must also be passed into the container.

**Started by hand**, put the variable in front of the command, with your own config path:

    HOLYARRS_PLUGIN_GPU=true ./holyarrs -config /srv/holyarrs/config

#### If the card is not used

Restart HolyArrs and look in its log. When it starts a plugin without the card, it says why: the variable is off, or HolyArrs runs as root.

</details>

## Limits

- The stereo track setting is on by default, so most surround-only files are processed even when their video is fine.
- Music and imports of 100 or more files are left as they are. HolyArrs unpacks RAR releases before the plugin looks at them.
- Dolby Vision files are left alone.
- A file you replace by hand or with a folder job is moved to `.transcode-trash/<date>/` at the top of the folder you gave the plugin, and deleted after 14 days. The Settings tab changes how long, and 0 deletes it at once. The Trash tab lists them by show, with their size and the days they have left. It puts back one file or a whole show, and deletes one or a whole show at once.
- Replacing a file keeps its name, so a name may still say x264 after the video became H.265. Refresh the title in HolyArrs if it shows old details. A replaced file that is hardlinked to a download saves no space until the download is removed.
- HolyArrs stops waiting after 48 hours and imports the original.

## For developers

<details>
<summary><b>Build, install from a folder and test</b></summary>

### Build

sh build.sh

The result is in `dist/media-toolbox/`. ffmpeg and glibc are not kept here: they come from the Go module [holyarrs-ffmpeg-bundle](https://github.com/roormonger/holyarrs-ffmpeg-bundle), at the version `go.mod` names. It holds Debian's library packages, unchanged, and an FFmpeg built by that repository's "Build FFmpeg" workflow from pinned versions, with NVIDIA's 13.0 codec headers so that older cards such as the GTX 10 series can encode. `SOURCES.md` lists where each file comes from and its SHA-256.

### Install from a folder

1. Copy `holyarrs-plugin.json` and `plugin` from `dist/media-toolbox/` into `<config>/plugins/_dev/media-toolbox/`.
2. In HolyArrs, open Plugins, find Media Toolbox and choose Install from folder.

After a new build, copy the two files again and reload the plugin.

### Tests

go test ./...

They make short clips with the machine's ffmpeg.

</details>

## License

AGPL-3.0; see `LICENSE`. The fonts in `fonts/` have their own license there. A build also carries our FFmpeg build (GPL) and glibc and GCC libraries (LGPL, GPL with the runtime exception), which keep their own licenses; the module's `SOURCES.md` links their source code.
