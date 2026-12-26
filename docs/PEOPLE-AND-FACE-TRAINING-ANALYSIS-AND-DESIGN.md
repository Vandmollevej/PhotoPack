# People and Face training: analysis and design

Written 2026-12-26 for requirement R47 (with R13, R24 and R31). Status: the server side is built and tested (the ONNX runner `server/internal/onnx`, the face pipeline `server/internal/facecv`, the people and their training `server/internal/people`, and the API `server/internal/httpapi/people.go`). The two screens of the app come next.

## Decision

- **Detection:** YuNet, `face_detection_yunet_2026may.onnx` (MIT licence, 229,738 bytes, SHA-256 `ebafce4e3c118d6554634be5c27ab333b4c047a9a8c3faf1d7cf93101c22f0f0`). Its open height and width let the detector run on any picture size that is a multiple of 32.
- **Recognition:** SFace, `face_recognition_sface_2021dec.onnx` (Apache 2.0, 38,696,353 bytes, SHA-256 `0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79`). It turns an aligned face of 112 x 112 pixels into 128 numbers.
- **Where they come from:** the OpenCV Zoo, folders `models/face_detection_yunet` and `models/face_recognition_sface` at `github.com/opencv/opencv_zoo` (files are stored with Git LFS and are fetched from `media.githubusercontent.com/media/opencv/opencv_zoo/main/models/<folder>/<file>`). Both checksums are the ones in the repository's LFS pointers, and the downloaded files matched them.
- **Licences:** the Zoo says MIT for YuNet and Apache 2.0 for SFace, which fits a public MIT repository. The licence of the data the weights were trained on is not stated there and was not checked. InsightFace models (SCRFD, ArcFace) are left out: their published weights are for non-commercial use only.
- **How they run:** our own small ONNX runner in pure Go (`server/internal/onnx`). No Docker, no Python, no cgo, no shared library: the package stays one static program. Using ONNX Runtime would need a C library next to the program for every architecture, and a C toolchain in CI.
- **Where the files live:** not in git, and not in the package either: with them the `.spk` is 45 MB, and the tool that puts packages on the NAS takes about 10 MB. The package holds only the two licence texts. The server fetches the two files itself, once, when an administrator switches face recognition on (or at the start, if it was on and the files are gone): a plain HTTPS GET from one fixed commit of the OpenCV Zoo, with the size and the SHA-256 checked before a file is kept, into the `models` folder of the data folder (so an update of the package keeps them). Nothing about a photo or a face is sent. The app shows the download as "n of 39 MB", and "Try again" if it failed. Without internet the two files can be put in the folder by hand. CI downloads them with the same address for the tests.

## What was checked

