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

## Attaching and reading folders

1. The package user needs read access to every folder that is attached (the "System internal user" setting above). Check that `PHOTOPACK_ALLOWED_ROOTS` matches the volumes of this NAS (the default is `/volume1` to `/volume4`).
2. As an administrator, `GET /api/v1/admin/directories` lists the volumes, and `?path=/volume1` lists the shares. System folders such as `@eaDir` and `#recycle` must not show up.
3. `POST /api/v1/folders` with `{"name": "...", "path": "/volume1/<share>"}` answers 201. Time the first scan on the real library, and write down how many photos per second it reads. Then scan again and check that it is much faster, because unchanged files are not read again.
4. Lock or unmount a test shared folder that has been attached (for example an encrypted share). After the next scan its photos must still be in the index, and the log must say that the folder looks empty or could not be read.
5. Try to attach `/volume1` itself, a system folder and a link that points out of the volume. All three must be refused.
