# Face models

PhotoPack finds faces with two small neural networks from the [OpenCV Zoo](https://github.com/opencv/opencv_zoo), run by
the pure Go runner in `server/internal/onnx`. See `docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md` for why.

| File | What it does | Licence | Size | SHA-256 |
|------|--------------|---------|------|---------|
| `face_detection_yunet_2026may.onnx` | YuNet: finds faces and five landmarks | MIT (`licenses/YuNet-LICENSE.txt`) | 229,738 bytes | `ebafce4e3c118d6554634be5c27ab333b4c047a9a8c3faf1d7cf93101c22f0f0` |
| `face_recognition_sface_2021dec.onnx` | SFace: turns an aligned face into 128 numbers | Apache 2.0 (`licenses/SFace-LICENSE.txt`) | 38,696,353 bytes | `0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79` |

The files are **not in git**. `fetch-models.sh` downloads them from the OpenCV Zoo (Git LFS, through
`media.githubusercontent.com`) and refuses anything whose SHA-256 differs from `SHA256SUMS`. CI fetches them, runs the tests
that need them (`PHOTOPACK_MODELS` is the folder), and puts them in the `.spk` under `share/models/` with the two licence
texts. The server loads them from there and checks the SHA-256 again (`internal/facecv`). The NAS downloads nothing.

To change a model, change `SHA256SUMS`, the constants in `internal/facecv/engine.go` and `ModelVersion` there (faces made
with an older version are made again).
