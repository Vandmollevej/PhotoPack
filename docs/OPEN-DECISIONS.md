# Open decisions

Choices that were made without asking, because the owner was away when the build started (2026-12-25). Each row says what was chosen and what to confirm.

| Date | Area | Choice | Why | To confirm |
|------|------|--------|-----|------------|
| 2026-12-25 | Server | HTTP port `8765` (`PHOTOPACK_PORT` in `photopack.conf`) | An unused port next to the DSM defaults | The port number |
| 2026-12-25 | Package | Package user and group `PhotoPack` with `run-as: package` | DSM 7 does not let third-party packages run as root | That it works on DSM 7.4 (see `NAS-TEST-PLAN.md`) |
| 2026-12-25 | Package | Placeholder icon: a Mailpack blue square with a cream circle | Only the four Mailpack colours may be used, and no icon design exists | The real icon |
| 2026-12-25 | Build | Go 1.24, no CGO, SQLite later through the pure Go driver `modernc.org/sqlite` | One static binary for `x86_64` and no C toolchain on the build machine | Nothing |
