// Package store reads Claude Code session data from a claude directory.
package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"cc-resume/internal/safeio"
)

// Record is one jsonl line; fields not needed by cc-resume are ignored.
type Record struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	Timestamp        string          `json:"timestamp"`
	Cwd              string          `json:"cwd"`
	GitBranch        string          `json:"gitBranch"`
	Version          string          `json:"version"`
	IsSidechain      bool            `json:"isSidechain"`
	IsMeta           bool            `json:"isMeta"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Message          *Message        `json:"message"`
	AITitle          string          `json:"aiTitle"`
	CustomTitle      string          `json:"customTitle"`
	LastPrompt       string          `json:"lastPrompt"`
	PRNumber         int             `json:"prNumber"`
	PRURL            string          `json:"prUrl"`
	PRRepository     string          `json:"prRepository"`
	TotalCostUSD     float64         `json:"totalCostUSD"`
	Content          json.RawMessage `json:"content"`
	SessionID        string          `json:"sessionId"`
	AgentID          string          `json:"agentId"`
	ParentSessionID  string          `json:"parentSessionId"`
	ContinuedIn      string          `json:"continuedInSessionId"`
	ToolUseResult    json.RawMessage `json:"toolUseResult"`
}

// Message is the message payload of user and assistant records.
type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Block is one element of a message content array.
type Block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
}

// Blocks decodes message content, which is either a string or a block array.
func (m *Message) Blocks() []Block {
	if m == nil {
		return nil
	}
	raw := bytes.TrimSpace(m.Content)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		return []Block{{Type: "text", Text: s}}
	}
	var bs []Block
	if json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	return bs
}

// IsString reports whether the message content is a plain string.
func (m *Message) IsString() bool {
	raw := bytes.TrimSpace(m.Content)
	return len(raw) > 0 && raw[0] == '"'
}

// PromptText returns the text of a real user prompt, or "" when the record is
// a tool result, an injected message, a sidechain turn or a compact summary.
func (r *Record) PromptText() string {
	if r.IsSidechain {
		return ""
	}
	return r.AgentPromptText()
}

// AgentPromptText is PromptText for records of a subagent transcript, whose
// turns are all flagged as sidechain.
func (r *Record) AgentPromptText() string {
	if r.Type != "user" || r.IsMeta || r.IsCompactSummary || r.Message == nil {
		return ""
	}
	var parts []string
	for _, b := range r.Message.Blocks() {
		switch b.Type {
		case "tool_result":
			return ""
		case "text":
			t := strings.TrimSpace(b.Text)
			if t == "" || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "[Request interrupted") {
				continue
			}
			parts = append(parts, t)
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n\n")
}

// MaxLine is the longest jsonl line that is read; a longer one is skipped and
// counted, as the secret scan does.
const MaxLine = 32 << 20

// ReadLines streams the non-empty lines of a file to fn, stopping early when
// fn returns false. A line longer than MaxLine is skipped. Only a regular file
// that is not a symlink is read, so a FIFO or a device never blocks or fills
// memory.
func ReadLines(path string, fn func(line []byte) bool) error {
	_, err := ReadLinesCounted(path, fn)
	return err
}

// ReadLinesCounted is ReadLines that also returns the number of lines skipped
// for exceeding MaxLine.
func ReadLinesCounted(path string, fn func(line []byte) bool) (tooLarge int, err error) {
	f, err := safeio.OpenRegular(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 256<<10)
	for {
		line, big, err := readBounded(br, MaxLine)
		switch {
		case big:
			tooLarge++
		case len(bytes.TrimSpace(line)) > 0 && !fn(line):
			return tooLarge, nil
		}
		if errors.Is(err, io.EOF) {
			return tooLarge, nil
		}
		if err != nil {
			return tooLarge, err
		}
	}
}

// readBounded returns the next line of br with its newline. A line longer than
// limit is consumed to its end and reported as big, with no content.
func readBounded(br *bufio.Reader, limit int) (line []byte, big bool, err error) {
	for {
		chunk, e := br.ReadSlice('\n')
		if !big {
			if len(line)+len(chunk) > limit {
				line, big = nil, true
			} else {
				line = append(line, chunk...)
			}
		}
		if !errors.Is(e, bufio.ErrBufferFull) {
			return line, big, e
		}
	}
}

// ReadRecords streams every decoded record of a jsonl file to fn. Malformed
// lines are skipped.
func ReadRecords(path string, fn func(line []byte, r *Record) bool) error {
	_, err := ReadRecordsCounted(path, fn)
	return err
}

// ReadRecordsCounted is ReadRecords that also returns the number of lines
// skipped for exceeding MaxLine.
func ReadRecordsCounted(path string, fn func(line []byte, r *Record) bool) (int, error) {
	return ReadLinesCounted(path, func(line []byte) bool {
		var r Record
		if json.Unmarshal(line, &r) != nil {
			return true
		}
		return fn(line, &r)
	})
}
