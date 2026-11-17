package transcript

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Token is one semantic color with its light and dark theme values; the
// interface and the transcript renderer take every color from these so the
// two cannot drift apart.
type Token struct{ Light, Dark string }

// Color returns the value for the theme.
func (t Token) Color(dark bool) color.Color {
	return lipgloss.LightDark(dark)(lipgloss.Color(t.Light), lipgloss.Color(t.Dark))
}

// The shared palette.
var (
	TokAccent = Token{"#005f87", "#5fafff"}
	TokMuted  = Token{"#6b6b6b", "#8a8a8a"}
	TokGreen  = Token{"#1a7f37", "#7ee787"}
	TokRed    = Token{"#b00020", "#ff6b6b"}
	TokYellow = Token{"#8a6d00", "#e5c07b"}
	TokBlue   = Token{"#0550ae", "#79c0ff"}
	TokBot    = Token{"#af5f00", "#ffaf5f"}
	TokCurBg  = Token{"#d0e4f5", "#264f78"}
	TokDelBg  = Token{"#ffe3e3", "#3d2024"}
	TokAddBg  = Token{"#dcf5e1", "#1d3a27"}
)
