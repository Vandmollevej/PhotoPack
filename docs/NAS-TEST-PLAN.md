# NAS test plan

Nothing in this repository has been installed on a real Synology yet. Before the first real install, check every item on a test NAS (DSM 7.4, x86_64) and write the result next to it.

**The package is closed to the internet.** The nginx file lets only private addresses (the home network) in to `/photopack/` and refuses everything else with 403 (`spk/test-nginx.sh` tests this with a real nginx, `spk/check-spk.sh` checks that the lines are in the finished package). The steps below that need the internet (mobile data, a domain name with a forwarded port, QuickConnect) cannot work until the `allow` and `deny` lines are taken out of `spk/package/nginx/photopack-dsm.conf`, and the check of them out of `spk/check-spk.sh`. That is the owner's decision, see `OPEN-DECISIONS.md`.

## First test on the home network (2026-12-26)

The owner said yes to a first test on his own NAS, on the home network only. What was allowed, and what was not:

- Allowed: install the package (Package Center → Manual Install), give the package user `PhotoPack` read access (never write) to the one shared folder that the app shows, attach that folder and scan it (reading only), log in at DSM on the home network with the owner's own account (the owner types the password himself), and use the app on the home network.
- Not allowed without a new yes: test users or test folders, any change to anybody's rights, anything from outside (mobile data, a domain name, QuickConnect, port forwarding, router settings), other settings of the NAS, and any change to the files of the photo folders.
- While the package runs it must not be reachable from outside: the nginx file lets only private addresses in.

The results are written under the steps below as "Result (date): ...", without names, addresses or folder names of the owner.

## Package install

1. Package Center → Manual Install → choose `PhotoPack-<version>.spk`. Expect a warning that the package is not from Synology.
2. After the install the package starts. Open `https://<nas>:5001/photopack/healthz` (DSM's own address, see the section on DSM's web server below) and expect `ok`. `http://<nas>:8765/healthz` must not answer from another computer: the server only listens on the NAS itself. On the NAS itself (SSH) `curl http://127.0.0.1:8765/healthz` answers `ok`.
3. Open `https://<nas>:5001/photopack/api/v1/info` and expect JSON with the version. The package's icon in the main menu opens the same page.
4. Control Panel → User & Group: the package user `PhotoPack` exists and is not an administrator.
5. Stop and start the package in Package Center. Expect the process to stop and start, with no stale `photopack.pid` in `/var/packages/PhotoPack/var/`.
6. Uninstall the package. Expect no leftover process.

## Things the design depends on (verify before building on them)

- The package user needs read access to every attached shared folder: Control Panel → Shared Folder → Edit → Permissions → System internal user → `PhotoPack`.
- The session that the app gets by logging in at DSM can be checked by the package with `authenticate.cgi`, and can be used by the package against DSM's own web API (`http://127.0.0.1:5000`) with the address of the phone passed on (see the section below).
- `SYNO.FileStation.List` with the user's own session honours the shared folder permissions, so a user cannot see folders that DSM hides from them.
- `SYNO.FileStation.Delete` with the user's own session moves files to the shared folder's native recycle bin when it is enabled.
- File Station must be installed and allowed for the user for the two points above. If that is not acceptable, another way to apply DSM permissions has to be found.
- Whether a package can create a shared folder itself (the `data-share` resource) and let the user pick its location and name.

## Attaching and reading folders

