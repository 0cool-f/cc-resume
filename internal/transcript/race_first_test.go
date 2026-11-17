package transcript

import (
	"sync"
	"testing"
)

// The first Markdown render registers glamour's chroma style, a write to a
// map that highlighting reads without a lock. Run in a fresh process (go test
// runs each package once), this starts both at the same instant, so the race
// detector sees it unless the warm-up orders the write first.
func TestFirstRenderAndHighlightDoNotRace(t *testing.T) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			<-start
			if i%2 == 0 {
				_ = newHighlighter(i%4 == 0, 0)
			} else {
				_ = Markdown("```go\nx := 1\n```\n", 40+i, i%3 == 0)
			}
		})
	}
	close(start)
	wg.Wait()
}
