# Open decisions

Choices that were made without asking, because the owner was away when the build started (2026-12-25). Each row says what was chosen and what to confirm.

| Date | Area | Choice | Why | To confirm |
|------|------|--------|-----|------------|
| 2026-12-25 | Server | HTTP port `8765` (`PHOTOPACK_PORT` in `photopack.conf`) | An unused port next to the DSM defaults | The port number |
| 2026-12-25 | Package | Package user and group `PhotoPack` with `run-as: package` | DSM 7 does not let third-party packages run as root | That it works on DSM 7.4 (see `NAS-TEST-PLAN.md`) |
| 2026-12-25 | Package | Placeholder icon: a Mailpack blue square with a cream circle | Only the four Mailpack colours may be used, and no icon design exists | The real icon |
| 2026-12-25 | Build | Go 1.24, no CGO, SQLite later through the pure Go driver `modernc.org/sqlite` | One static binary for `x86_64` and no C toolchain on the build machine | Nothing |
| 2026-12-25 | Mobile | Application id and bundle id `io.github.vandmollevej.photopack` | Neutral and not tied to any private namespace. Hard to change after a store release | The final id before any store release |
| 2026-12-25 | Mobile | Android `minSdk` 26 and iOS 17.0 as the lowest versions | Versions that are known to work together with the chosen Kotlin and Compose versions | The lowest versions to support |
| 2026-12-25 | Mobile | Footer sizes, shapes and spacing are simple placeholders (see `DESIGN.md`) | The owner has not given any sizes | The real design, including the "micro deviation" from the original that was mentioned |
| 2026-12-25 | CI | The Xcode build step has `continue-on-error` | It has not been run on a Mac yet; the Kotlin framework step is required | Remove `continue-on-error` once the step is green |
| 2026-12-25 | Mobile | Texts live in `composeResources` (English by default); the third footer button is called "Delte" exactly as written by the owner | The owner named the three footer buttons "Photos", "Albums" and "Delte" | Whether the labels should be translated |
