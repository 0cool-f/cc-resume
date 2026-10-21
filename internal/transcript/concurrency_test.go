package transcript

import (
	"sync"
	"testing"
)

// Previews, exports and the stats tab render on separate goroutines, so the
// shared Markdown renderer cache and the highlighter registries must hold up
// under concurrent use with differing widths and themes.
func TestConcurrentRenderAndMarkdown(t *testing.T) {
	t.Parallel()
	items, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	want := Render(items, Options{Width: 80, Dark: true, Tools: true}).Text

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 10 {
				if got := Render(items, Options{Width: 80, Dark: true, Tools: true}).Text; got != want {
					t.Error("concurrent Render changed the output")
					return
				}
				for _, w := range []int{20, 40, 80, 120} {
					if out := Markdown("# title\n\n```go\nfunc main() {}\n```\n\nsome *text*", w, i%2 == 0); out == "" {
						t.Error("empty Markdown output")
						return
					}
				}
			}
		})
	}
	wg.Wait()
}
