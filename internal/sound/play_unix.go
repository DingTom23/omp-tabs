//go:build linux || darwin

package sound

import (
	"context"
	"os/exec"
	"runtime"
	"time"
)

// PlayWAV plays a chime through the desktop's own audio helper. It is called
// only from the sound goroutine.
func PlayWAV(path string) bool {
	play := func(name string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, name, path).Run() == nil
	}
	if runtime.GOOS == "darwin" {
		return play("/usr/bin/afplay")
	}
	for _, player := range []string{"pw-play", "paplay", "aplay"} {
		if play(player) {
			return true
		}
	}
	return false
}
