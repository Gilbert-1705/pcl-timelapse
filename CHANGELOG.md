# Changelog

What an operator sees change when upgrading this extension, newest release
first. `version:` in `module.yaml` is the newest heading below. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), versions
follow [Semantic Versioning](https://semver.org/).

## 0.4.7 - unreleased

### Fixed
- If no printer matches the setting `printer` (renamed, removed or a typo),
  nothing is recorded and the tab says why. Before, whichever printer started a
  print first was recorded, until the next restart. Once a printer matches, the
  next print is recorded without a restart.
- On a server with more than 200 printers, all of them are looked at for the
  setting `printer`, not only the first 200.

### Security
- Changing the setting `printer` during a recording let the recording go on
  under the new printer. People who may observe only the new one then saw the
  name and the picture of the other printer's print. The recording now ends
  there and is stored under its own printer.

### Upgrading
- Check the setting `printer` if you filled it in: with a value that matches no
  printer, nothing is recorded any more. Entering the ID is the safer choice,
  it stays the same when a printer is renamed.

## 0.4.6 - 2026-12-28

### Fixed
- A tiny `capture_fps` (for example `1e-10`) passed the check and, with a
  snapshot camera (`http://` or `https://`), made the extension crash when a
  print started. `capture_fps` now has to be 0.1 to 10.
- `max_frames_per_layer` had no upper limit, so with a very high value long
  layers were never thinned out and could take a lot of disk space. It now has
  to be 8 to 2000.
- An exact ID in the setting `printer` now comes before a name. Another printer
  named like that ID made the extension follow whichever printer started first.
- If two printers have the name in the setting `printer`, nothing is recorded
  and the tab says why, instead of following whichever printer started first.
  Once the names differ, the next print is recorded without a restart.

### Security
- The log no longer holds credentials that are part of `camera_url` itself
  (`?user=…&password=…`), nor the username of a snapshot camera. An error of a
  snapshot camera names only its host and the cause.
- A recording that was carried on after a restart, on a server with several
  printers and an empty `printer` setting, showed the name of the print to
  everyone who may open the extension. Now only people who may observe that
  printer see it. The same goes for an error message about a print that ended
  while the server was down; for a printer that is not followed it is in the
  log only.

### Upgrading
- Only if you changed `capture_fps` or `max_frames_per_layer`: a value outside
  the new range is refused with a message naming the range, and nothing is
  recorded until it is corrected. The defaults (2 and 240) are not affected.
- If two of your printers have the same name and `printer` holds that name,
  enter the ID of the right one. The log lists both.

## 0.4.5 - 2026-12-24

### Fixed
- Damaged frames from cameras that send H.264 in the baseline profile are
  now recognised reliably. ffmpeg reports damage there with other words
  (for example "Invalid level prefix"), and some of those lines were not
  counted as decoding errors (#14).

### Added
- Once three layers of a print had damaged frames, the log says once where
  that most likely comes from: the camera itself or its connection (for
  example weak Wi-Fi), not the computer running the extension (#14).

### Changed
- Built against Prusa Connect Local v0.1.0-beta.4 with Go 1.27.5 (the SDK
  of beta.4 needs it). The requirement stays v0.1.0-beta.3 or newer.

### Security
- `/status` no longer tells the server's ffmpeg version, or the path in the
  notice about a missing ffmpeg, to people who may not see the printer. They
  still learn whether ffmpeg is missing. While no printer is known yet, the
  version is left out for everyone.

## 0.4.4 - 2026-12-13

First stable release on the marketplace. 0.4.3 was tagged on GitHub but the
marketplace refused it: the new `end_window` description in `module.yaml`
held ": " in an unquoted value, which the marketplace's YAML parser does not
accept. The text is rephrased, and a test now refuses such values. Otherwise
the same as 0.4.3.

## 0.4.3 - 2026-12-12

First stable release: 0.2.2 and 0.4.2 were published on the marketplace's
beta channel only, and Prusa Connect Local lists an extension only once it
has a stable release.

### Changed

- Needs Prusa Connect Local 0.1.0-beta.3 or later; built and tested against
  it (`CORE_COMMIT`, the marketplace builder's `core-ref`).
- A camera password shorter than 4 characters is no longer replaced inside
  ordinary words of ffmpeg's log, which turned "failed" into "fxxxxxiled" and
  so gave the password away. The camera address in the log is still redacted
  whatever the password's length.
- `end_window` says that the camera then often films whoever takes the print
  out, and that everyone who may read the storage sees the frames.
- CI: `github/codeql-action` v4.39.5 for both CodeQL steps; Dependabot
  updates them together.

## 0.4.2 - 2026-12-05

### Added

- The tab and the section are also in Polish and Czech
  (`ui/src/locales/pl.json`, `ui/src/locales/cs.json`). Contributed in #8.

### Changed

- Frames from a damaged camera stream are left out. Over a weak WLAN the
  H.264 stream can arrive damaged; ffmpeg then fills the gaps and the pictures
  show grey blocks and smears until the next keyframe. The extension notes when
  ffmpeg logs a decoding error and does not pick frames from 1 s before to 4 s
  after it, for the video and the photo, as long as the layer has clean frames.
  The log says how many frames of a layer were left out.

## 0.4.1 - 2026-12-04

### Changed

- A cleaner photo of the finished print. The camera sends H.264, and a single
  decoded frame carries its block and noise artefacts. The photo is now the
  per-pixel median of up to 8 frames of the last layer that look like the
  picked, head-free frame, saved at JPEG quality 95. With fewer than 3 such
  frames the picked frame is used as before. The log says which it was. The
  photo is also the cover of the print's folder.

## 0.4.0 - 2026-12-02

### Added

- Setting `mode`: `timelapse` (the default, as before), `photo` or `both`.
  `photo` keeps one photo of the finished print instead of a video, `both`
  keeps both. The photo is the frame picked for the last layer, with the head
  out of the way, at the camera's resolution, stored as `foto.jpg`. Only
  finished prints get a photo. Suggested in issue #6.
- Setting `end_window` (default `0s`, off): for the diagnosis, the camera keeps
  filming this long after a print ends and one frame every 2 seconds is stored
  under `diagnose/ende/`, to see where the head goes after a print.
- The tab shows photo runs with their photo and a download link, and says
  when the camera films after a print.

## 0.3.0 - 2026-11-26

### Changed

- New title "Plug & Play Timelapse", so it is easier to tell apart from other
  timelapse extensions. The extension ID, the settings and the recorded videos
  stay as they are; nothing has to be reinstalled.
- The tab and the section on the printer page are called "Timelapse" and
  follow the language of Prusa Connect: English and German are included,
  other languages show English. Dates, numbers and sizes are written the way
  the chosen language writes them.
- The setting descriptions are English.
- The tab and its picture only show the printer the extension records to
  people who may view that printer (`observe`). Everyone else sees that there
  is nothing to show for them, without the printer's name or print. The
  extension asks the server (`core-access.check`); approve the new capability
  when you update.

### Security

- ffmpeg reads the camera with `-protocol_whitelist rtsp,rtp,tcp,udp,tls`, so
  an answer from the camera cannot make it open a file, an HTTP address or any
  other protocol. ffmpeg still follows an RTSP redirect of the camera itself;
  see `docs/security-notes.md`.
- ffmpeg's messages in the server log no longer show the camera username or
  password in any spelling. Before, a password with special characters such
  as a space or `!` could appear URL-encoded when the camera was unreachable.
- Camera pictures larger than 4096 × 4096 pixels are dropped before they are
  decoded, so a faulty camera cannot push the extension over its memory limit.
- A print is only recorded when its job id is a plain id, because the id names
  a folder in the extension's data folder.

## 0.2.2 - 2026-11-22

First release for the Prusa Plugin Marketplace.

### Added

- The "Zeitraffer" tab shows a notice when ffmpeg is missing or does not run,
  with the reason, before the first print. The check runs again before every
  print, so installing ffmpeg later needs no restart. A print without a usable
  ffmpeg is not recorded, and the server log says why.
- `require.core: ">=0.1.0-beta.1"`: the extension declares the Prusa Connect
  Local versions it runs on.

### Changed

- `camera_url` only accepts the ports the extension declares in `egress`:
  554, 8554 and 322 for RTSP/RTSPS, 80, 8080 and 443 for HTTP/HTTPS, and only
  the schemes `rtsp`, `rtsps`, `http` and `https`. Another port or scheme is
  refused when the settings are saved.
- A snapshot address that redirects to another scheme, host or port is no
  longer followed.
- Title and summary in the extension list are English ("Timelapse"). The tab
  and the setting descriptions stay German.

## 0.2.1 - 2026-11-22

### Fixed

- A timelapse could be stored under the file name of the previous print. The
  name now always comes from the printer's job record.

## 0.2.0 - 2026-11-22

### Added

- Setting `performance: low` for small computers such as a Raspberry Pi:
  decodes only keyframes, at most one frame a second at 1280 pixels, and
  builds the video with one thread at a lower priority.
- Settings `gcode_park` and `park_window` (off by default): with a park
  G-code snippet in the slicer, the frame in which the head stands still is
  used. See `docs/gcode-park.md`.

## 0.1.6 - 2026-11-22

### Fixed

- A print whose start carried no file name was stored as "druck". The name
  is now looked up in the printer's job record (permission
  `core-device.jobs`).