- Operators used (read from the files): YuNet has Conv 53, Relu 15, MaxPool 4, Resize 2, Add 2, Transpose 12, Reshape 12 and Sigmoid 6 (53,121 weights, operator set 11). SFace has Conv 27, BatchNormalization 29, PRelu 27, Sub, Mul, Dropout, Flatten and Gemm (9,667,074 weights, operator set 11). The runner supports exactly these 15 operators, and refuses a model that needs another one (it names it).
- Work per picture (multiply-adds, counted from the shapes): SFace 574 million per face. YuNet 258 million at 640 x 480 and 344 million at 640 x 640.
- Quality as the Zoo states it: SFace 0.994 accuracy on LFW, YuNet 0.88 / 0.87 / 0.75 average precision on WIDER Face (easy / medium / hard). Family photos (children, age, side views) are harder, so the answers of the users in Face training matter.
- The runner's operators are tested against the plain definition of each operation (convolutions of all kinds used, pooling, resizing, the fully connected layer and so on) and a model is read from bytes built in the tests. CI also runs both real models on a made-up input and compares every output with the numbers that ONNX Runtime gives (`internal/onnx/models_test.go`): they agree.
- **The whole pipeline was compared with OpenCV** (the library that the models come from) on seven public domain portraits (US government and NASA pictures from Wikimedia Commons), each also turned, shrunk, darkened and mirrored. Kept on the developer's machine, never in the repository. The description of a face that this program makes is, for the same landmarks, the same as OpenCV's: cosine 0.993 at the worst and 0.9995 or more usually. The boxes that YuNet finds agree with OpenCV's to a fraction of a pixel on a picture of the same size; on a bigger picture the program shrinks it first (to 640 pixels on the longer side), and the boxes then differ by some tens of pixels, which does not matter for the description.
- **How alike faces are** (cosine of the two descriptions, same pictures): the same person in two versions of a picture, 0.90 to 0.98 (mean 0.94, 28 pairs); two different people, -0.09 to 0.32 (mean 0.12, 21 pairs). These are frontal portraits. Family photos (other light, other angles, children growing up, relatives who look alike) lie closer together, so the lines in `internal/people/index.go` are cautious and are meant to be tuned on real photos: join a face to a person at 0.50, suggest a name from 0.36 (the line that OpenCV's demo uses for "same person" is 0.363), and join two groups without asking at 0.62.

## Cost

Measured on the developer's desktop (an Intel Core i5-4590 from 2014, busy with other work at the same time, one thread, Windows):

| | Plain Go | With the assembly kernel (AVX2 and FMA) |
|---|---|---|
| The matrix kernel, in billions of multiply-adds a second | 0.13 to 0.18 | 4.7 on the real convolutions, 15 on the kernel alone |
| SFace, one face of 112 x 112 | 3.2 s | 0.29 s |
| YuNet, one picture of 640 x 480 | 3.3 s | 0.39 s |

The first version was plain Go. The assembly (`internal/onnx/gemm_amd64.s`: a tile of 4 rows and 16 columns kept in eight registers, and an `axpy` for the depthwise convolutions) is used when the processor says that it has AVX2 and FMA, which is checked when the program starts; on any other processor the plain Go runs. CI checks both against the plain definition and against each other. **The NAS was not measured**: its processor (an AMD Ryzen V1500B, as Synology's product page says, not checked on the machine; a Zen 1 has AVX2) is probably slower per core, and a photo of 12 megapixels also takes time to decode (the thumbnails take about a second each on the NAS). Two workers read two photos at the same time.

A rough guess for the 54,431 items of the first test library, with a second or two for a photo on the NAS, is some hours to a day for the first pass. It is a background job with low priority (every worker is one operating system thread at nice 19), that can be paused and resumed, and afterwards only new or changed photos are read. Memory: about 40 MB for the models, a few megabytes for each picture in flight, and the decoded photo.

## Design (chosen, not built)

- **Where the data lives:** faces, their 128 numbers, people, names and the answers of the users are kept only in PhotoPack's own database on the NAS: a separate file in the data folder, so it can be removed on its own. They never go into the repository, a log or CI. Test data is made up.
- **Shared between users without breaking DSM rights:** one set of people for everybody. A user sees a person only if the user may read at least one photo that holds a face of that person (the same rights check as for photos), and only counts, photos and face crops from folders the user may read. A person whose photos are all in folders the user cannot read does not exist for that user (R31). The name belongs to the person, so everybody who can see the person sees the name. A suggestion only names people that the user can see.
- **Per folder (R13, R24):** off (the start value, because faces are biometric data and an administrator turns it on), global (the faces of the folder join the shared people), or folder only (people found there are kept apart and never matched with other folders).
- **Learning (R47):** every answer is saved: "this is X", "this is not X", "not a face". Confirmed faces are the examples that other faces are compared with, "not X" is remembered so the same mistake is not made again, and after an answer the unknown faces are compared again. The training queue asks about the largest group of similar unknown faces first, so one answer names many faces. Each unknown face is shown on its own with a cut-out of the face and a question mark.
- **API** (in `docs/api/openapi.yaml`): `GET /people` (named people first, then groups of three photos or more; `filter`, `min_photos`, `limit`, `cursor`), `GET /people/{id}`, `GET /people/{id}/photos`, `GET /people/status`, `GET /faces/{id}/crop`, `GET /people/training/next`, `POST /people/{id}/name`, `/merge`, `/reject` and `/skip`, `POST /faces/{id}/unassign` and `/ignore`, and for administrators `GET` and `PUT /admin/people` (on, off, pause, the mode of each folder) and `DELETE /admin/people/data`.
- **Who may train:** anyone who may read the photos of a group may name it, join it with another person, or say that a face is wrong. The answers are kept with the name of the DSM user (table `decisions`), so a wrong answer can be traced. There is no undo yet.
- **Background job:** the photos are taken from the index (`Store.FolderPhotos`), at most two at a time, each on its own thread at the lowest priority (nice 19 on Linux). The EXIF orientation is applied, the faces are cut out of the full-size picture, and HEIC and video are skipped until they can be decoded.
- **App:** `PeopleScreen` and `FaceTrainingScreen`, with the four colours of `PhotoPackColors` and English texts.

## Not done, and to verify on the NAS

- Speed on the real NAS, and the accuracy and the lines of the table above on real family photos.
- HEIC (the iPhone's usual format) and video are skipped: the program cannot decode them yet (the thumbnails cannot either). Photos from an iPhone get faces when HEIC decoding exists.
- Only faces whose shorter side is at least 36 pixels in the full picture are kept, and the detector looks at a picture shrunk to 640 pixels on the longer side, so faces in a crowd are missed. Both can be changed (`facecv.Options`).
- The small picture of a face (192 x 192) is made when the photo is read, and kept in the data folder (`faces/`). If it is gone, the face has no picture until the photo is read again.
- No undo, no way for a user to hide a person, and the app has no screen for the administrator's choice per folder yet (the API has it).
