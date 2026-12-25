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

## Login and remote access

Nothing here is tried until the owner says yes. Each step says what to write down.

1. On the home network: look up a QuickConnect ID (the lookup of the app) and write down which LAN, WAN and DDNS addresses and ports come back. Check that DSM answers `/webman/pingpong.cgi` on the LAN address.
2. Log in at DSM (`SYNO.API.Auth`, version 6, POST) with a user that has two-step verification: error 403 without a code, 404 with a wrong code, success with the right one. Check that the device id (`did`) lets the next login skip the code. With DSM set to enforce two-step verification and a user who has not set it up: write down the answer (error 406 is what the guide lists for an enforced code). With a user whose only second step is Approve sign-in: write down what the login answers.
3. Session check: the PhotoPack server runs `authenticate.cgi` with the cookie, the token and the address of a request and gets the user name back. Try it directly and through DSM's reverse proxy. The Web API answers error 150 when the source address differs from the login address: write down what `authenticate.cgi` does in that case.
4. DSM's own web server: install a package whose `web-config` proxies a path to the PhotoPack port. Open that path on DSM's HTTPS port from the home network, and from mobile data through a domain name with only DSM's HTTPS port forwarded.
5. QuickConnect: open the same path through the QuickConnect address from mobile data. Write down whether DSM answers, whether the connection is direct or relayed, the speed, and whether a 5 MB photo and a 100 MB video can be fetched. Synology says third-party applications are not supported, so this only finds out what happens in practice. Also check that DSM itself (the login of step 2) works through QuickConnect.
6. With the QuickConnect relay switched off in DSM (Control Panel, External Access, QuickConnect, Advanced), repeat step 5 and write down the difference.
