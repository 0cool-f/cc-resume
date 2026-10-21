package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Subagent is one agent-<id>.jsonl transcript stored under a session.
type Subagent struct {
	ID          string // file name without the agent- prefix and extension
	Path        string
	Type        string // subagent_type of the Agent call, e.g. "Explore"
	Name        string
	Description string
	ToolUseID   string // id of the parent's Agent/Task tool_use
	IsFork      bool
	Size        int64
}

// Label is the short name of the subagent for titles and breadcrumbs.
func (a Subagent) Label() string {
	switch {
	case a.Name != "":
		return a.Name
	case a.Type != "":
		return a.Type
	}
	return "agent-" + shortID(a.ID)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

type agentMeta struct {
	AgentType   string `json:"agentType"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ToolUseID   string `json:"toolUseId"`
	IsFork      bool   `json:"isFork"`
}

// ListSubagents returns the subagent transcripts of a session, oldest file
// first. Name, type and description come from the agent-<id>.meta.json file
// next to each transcript; agents without one are matched to the parent's
// Agent/Task calls through the agentId of the parent's tool results.
func ListSubagents(s Session) []Subagent {
	dir := filepath.Join(filepath.Dir(s.JSONLPath), s.ID, "subagents")
	files := matchingPaths(dir, "agent-*.jsonl")
	if len(files) == 0 {
		return nil
	}
	type stamped struct {
		a Subagent
		t int64
	}
	var list []stamped
	needParent := false
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".jsonl")
		a := Subagent{ID: strings.TrimPrefix(base, "agent-"), Path: f}
		var mt int64
		if st, err := os.Stat(f); err == nil {
			a.Size, mt = st.Size(), st.ModTime().UnixNano()
		}
		if b, err := readRegular(strings.TrimSuffix(f, ".jsonl")+".meta.json", maxSmallJSON); err == nil {
			var m agentMeta
			if json.Unmarshal(b, &m) == nil {
				a.Type, a.Name, a.Description, a.ToolUseID, a.IsFork = m.AgentType, m.Name, m.Description, m.ToolUseID, m.IsFork
			}
		}
		if a.Description == "" && a.Type == "" {
			needParent = true
		}
		list = append(list, stamped{a, mt})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].t != list[j].t {
			return list[i].t < list[j].t
		}
		return list[i].a.ID < list[j].a.ID
	})
	out := make([]Subagent, len(list))
	for i := range list {
		out[i] = list[i].a
	}
	if needParent {
		fillFromParent(s, out)
	}
	for i := range out {
		a := &out[i]
		a.Type, a.Name, a.Description = cleanLine(a.Type), cleanLine(a.Name), cleanLine(a.Description)
	}
	return out
}

// fillFromParent completes subagents lacking metadata from the parent
// transcript: the tool_result of an Agent call carries the agentId in its
// toolUseResult, and the tool_use with the same id carries the description.
func fillFromParent(s Session, agents []Subagent) {
	type call struct{ typ, name, desc string }
	calls := map[string]call{}   // tool_use id -> input
	byAgent := map[string]call{} // agent id -> input of the call that spawned it
	_ = ReadRecords(s.JSONLPath, func(_ []byte, r *Record) bool {
		if r.Message == nil {
			return true
		}
		for _, b := range r.Message.Blocks() {
			switch {
			case r.Type == "assistant" && b.Type == "tool_use" && (b.Name == "Agent" || b.Name == "Task"):
				var in struct {
					Description  string `json:"description"`
					SubagentType string `json:"subagent_type"`
					Name         string `json:"name"`
				}
				if json.Unmarshal(b.Input, &in) == nil {
					calls[b.ID] = call{in.SubagentType, in.Name, in.Description}
				}
			case r.Type == "user" && b.Type == "tool_result" && len(r.ToolUseResult) > 0:
				var res struct {
					AgentID string `json:"agentId"`
				}
				if json.Unmarshal(r.ToolUseResult, &res) == nil && res.AgentID != "" {
					if c, ok := calls[b.ToolUseID]; ok {
						byAgent[res.AgentID] = c
					}
				}
			}
		}
		return true
	})
	for i := range agents {
		a := &agents[i]
		c, ok := calls[a.ToolUseID]
		if !ok {
			c, ok = byAgent[a.ID]
		}
		if !ok {
			continue
		}
		if a.Type == "" {
			a.Type = c.typ
		}
		if a.Name == "" {
			a.Name = c.name
		}
		if a.Description == "" {
			a.Description = c.desc
		}
	}
}
