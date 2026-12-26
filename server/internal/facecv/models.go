package facecv

import "github.com/Vandmollevej/PhotoPack/server/internal/modelfetch"

// ModelSource is where the two model files are fetched from, the first time an administrator switches face recognition on:
// a fixed commit of the OpenCV Zoo (Git LFS, through media.githubusercontent.com), so the file at the address cannot change
// under us. The package of PhotoPack does not carry the models (they are 39 MB, and the package must stay under about
// 10 MB). server/models/fetch-models.sh uses the same address, and a test keeps the two together.
const ModelSource = "https://media.githubusercontent.com/media/opencv/opencv_zoo/48b10fa505aeb51fbd127fc60a5c660040e823b7/models"

// The sizes of the two model files, in bytes. A download of another size is refused before it is read.
const (
	YuNetSize = 229738
	SFaceSize = 38696353
)

// ModelFiles lists the two files for modelfetch: where each is fetched from (below source, see ModelSource), the SHA-256 and
// the size that it must have.
func ModelFiles(source string) []modelfetch.File {
	return []modelfetch.File{
		{Name: YuNetFile, URL: source + "/face_detection_yunet/" + YuNetFile, SHA256: YuNetSHA256, Size: YuNetSize},
		{Name: SFaceFile, URL: source + "/face_recognition_sface/" + SFaceFile, SHA256: SFaceSHA256, Size: SFaceSize},
	}
}
