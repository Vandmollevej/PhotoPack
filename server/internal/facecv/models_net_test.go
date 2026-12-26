package facecv

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/modelfetch"
)

// This one goes out on the internet: it fetches the real models (39 MB) from the fixed address with the code that the NAS
// uses, checks them, and loads them. It runs where PHOTOPACK_NET_TEST is set (CI sets it), and is skipped when GitHub cannot
// be reached, so a bad network does not stop a build; a file that is not the one that was meant does.
func TestTheRealModelsCanBeFetchedFromTheFixedAddressAndLoaded(t *testing.T) {
	if os.Getenv("PHOTOPACK_NET_TEST") == "" {
		t.Skip("set PHOTOPACK_NET_TEST=1 to fetch the real models from GitHub")
	}
	dir := t.TempDir()
	loaded := false
	m := modelfetch.New(context.Background(), dir, ModelFiles(ModelSource), modelfetch.Options{
		Backoff: []time.Duration{2 * time.Second, 5 * time.Second},
		OnReady: func() error {
			_, err := Load(dir, Options{}) // the program checks the SHA-256 once more and reads the models
			loaded = err == nil
			return err
		},
	})
	if m.Status().State != modelfetch.Missing {
		t.Fatalf("the folder was empty, but the state is %+v", m.Status())
	}
	m.Start()
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		switch st := m.Status(); st.State {
		case modelfetch.Ready:
			if !loaded {
				t.Fatal("the models were fetched but OnReady did not load them")
			}
			if st.Done != st.Total || st.Total != YuNetSize+SFaceSize {
				t.Errorf("progress at the end: %+v", st)
			}
			return
		case modelfetch.Failed:
			for _, wrong := range []string{"that was meant", "could not be loaded"} { // every sentence about a file that is wrong has the first
				if strings.Contains(st.Error, wrong) {
					t.Fatalf("what GitHub sent is not what was meant: %s", st.Error)
				}
			}
			t.Skipf("GitHub could not be reached from here: %s", st.Error)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Skipf("the download took more than 4 minutes (%+v)", m.Status())
}
