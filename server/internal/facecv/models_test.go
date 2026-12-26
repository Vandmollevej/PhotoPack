package facecv

import (
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// The server fetches the models itself (ModelFiles), and CI fetches them with server/models/fetch-models.sh. The two must
// mean the same files, or the tests would be run on other files than the ones that the NAS gets.
func TestTheModelsOfTheServerAreThoseOfTheFetchScript(t *testing.T) {
	sums, err := os.ReadFile(filepath.Join("..", "..", "models", "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	fromFile := map[string]string{} // name -> sha256
	for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			t.Fatalf("a line of SHA256SUMS is not \"<sha256>  <name>\": %q", line)
		}
		fromFile[f[1]] = f[0]
	}
	files := ModelFiles(ModelSource)
	if len(files) != 2 || len(fromFile) != 2 {
		t.Fatalf("%d files in the list, %d in SHA256SUMS: both must be 2", len(files), len(fromFile))
	}
	for _, f := range files {
		if fromFile[f.Name] != f.SHA256 {
			t.Errorf("%s: the SHA-256 in the program (%s) is not the one in SHA256SUMS (%s)", f.Name, f.SHA256, fromFile[f.Name])
		}
	}

	script, err := os.ReadFile(filepath.Join("..", "..", "models", "fetch-models.sh"))
	if err != nil {
		t.Fatal(err)
	}
	base := ""
	for _, line := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(line, "BASE=") {
			base = strings.TrimPrefix(line, "BASE=")
		}
	}
	if base != ModelSource {
		t.Errorf("fetch-models.sh fetches from %q, the server from %q: they must be the same address", base, ModelSource)
	}
}

func TestTheModelAddressesAreFixedAndSafe(t *testing.T) {
	if strings.Contains(ModelSource, "/main/") || strings.Contains(ModelSource, "/master/") {
		t.Errorf("the address must name one commit, not a branch that moves: %s", ModelSource)
	}
	for _, f := range ModelFiles(ModelSource) {
		u, err := url.Parse(f.URL)
		if err != nil || u.Scheme != "https" || u.Host != "media.githubusercontent.com" {
			t.Errorf("%s: %q is not an https address at GitHub: %v", f.Name, f.URL, err)
		}
		if path.Base(u.Path) != f.Name {
			t.Errorf("%s: the address ends in %s", f.Name, path.Base(u.Path))
		}
		if len(f.SHA256) != 64 || f.Size < 1000 {
			t.Errorf("%s: SHA-256 %q, size %d", f.Name, f.SHA256, f.Size)
		}
	}
}
