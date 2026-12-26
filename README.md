<p align="center">
  <img src="assets/logo/photopack-logo.png" alt="PhotoPack logo: a stack of photos in a leather band" width="160">
</p>

# PhotoPack

PhotoPack er lavet, fordi Synology Photos stinker og er fuldkommen rådden.

PhotoPack is an open source photo app for Synology NAS owners: an iPhone app, an Android app and a native Synology package (no Docker) that works as a layer on top of your own DSM folders and permissions.

> **I am looking for collaborators on this project.**
> If you want to help with the server package, the iPhone app, the Android app, design or testing, open an issue or a pull request.

## Status

Work in progress. Nothing is released yet.

- `server/` is the Go server, and `spk/` builds it into a Synology package (`.spk`). CI builds the package on every change.
- `docs/` holds the open decisions, the NAS test plan and the design sources.
- `docs/STATUS.md` says what is done and what is next.
- `app/` is the Kotlin Multiplatform app (Compose Multiplatform) for Android and iPhone. CI builds the Android debug app and the iPhone framework on every change.

## Goals

- Show **all** photos in your folders, including old ones, without importing them first.
- Use real Synology **Shared Folders** for folders and permissions, so DSM stays in control and PhotoPack is only a layer on top.
- Attach several existing folders to the app. A photo folder can be anywhere on the NAS.
- One automatic sync from the phone, with a clear status for every photo.
- Share folders by link (with expiry) or with users and groups, also for people without an account.
- Choose which folders to show on the phone, with a cache you control.
- Keep the original photo format and all metadata.
- Tools for naming, with a log and rollback.
- Optional face recognition that learns from your choices.

## Data

PhotoPack finds the country and the city of a picture on your own NAS, from the position in the picture, and sends the position nowhere. For that it carries two public data sets: the country borders of [Natural Earth](https://www.naturalearthdata.com/) (public domain) and the cities with 5000 or more inhabitants of [GeoNames](https://www.geonames.org/) (licensed under [Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/)).

## License

MIT, see [LICENSE](LICENSE).

### Face recognition

PhotoPack finds faces with two small neural networks from the [OpenCV Zoo](https://github.com/opencv/opencv_zoo): YuNet (face detection, MIT licence) and SFace (face recognition, Apache 2.0 licence). Their files are not in this repository, and not in the Synology package either (it has to stay under 10 MB): the server fetches them once, from a pinned address, when an administrator switches face recognition on, and checks their SHA-256 (see [server/models](server/models/README.md)); only their licence texts are in the package. They run on the NAS, in the program itself, and nothing about a face ever leaves the NAS. Face recognition is off until an administrator switches it on.
