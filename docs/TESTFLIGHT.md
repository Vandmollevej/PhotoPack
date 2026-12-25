# TestFlight

The workflow `.github/workflows/ios-testflight.yml` builds a signed iPhone app and uploads it to TestFlight.
It never runs by itself. It only runs when someone starts it on purpose: Actions → ios-testflight → Run workflow, or

```sh
gh workflow run ios-testflight.yml --ref main
```

It has not been run yet, because the Apple side below does not exist yet.

## One-time setup (needs the owner's Apple and GitHub accounts)

1. Apple Developer → Certificates, Identifiers & Profiles → Identifiers → +: register an App ID with the bundle id `io.github.vandmollevej.photopack`. This id is a placeholder: decide on the final one first, because it cannot be changed after the first upload.
2. App Store Connect → My Apps → +: New App. Platform iOS, name PhotoPack (the name may already be taken), the same bundle id, and a SKU such as `photopack`.
3. App Store Connect → Users and Access → Integrations → App Store Connect API: create a key (role Admin or App Manager). Note the Key ID and the Issuer ID, and download the `.p8` file (it can only be downloaded once).
4. GitHub → this repository → Settings → Secrets and variables → Actions: add `APPLE_TEAM_ID`, `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_KEY_P8` (the full text of the `.p8` file).

## Releasing on command

Before each release, check that everything that should be in the build is merged into `main` and that no open pull request holds wanted changes. Then start the workflow. The build number is the run number of the workflow, so it always goes up. After Apple has processed the build (a few minutes) it shows up in App Store Connect → TestFlight, where it can be given to testers.

The app icon is a placeholder drawn in the four colours (see `DESIGN.md`).

Android has no release workflow yet. The CI artifact `photopack-android-debug` is a debug app.
