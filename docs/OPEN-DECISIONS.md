# Open decisions

Choices that were made without asking, because the owner was away when the build started (2026-12-25). Each row says what was chosen and what to confirm.

| Date | Area | Choice | Why | To confirm |
|------|------|--------|-----|------------|
| 2026-12-25 | Server | HTTP port `8765` (`PHOTOPACK_PORT` in `photopack.conf`) | An unused port next to the DSM defaults | The port number |
| 2026-12-25 | Package | Package user and group `PhotoPack` with `run-as: package` | DSM 7 does not let third-party packages run as root | That it works on DSM 7.4 (see `NAS-TEST-PLAN.md`) |
| 2026-12-25 | Package | Placeholder icon: a Mailpack blue square with a cream circle | Only the four Mailpack colours may be used, and no icon design exists | The real icon |
| 2026-12-25 | Build | Go 1.26, no CGO, SQLite later through the pure Go driver `modernc.org/sqlite` | One static binary for `x86_64` and no C toolchain on the build machine | Nothing |
| 2026-12-25 | Mobile | Application id and bundle id `io.github.vandmollevej.photopack` | Neutral and not tied to any private namespace. Hard to change after a store release | The final id before any store release |
| 2026-12-25 | Mobile | Android `minSdk` 26 and iOS 17.0 as the lowest versions | Versions that are known to work together with the chosen Kotlin and Compose versions | The lowest versions to support |
| 2026-12-25 | Mobile | Footer sizes, shapes and spacing are simple placeholders (see `DESIGN.md`) | The owner has not given any sizes | The real design, including the "micro deviation" from the original that was mentioned |
| 2026-12-25 | Mobile | Texts live in `composeResources` (English by default); the third footer button is called "Delte" exactly as written by the owner | The owner named the three footer buttons "Photos", "Albums" and "Delte" | Whether the labels should be translated |
| 2026-12-25 | Mobile | The timeline takes the time zone as a number of minutes ahead of UTC (default 0) | The platforms have not been wired in yet, and no date library is needed | Wire in the phone's own time zone before showing real dates |
| 2026-12-25 | Server | The DSM permission provider is not written yet; only the interface, the test fake and the permission matrix test exist | It needs a real DSM 7.4 to verify (see `NAS-TEST-PLAN.md`) | How permissions are read from DSM |
| 2026-12-25 | Mobile | The iPhone app is built for arm64 only (device and Apple silicon simulator), not for the Intel simulator | The Kotlin framework is built for `iosArm64` and `iosSimulatorArm64`; the first Xcode build in CI failed on the Intel slice | Whether an Intel simulator slice is needed |
| 2026-12-25 | Server | EXIF dates are clock time without a time zone and are read as UTC. HEIC dates are not read yet (the file time is used) | The files carry no time zone, and HEIC needs a container parser | Whether to read the time zone offset tags and a HEIC parser |
| 2026-12-25 | Server | `/api/v1/folders` and `/api/v1/photos` answer 503 until a DSM authenticator exists | The API must never run open; the DSM login needs a real DSM | How users log in (see `NAS-TEST-PLAN.md`) |
| 2026-12-25 | Server | A folder or photo the user may not read answers 404, exactly like one that does not exist | Requirement R31: a private folder must never be visible to others | Nothing |
| 2026-12-25 | Server | Thumbnails exist only for JPEG, PNG, GIF, WebP and TIFF. HEIC (the iPhone default), RAW and video answer 415 | HEIC needs a decoder (the plan is libheif compiled to WebAssembly) and video needs ffmpeg | Whether the bigger packages are acceptable (see `STATUS.md`) |
| 2026-12-25 | Server | Thumbnail sizes are 200, 400 and 1000 px on the longest side, JPEG quality 82, kept on disk in `thumbs/` and never made bigger than the picture. At most two pictures are decoded at once | A first guess that keeps memory use low on a NAS. The speed on the real NAS has not been measured | The sizes, the quality, and the speed on the NAS |
| 2026-12-25 | Server | Pictures larger than 120 million pixels are refused (422) | A guard against using all memory | The limit |
| 2026-12-25 | Server | Files are sent with a content type chosen from the file name, never guessed, plus `X-Content-Type-Options: nosniff` | A file renamed to look like a picture can then never be shown as a web page | Nothing |
| 2026-12-25 | Release | TestFlight is a manual workflow (`ios-testflight.yml`), started on the owner's command, never automatically. It is untested | The Apple app and the four secrets do not exist yet | Create the app in App Store Connect and add the secrets (see `TESTFLIGHT.md`) |
| 2026-12-25 | Release | The 1024 px app icon is a placeholder: blue square, cream circle, no transparency | No icon design exists | The real icon |
