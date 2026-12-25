# TestFlight

The workflow `.github/workflows/ios-testflight.yml` builds an iPhone app, signs it for the App Store and uploads it to TestFlight.
It never runs by itself. It runs only when someone starts it on purpose, from `main`:

```sh
gh workflow run ios-testflight.yml --ref main
```

(or GitHub -> Actions -> ios-testflight -> Run workflow).

## How the signing works, and why

The archive is made **without signing**. The app then gets a plain ad hoc signature (`scripts/ci/adhoc-sign.sh`), and the real signing happens when the archive is exported: Xcode fetches the App Store distribution certificate and profile from Apple (or has Apple make them, "cloud signing") with the App Store Connect API key, signs the app with them, and uploads it.

The reason is that an archive signed by Xcode's automatic signing asks Apple for a *development* profile, and that needs at least one registered iPhone in the team. A team without any registered device fails with `Your team has no devices from which to generate a provisioning profile`. The App Store profile needs no device.

The workflow does the following, in this order:

1. It runs from `main`. Everything that should be in the build must be merged into `main` first, and no open pull request should hold wanted changes.
2. Xcode: it picks the newest stable Xcode on the runner and stops if it is older than 26, because Apple requires the iOS 26 SDK for uploads (`scripts/ci/select-xcode.sh`).
3. The four secrets (`scripts/ci/asc-credentials.sh`): the Team ID and the Key ID must have 10 letters and digits, the Issuer ID must be a UUID, and the key must be an EC P-256 private key. A `.p8` that was pasted from Windows or a chat is repaired first (Windows line breaks, `\n` written out, everything on one line, no BEGIN and END lines, or the whole file as base64), rewritten in the form Xcode reads and checked with OpenSSL. The message says which secret is wrong and why. It never prints a secret.
4. The app record (`scripts/ci/asc_check_app.py`): it asks App Store Connect whether an app with the bundle id exists. If App Store Connect says there is none, the run stops with the steps to create it. If the check itself fails for any other reason (the key is rejected, no network), it only warns and the build goes on, because the export does its own login and a mistake in this check must never block a release.
5. The Kotlin framework, the Xcode project, the unsigned archive and the ad hoc signature.
6. `scripts/ci/check-archive.sh` looks inside the archive for the things App Store Connect refuses an upload for, or that would stop the app at start (bundle id, version and build number, icon, the export-compliance key, iPhone only, arm64, the Compose resources that hold every text of the app, and the key that Compose Multiplatform needs on an iPhone with a 120 Hz screen).
7. Export, signing and upload (`scripts/ci/export_options.py` writes the export options).
8. A second job on Linux (`scripts/ci/asc_wait_build.py`) waits until Apple has processed the build, which takes a few minutes and sometimes much longer, and says whether TestFlight can use it. Apple turns a build down by e-mail only, so this is the only place where a rejection shows up in the run. If the question cannot be answered, it only warns: the upload itself has worked by then.

The `mobile` workflow builds the same archive on every pull request to `app/` and signs it ad hoc with the real `codesign`, so a mistake shows up there first. Only the export, which needs Apple's certificate, cannot run there.

**The logs of this repository are public.** Everything `xcodebuild` prints in the export step goes through `scripts/ci/redact.sh`, which hides the name in a signing identity, e-mail addresses and team and account names. It is a best-effort filter. Do not add steps that print certificates, profiles or whole logs.

## One-time setup (needs the owner's Apple and GitHub accounts)

1. Decide the final bundle id. `io.github.vandmollevej.photopack` (in `app/iosApp/project.yml`) is a placeholder, and it cannot be changed after the first upload.
2. developer.apple.com -> Certificates, Identifiers & Profiles -> Identifiers -> +: register an App ID with that bundle id.
3. App Store Connect -> Apps -> +: New App. Platform iOS, the name PhotoPack (it may already be taken), the same bundle id, and a SKU such as `photopack`.
4. App Store Connect -> Users and Access -> Integrations -> App Store Connect API: create a key with the role **Admin**. Note the Key ID and the Issuer ID, and download the `.p8` file. It can only be downloaded once. (The export needs a cloud-managed distribution certificate, and only an Admin key may have Apple make one. A key with the role App Manager can do it only if it has been given access to cloud-managed distribution certificates.)
5. GitHub -> this repository -> Settings -> Secrets and variables -> Actions: add the four secrets `APPLE_TEAM_ID`, `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_KEY_P8` (the whole text of the `.p8` file).
6. To use the build, give yourself access: App Store Connect -> the app -> TestFlight -> Internal Testing -> +: make a group, add yourself (you must be a user of the account), and add the build to the group, or switch on automatic distribution so that every build goes to it. Then install the TestFlight app on the iPhone and sign in with the same Apple ID: PhotoPack appears there.

