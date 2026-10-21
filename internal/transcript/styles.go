package transcript

import (
	"sync"

	"charm.land/glamour/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/styles"
)

// chroma's style registry is a plain map. glamour adds its own style to it the
// first time it renders a code block, under a lock of its own, while chroma's
// styles.Get reads the map without any; a preview rendered beside an export or
// a highlight would race on it. warmStyles makes that one write happen before
// any read, so every later access to the registry is a read.
var warmStyles = sync.OnceFunc(func() {
	for _, style := range []string{"dark", "light"} {
		if r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style)); err == nil {
			_, _ = r.Render("```go\nx := 1\n```\n")
		}
	}
})

// ChromaStyle is styles.Get after glamour's style registration has happened;
// every lookup of a chroma style in this program goes through it.
func ChromaStyle(name string) *chroma.Style {
	warmStyles()
	return styles.Get(name)
}
