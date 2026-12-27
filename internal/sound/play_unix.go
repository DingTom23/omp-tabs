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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" {
		return exec.CommandContext(ctx, "/usr/bin/afplay", path).Run() == nil
	}
	for _, player := range []string{"pw-play", "paplay", "aplay"} {
		if exec.CommandContext(ctx, player, path).Run() == nil {
			return true
		}
	}
	return false
}
