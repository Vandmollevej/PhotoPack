# TestFlight

The workflow `.github/workflows/ios-testflight.yml` builds a signed iPhone app and uploads it to TestFlight.
It never runs by itself. It runs only when someone starts it on purpose, from `main`:

```sh
gh workflow run ios-testflight.yml --ref main
```

(or GitHub -> Actions -> ios-testflight -> Run workflow). It has not been run yet, because the Apple side below does not exist yet.

## What the workflow checks before the long build

The checks come first, so a mistake shows up after a minute and not after twenty.

1. It runs from `main`. Everything that should be in the build must be merged into `main` first, and no open pull request should hold wanted changes.
2. Xcode: it picks the newest stable Xcode on the runner and stops if it is older than 26, because Apple requires the iOS 26 SDK for uploads (`scripts/ci/select-xcode.sh`).
3. The four secrets (`scripts/ci/asc-credentials.sh`): the Team ID and the Key ID must have 10 letters and digits, the Issuer ID must be a UUID, and the key must be an EC P-256 private key. A `.p8` that was pasted from Windows or a chat is repaired first (Windows line breaks, `\n` written out, everything on one line, no BEGIN and END lines, or the whole file as base64) and then checked with OpenSSL. The message says which secret is wrong and why. It never prints a secret.
4. The app record (`scripts/ci/asc_check_app.py`): it asks App Store Connect whether an app with the bundle id exists. If App Store Connect says there is none, the run stops with the steps to create it. If the check itself fails for any other reason (the key is rejected, no network), it only warns and the build goes on, because the signing step does its own login and a mistake in this check must never block a release.

After the build, `scripts/ci/check-archive.sh` looks inside the archive for the things App Store Connect refuses an upload for (bundle id, version and build number, icon, the export-compliance key, iPhone only, arm64, the Compose resources that hold every text of the app, and the key that Compose Multiplatform needs on an iPhone with a 120 Hz screen).

The same archive is built on every change to `app/` by the `mobile` workflow, only without signing, so a mistake shows up there first.

## One-time setup (needs the owner's Apple and GitHub accounts)

1. Decide the final bundle id. `io.github.vandmollevej.photopack` (in `app/iosApp/project.yml`) is a placeholder, and it cannot be changed after the first upload.
2. developer.apple.com -> Certificates, Identifiers & Profiles -> Identifiers -> +: register an App ID with that bundle id.
3. App Store Connect -> Apps -> +: New App. Platform iOS, the name PhotoPack (it may already be taken), the same bundle id, and a SKU such as `photopack`.
4. App Store Connect -> Users and Access -> Integrations -> App Store Connect API: create a key with the role Admin or App Manager. Note the Key ID and the Issuer ID, and download the `.p8` file. It can only be downloaded once.
5. GitHub -> this repository -> Settings -> Secrets and variables -> Actions: add the four secrets `APPLE_TEAM_ID`, `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_KEY_P8` (the whole text of the `.p8` file).
6. To use the build, add yourself as a tester: App Store Connect -> the app -> TestFlight -> Internal Testing.

## Releasing on command

Start the workflow as shown at the top. The build number is the run number of the workflow, so it always goes up. Apple then processes the build for a few minutes, and after that it shows up under TestFlight in App Store Connect.

## If a run fails

| What you see | What to do |
|--------------|------------|
| `The job was not acquired by Runner of type hosted` and the run is cancelled after about 15 minutes | GitHub had no free macOS runner. Start the run again. |
| `The repository secret ... is missing or empty` | Add the secret (step 5 above). |
| `APPLE_TEAM_ID`, `ASC_KEY_ID` or `ASC_ISSUER_ID` must be ... | The message says what the value should look like. The Team ID is at developer.apple.com -> Account -> Membership details. The Key ID and the Issuer ID are on the App Store Connect API page. |
| `OpenSSL cannot read ASC_KEY_P8`, `too short`, `not an EC P-256 key` | Paste the whole `.p8` file again, or create a new key. |
| `No app with the bundle ID ... exists in App Store Connect yet` | Create the app (steps 2 and 3 above), then start the run again. |
| `The newest Xcode on this runner is ...` | The runner image has no Xcode 26 yet. Wait for a newer image. |
| Signing errors in the archive step (for example `No profiles for ... were found`, or `Communication with Apple failed`) | Check that the key has the role Admin or App Manager, that the Team ID is the team that owns the bundle id, and that the bundle id is registered. |
| An error code like `ITMS-90...` at the end of the export step | Read the message from Apple. The usual causes are a bundle id, version or build number that App Store Connect does not accept, or a problem with the icon. |
| An e-mail from Apple about `ITMS-91053: Missing API declaration` after an upload | The app needs a privacy manifest (`PrivacyInfo.xcprivacy`) with the reasons Apple lists in the e-mail. It is not in the app yet, see `OPEN-DECISIONS.md`. |

Features that read the camera, the photo library or the location need usage descriptions in the app (`NSCameraUsageDescription`, `NSPhotoLibraryUsageDescription`, ...). Add them when those features are built, or the upload is refused.

The app icon is a placeholder drawn in the four colours (see `DESIGN.md`). Android has no release workflow yet: the CI artifact `photopack-android-debug` is a debug app.
