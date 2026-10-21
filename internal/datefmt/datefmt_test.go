package datefmt

import (
	"testing"
	"time"
)

func TestFormats(t *testing.T) {
	time.Local = time.UTC
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts := time.Date(2026, 3, 5, 9, 7, 0, 0, time.UTC)
	if got := Full(ts); got != "05/03/2026 09:07" {
		t.Errorf("Full = %q", got)
	}
	if got := Short(ts, now); got != "05/03 09:07" {
		t.Errorf("Short same year = %q", got)
	}
	old := time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC)
	if got := Short(old, now); got != "31/12/2025 " || len(got) != 11 {
		t.Errorf("Short older year = %q", got)
	}
	if got := Month("2026-03"); got != "03/2026" {
		t.Errorf("Month = %q", got)
	}
	if got := Month("earlier"); got != "earlier" {
		t.Errorf("Month passthrough = %q", got)
	}
}