1. The package user needs read access to every folder that is attached (the "System internal user" setting above). Check that `PHOTOPACK_ALLOWED_ROOTS` matches the volumes of this NAS (the default is `/volume1` to `/volume4`). Before the access is given, attaching the folder must answer 400 and say what to do in DSM, and not attach a folder that then looks empty.
2. As an administrator, `GET /api/v1/admin/directories` lists the volumes, and `?path=/volume1` lists the shares. System folders such as `@eaDir` and `#recycle` must not show up.
3. `POST /api/v1/folders` with `{"name": "...", "path": "/volume1/<share>"}` answers 201. `GET /api/v1/admin/scans` says how the reading goes: the `state` (waiting, reading, done or failed), the `items` found, how many were `read` from the file and how many were `reused` from the last reading, the sub-folders that could not be read (`unreadable`), the `seconds` it took and the `error` if it failed. Write down the seconds and the items of the first reading, and how many photos per second that is. Then `POST /api/v1/folders/<id>/scan` and look again: `reused` must be all of the items and `read` 0, and it must be much faster, because unchanged files are not read again. (The photos only show in the list when a reading is done: the index is replaced as a whole.)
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

## DSM's web server, the login and the rights (first version of the API with a login)

Nothing here is tried until the owner says yes. Each step says what to write down. The automated tests use made-up answers from DSM, so these steps are what shows whether the real DSM answers the same way.

1. DSM's web server: after the install, `/var/packages/PhotoPack/target/nginx/photopack-dsm.conf` exists, and `nginx -t` on the NAS says the configuration is fine. `https://<nas>:5001/photopack/healthz` answers `ok` with DSM's own certificate. Write down whether DSM needed a restart of its web server by itself, and whether it still works after DSM has been restarted. Also try port 5000 (plain HTTP, inside the home network only).
2. Uploads and videos: a file of 100 MB or more goes through `/photopack/` without being cut (the file has no size limit in the nginx file). Video ranges (`Range:` header) are answered with 206.
3. `authenticate.cgi` and the address: log in at DSM (`SYNO.API.Auth`, version 6, `format=sid`, `enable_syno_token=yes`), and call `GET /photopack/api/v1/me` with the cookie `id=<sid>` and the header `X-SYNO-TOKEN`. Expect the user name, the groups and `is_admin` in the answer. Without the cookie: 401. With the cookie of a user that has logged out: 401 within a few seconds (a good answer is believed for 30 seconds). Write down what `authenticate.cgi` says if the caller's address (`REMOTE_ADDR`, which the server sets to the phone's address) is not the address of the login. Then call File Station by hand from the NAS itself (`curl` to `http://127.0.0.1:5000/webapi/entry.cgi`, `SYNO.FileStation.List`, `getinfo`, with the cookie, the token and `X-Real-IP` set to the address of the phone) and write down whether DSM accepts the session or answers error 150 (source address differs). That is what the rights check depends on (see the decision log of 2026-12-26).
4. Is the package user allowed to run `/usr/syno/synoman/webman/modules/authenticate.cgi`? If the server's log says "DSM login: off", the file is not on the NAS, and if every call answers 503 the program could not be run (look at `/var/packages/PhotoPack/var/photopack.log`).
5. Rights, with three test users: A (administrator of DSM), B and C. Make a shared folder `private-test` that only B may read and write, and one `public-test` that B and C may read. Attach both (`POST /api/v1/folders`). Then: B sees both folders with Read, Upload and Delete as set in DSM, C sees only `public-test` with Read, A (who has no rights to `private-test`) sees no photos from it, and a photo id of `private-test` fetched as C answers exactly as an id that does not exist. Change a right in DSM and write down how many seconds it takes before the app shows it (the server believes an answer for 15 seconds).
6. File Station: switch off the user's right to the File Station application (Control Panel, Application Privileges) and write down what the rights check answers. Uninstall File Station and write down the same. If either gives the user no folders, that has to be told to the user in the app.
7. The two-step verification code does not get in the way: log in as a user with a code, use the session for the calls above, and write down whether `authenticate.cgi` and File Station accept it without asking for the code again.
8. The characters of the session: the server only accepts a session id and a token made of letters, digits, `-` and `_`, 8 to 256 characters (the examples in Synology's guides look like that). If DSM accepts a session but `GET /api/v1/me` answers 401 for it, look at the characters of the `sid` and the `synotoken` that DSM gave and write down which kinds of characters they hold (not the values).
