# NAS test plan

Nothing in this repository has been installed on a real Synology yet. Before the first real install, check every item on a test NAS (DSM 7.4, x86_64) and write the result next to it.

## Package install

1. Package Center → Manual Install → choose `PhotoPack-<version>.spk`. Expect a warning that the package is not from Synology.
2. After the install the package starts. Open `http://<nas>:8765/healthz` and expect `ok`.
3. Open `http://<nas>:8765/api/v1/info` and expect JSON with the version.
4. Control Panel → User & Group: the package user `PhotoPack` exists and is not an administrator.
5. Stop and start the package in Package Center. Expect the process to stop and start, with no stale `photopack.pid` in `/var/packages/PhotoPack/var/`.
6. Uninstall the package. Expect no leftover process.

## Things the design depends on (verify before building on them)

- The package user needs read access to every attached shared folder: Control Panel → Shared Folder → Edit → Permissions → System internal user → `PhotoPack`.
- Logging a user in with their DSM account from inside the package (`SYNO.API.Auth` on `http://localhost:5000`) works, and the session can be used afterwards.
- `SYNO.FileStation.List` with the user's own session honours the shared folder permissions, so a user cannot see folders that DSM hides from them.
- `SYNO.FileStation.Delete` with the user's own session moves files to the shared folder's native recycle bin when it is enabled.
- File Station must be installed and allowed for the user for the two points above. If that is not acceptable, another way to apply DSM permissions has to be found.
- Whether a package can create a shared folder itself (the `data-share` resource) and let the user pick its location and name.