## Releasing on command

Start the workflow as shown at the top. The build number is the run number of the workflow, so it always goes up. When the second job has finished green, the build is ready under TestFlight in App Store Connect and in the TestFlight app on the phone of an internal tester.

## If a run fails

| What you see | What to do |
|--------------|------------|
| `The job was not acquired by Runner of type hosted` and the run is cancelled after about 15 minutes | GitHub had no free macOS runner. Start the run again. |
| `The repository secret ... is missing or empty` | Add the secret (step 5 above). |
| `APPLE_TEAM_ID`, `ASC_KEY_ID` or `ASC_ISSUER_ID` must be ... | The message says what the value should look like. The Team ID is at developer.apple.com -> Account -> Membership details. The Key ID and the Issuer ID are on the App Store Connect API page. |
| `OpenSSL cannot read ASC_KEY_P8`, `too short`, `not an EC P-256 key` | Paste the whole `.p8` file again, or create a new key. |
| `No app with the bundle ID ... exists in App Store Connect yet` | Create the app (steps 2 and 3 above), then start the run again. |
| `The newest Xcode on this runner is ...` | The runner image has no Xcode 26 yet. Wait for a newer image. |
| `Your team has no devices from which to generate a provisioning profile` | This was the old way of signing, in the archive step. It must not happen now. If it does, the archive is being signed again: check that the archive step still has `CODE_SIGNING_ALLOWED=NO`. |
| `Cloud signing permission error`, or a message about creating or reading a distribution certificate, in the export step | The key may not have Apple make a certificate. Create a new key with the role Admin (step 4 above) and replace `ASC_KEY_ID` and `ASC_KEY_P8`. |
| `No signing certificate "iOS Distribution" found`, or `No profiles for ... were found`, in the export step | Check that the bundle id is registered (step 2), that the Team ID is the team that owns it, and that the team has no certificate limit reached (developer.apple.com -> Certificates). The distribution logs are printed in the run under "Show the distribution logs". |
| `Program License Agreement` or `agreement` in an error | The account holder has to accept the new agreement at developer.apple.com and in App Store Connect. Only they can. Then start the run again. |
| An error code like `ITMS-90...` at the end of the export step | Read the message from Apple. The usual causes are a bundle id, version or build number that App Store Connect does not accept, or a problem with the icon. |
| The second job says `Apple could not process the build` | Apple's reason comes by e-mail to the account holder and stands under the build in App Store Connect -> TestFlight. |
| The second job says `waits for the export compliance answer` | Answer the question about encryption under the build in App Store Connect -> TestFlight. The app says it uses none of its own (`ITSAppUsesNonExemptEncryption`), which should make the question unnecessary. |
| An e-mail from Apple about `ITMS-91053: Missing API declaration` after an upload | The app needs a privacy manifest (`PrivacyInfo.xcprivacy`) with the reasons Apple lists in the e-mail. It is not in the app yet, see `OPEN-DECISIONS.md`. |

Features that read the camera, the photo library or the location need usage descriptions in the app (`NSCameraUsageDescription`, `NSPhotoLibraryUsageDescription`, ...). Add them when those features are built, or the upload is refused.

The app icon is a placeholder drawn in the four colours (see `DESIGN.md`). Android has no release workflow yet: the CI artifact `photopack-android-debug` is a debug app.

## First upload

The first upload went through on 2026-12-25: version 0.1.0, build 2, from `main`. The export reported "Upload succeeded", and the second job asked App Store Connect and got the answer that the build was processed and ready for testing. Apple also printed a warning that from April 2027 uploads need the iOS 27 SDK (see `OPEN-DECISIONS.md`). The first run (build 1) failed in the archive step, before the signing moved to the export.
