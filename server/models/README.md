# Face models

PhotoPack finds faces with two small neural networks from the [OpenCV Zoo](https://github.com/opencv/opencv_zoo), run by
the pure Go runner in `server/internal/onnx`. See `docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md` for why.

| File | What it does | Licence | Size | SHA-256 |
|------|--------------|---------|------|---------|
| `face_detection_yunet_2026may.onnx` | YuNet: finds faces and five landmarks | MIT (`licenses/YuNet-LICENSE.txt`) | 229,738 bytes | `ebafce4e3c118d6554634be5c27ab333b4c047a9a8c3faf1d7cf93101c22f0f0` |
| `face_recognition_sface_2021dec.onnx` | SFace: turns an aligned face into 128 numbers | Apache 2.0 (`licenses/SFace-LICENSE.txt`) | 38,696,353 bytes | `0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79` |

## The package does not carry them

The two files are 39 MB, and the `.spk` has to stay under 10 MB (the tool that puts packages on the NAS takes about that
much; `spk/check-spk.sh` fails the build above 10,000,000 bytes, and when a `.onnx` file is inside). So:

- The files are **not in git** and **not in the `.spk`**. The `.spk` carries only the two licence texts (`share/models/`).
- **The server fetches them itself**, once, the first time an administrator switches face recognition on in the app (and
  at the next start, when it was switched on and the files are gone). `internal/modelfetch` does it: a plain HTTPS GET
  from one fixed commit of the OpenCV Zoo (`facecv.ModelSource`, Git LFS through `media.githubusercontent.com`), nothing
  about any photo or person is sent. The size and the SHA-256 are checked before a file is kept (a file that differs is
  thrown away), and the server checks the SHA-256 again every time it loads the models.
- They are kept in the `models` folder of the data folder (`PHOTOPACK_MODEL_DIR` changes the place), so they survive an
  update of the package. The app shows how far the download is, and "Try again" if it did not work.
- **No internet on the NAS?** Put the two files, with exactly these names, in that folder by hand (get them with
  `fetch-models.sh` on another machine). The server uses them without fetching.

CI fetches the same files with `fetch-models.sh` (same address, same SHA-256), runs the tests that need them
(`PHOTOPACK_MODELS` is the folder), and keeps them in a cache. A test (`internal/facecv/models_test.go`) keeps the script, the
file `SHA256SUMS` and the addresses in the program together.

To change a model, change `SHA256SUMS`, the constants and the address in `internal/facecv` (`engine.go`, `models.go`),
`BASE` in `fetch-models.sh`, and `ModelVersion` (faces made with an older version are made again).
