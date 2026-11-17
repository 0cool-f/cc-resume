package ui

import (
	"testing"

	"cc-resume/internal/store"

	tea "charm.land/bubbletea/v2"
)

// Progress events from concurrent workers may arrive out of order; the counter
// never goes back.
func TestSecretProgressNeverDecreases(t *testing.T) {
	dir := copyFixtures(t)
	sessions, _ := store.Scan(store.Options{ClaudeDir: dir})
	m := New(Config{ClaudeDir: dir, Dark: true, StaticCursor: true, NoAnim: true, Secrets: true}, sessions)
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m, _ = step(m, secretsMsg{ev: store.SecretEvent{ID: "nope", Done: 3, Total: 4}})
	m, _ = step(m, secretsMsg{ev: store.SecretEvent{ID: "nope", Done: 2, Total: 4}})
	if m.sec.done != 3 {
		t.Errorf("done = %d, want 3", m.sec.done)
	}
}
