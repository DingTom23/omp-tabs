package sound

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSilentWinMM(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_WINMM") == "" {
		t.Skip("set OMP_TABS_TEST_WINMM to check local playback with zeroed PCM")
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "sounds", "complete.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b[36:40]) != "data" {
		t.Fatal("unexpected wav layout")
	}
	clear(b[44:])
	path := filepath.Join(t.TempDir(), "静音.wav")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if !PlayWAV(path) {
		t.Fatal("WinMM declined a silent stereo WAV")
	}
}
