# Status

What exists, what is checked, and what is next. Updated 2026-12-26. Nothing has been installed on a real NAS or run on a real phone yet.

## Server (`server/`, `spk/`)

| Milestone | State |
|-----------|-------|
| Skeleton, `.spk` build and CI | Done. CI builds `PhotoPack-<version>.spk` on every change |
| API contract `docs/api/openapi.yaml` | Done as a draft, validated |
| Safe file opening (`pathsafe`) | Done, with symlink and `..` tests |
| Access rules (`access`) | Done: the four rights, test fake and a permission matrix for a private folder |
| Photo and Live Photo grouping (`media`) | Done |
| Index in SQLite (`store`) and folder scanner with EXIF dates (`indexer`) | Done, with tests |
| Folder and photo listing (`/api/v1/folders`, `/api/v1/photos`) with permission filtering | Done and tested against the private folder case, also with the DSM login and rights code below |
| EXIF reader (`exif`: date and orientation) and thumbnails (`thumb`: upright, square or original shape, JPEG, PNG, GIF, WebP, TIFF) | Done, with tests |
| `GET /api/v1/photos/{id}/thumbnail`, `/original` (with ranges) and `/live`, checked against the same rights, with kept thumbnails | Done and tested, including a guest asking for the private folder |
| HEIC and video thumbnails | Not started (need a HEIC decoder and ffmpeg) |
| Attach a folder through the API (administrators only), choose a folder, and read the folders in the background (when attached, on request and every 15 minutes, with unchanged files skipped) | Done, with tests, including that an administrator sees no photos without a grant from DSM |
| Upload | Next |
| DSM login check (`authenticate.cgi` with the session of the app), `/api/v1/me`, and the rights from DSM (File Station asked with the user's own session), failing closed | Done and tested against made-up answers from DSM, including the private folder, a DSM that is down and an administrator without a grant. Not tried on a real DSM 7.4, see `NAS-TEST-PLAN.md` |
| HTTPS through DSM's own web server (`/photopack/` handed to the server, which now listens only on the NAS itself, and which only the home network may reach) | The nginx file, with the limit to private addresses, is tested with a real nginx in CI. Not tried on a real DSM, see `NAS-TEST-PLAN.md` |
| Recycle bin, sharing, Public folder | Not started |

## Mobile app (`app/`)

| Milestone | State |
|-----------|-------|
| Gradle project, Android app, XcodeGen project, CI for both | Done. CI builds the Android debug app, the iPhone simulator app and an unsigned iPhone archive, and checks the archive (iPhone only, texts included, icon, the 120 Hz key, export compliance). Never run on a phone, see `DEVICE-TEST-PLAN.md` |
| Shell: three footer buttons, camera button, burger button and menu window | Done as placeholders, see `DESIGN.md` |
| Theme with the four Mailpack colours | Done, with a test |
| View modes, selection and timeline logic | Done, with tests, used by the photo overview |
| Photo overview with the four views and marking | Done, compiles in CI, not run on a phone. It shows the photos and thumbnails from the server |
| Full screen view, footer editing, setup guide | Next |
| TestFlight workflow (manual) | First upload done on 2026-12-25 (0.1.0, build 2), processed and ready in App Store Connect. Archives without signing, signs ad hoc, and gets its real signature when the archive is exported (no registered iPhone needed). It checks Xcode, the secrets and the app record first, and a second job waits until Apple has processed the build. CI builds and checks the same archive on pull requests. See `TESTFLIGHT.md` |
| Login with a QuickConnect ID or an address, a DSM user name and password, and the code of two-step verification | Built and tested against fakes (made-up DSM and QuickConnect answers). Not tried against a real DSM or on a phone |
| The PhotoPack API in the app: reads who is logged in, the folders and the photos (in pages, shown as they arrive) and the thumbnails (a few at a time, kept up to a size limit), says plainly when the server cannot be reached, and logs in again by itself when DSM has ended the login | Built and tested against fakes (made-up server answers). Not tried against a real server or on a phone |
| Sync, removal from the phone, upload | Not started |

## Not started

Face recognition, bulk renaming with log and rollback, geotag tools, widgets. The full list of requirements is kept by the owner; the decisions made without asking are in `OPEN-DECISIONS.md`.
