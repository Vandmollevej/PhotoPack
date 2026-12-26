#!/bin/sh
# Fetches the two face models of PhotoPack into a folder, checks them against SHA256SUMS, and puts their licence texts
# beside them. CI runs it (on Linux, it needs curl and sha256sum); a developer can run it by hand. The model files are not
# kept in git (see server/models/README.md).
#   fetch-models.sh <output folder>
set -e
OUT=${1:?output folder}
HERE=$(cd "$(dirname "$0")" && pwd)
BASE=https://media.githubusercontent.com/media/opencv/opencv_zoo/48b10fa505aeb51fbd127fc60a5c660040e823b7/models
mkdir -p "$OUT"

fetch() { # <folder in the OpenCV Zoo> <file>
  [ -f "$OUT/$2" ] && return 0
  curl -fsSL --retry 3 --retry-delay 5 -o "$OUT/$2.part" "$BASE/$1/$2"
  mv "$OUT/$2.part" "$OUT/$2"
}

fetch face_detection_yunet face_detection_yunet_2026may.onnx
fetch face_recognition_sface face_recognition_sface_2021dec.onnx
# A file that is not exactly the one that was meant (a damaged download, or a file that was changed at the place it
# comes from) stops everything here.
( cd "$OUT" && sha256sum -c "$HERE/SHA256SUMS" )
cp "$HERE"/licenses/* "$OUT/"
