// Package export writes sessions as Markdown or self-contained HTML with
// every detected secret masked.
package export

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cc-resume/internal/datefmt"
	"cc-resume/internal/secrets"
	"cc-resume/internal/store"
	"cc-resume/internal/textsafe"
	"cc-resume/internal/transcript"
)

// Format is an output format.
type Format string

const (
	Markdown Format = "md"
	HTML     Format = "html"
)

// Options controls an export.
type Options struct {
	Format    Format
	Tools     bool             // include tool call details
	Subagents bool             // include the subagent transcripts
	Dir       string           // output directory for Write
	Now       func() time.Time // clock for the export stamp; defaults to time.Now
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// agentDoc is a subagent with its loaded transcript.
type agentDoc struct {
	store.Subagent
	items []transcript.Item
}

type document struct {
	s      store.Session
	items  []transcript.Item
	agents []agentDoc
	opt    Options
}

func load(s store.Session, opt Options) (*document, error) {
	items, err := transcript.Load(s.JSONLPath)
	if err != nil {
		return nil, err
	}
	d := &document{s: s, items: items, opt: opt}
	if opt.Subagents {
		for _, a := range store.ListSubagents(s) {
			its, err := transcript.LoadAgent(a.Path)
			if err != nil || len(its) == 0 {
				continue
			}
			d.agents = append(d.agents, agentDoc{a, its})
		}
	}
	return d, nil
}

// Build returns the exported document of a session.
func Build(s store.Session, opt Options) ([]byte, error) {
	d, err := load(s, opt)
	if err != nil {
		return nil, err
	}
	switch opt.Format {
	case Markdown:
		return d.markdown(), nil
	case HTML:
		return d.html()
	}
	return nil, fmt.Errorf("unknown export format %q", opt.Format)
}

// Write exports a session into opt.Dir and returns the new file's path. An
// existing file is never overwritten; a numeric suffix is added instead.
func Write(s store.Session, opt Options) (string, error) {
	data, err := Build(s, opt)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(opt.Dir, 0o755); err != nil {
		return "", err
	}
	name := Filename(s, opt.Format)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		path := filepath.Join(opt.Dir, cand)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			_ = os.Remove(path)
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
		return path, nil
	}
	return "", errors.New("no free export file name")
}

// Filename is <date>-<slug of the masked title>-<id8>.<ext>.
func Filename(s store.Session, f Format) string {
	t := s.Started
	if t.IsZero() {
		t = s.LastActive
	}
	id := s.ID
	if len(id) > 8 {
		id = id[:8]
	}
	return fmt.Sprintf("%s-%s-%s.%s", t.Local().Format("2006-01-02"), Slug(clean(s.Title)), id, f)
}

// Slug reduces a title to lowercase ASCII words joined by dashes.
func Slug(title string) string {
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if out == "" {
		return "session"
	}
	return out
}

var sentinels = strings.NewReplacer(secrets.MarkOpen, "", secrets.MarkClose, "")

// clean strips terminal control characters, then masks the secrets of the text
// and drops the highlight sentinels; the strip comes first so a value split by
// a control character is masked.
func clean(s string) string { return sentinels.Replace(secrets.Redact(textsafe.Strip(s))) }

// strip drops the highlight sentinels and the control characters of already
// redacted text.
func strip(s string) string { return textsafe.Strip(sentinels.Replace(s)) }

// tooLargeNote is the sentence that says how many lines were left out.
func tooLargeNote(n string) string {
	return n + " lines were too large to read and are missing from this export"
}

// meta lists the label/value pairs of the document header; values are masked.
func (d *document) meta() [][2]string {
	s := d.s
	var m [][2]string
	add := func(k, v string) {
		if v != "" {
			m = append(m, [2]string{k, clean(v)})
		}
	}
	add("Session", s.ID)
	add("Project", s.Cwd)
	add("Branch", s.GitBranch)
	if s.Version != "" {
		add("Claude Code", "v"+s.Version)
	}
	if !s.Started.IsZero() {
		add("Started", datefmt.Full(s.Started))
	}
	add("Last active", datefmt.Full(s.LastActive))
	add("Messages", fmt.Sprint(s.Messages))
	if s.CostUSD > 0 {
		add("Cost", fmt.Sprintf("$%.2f", s.CostUSD))
	}
	add("PR", s.PR)
	if s.Subagents > 0 {
		add("Subagents", fmt.Sprint(s.Subagents))
	}
	add("Exported", datefmt.Full(d.opt.now()))
	return m
}

func agentTitle(a store.Subagent) string {
	t := a.Label()
	if a.Description != "" && a.Description != t {
		t += " — " + a.Description
	}
	return t
}
