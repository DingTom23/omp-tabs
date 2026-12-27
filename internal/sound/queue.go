// Package sound plays the launcher's notification chimes without blocking
// the UI goroutine.
package sound

// PlayQueue plays cues in order. Several sessions can settle together, so
// concurrent copies of the same cue merge into one, while distinct
// notifications keep their order.
func PlayQueue(in <-chan string, play func(string)) {
	for cue := range in {
		seen := map[string]bool{cue: true}
		batch := []string{cue}
		for i := 0; i < len(batch); i++ {
			play(batch[i])
			for len(in) > 0 {
				next := <-in
				if !seen[next] {
					seen[next] = true
					batch = append(batch, next)
				}
			}
		}
	}
}
