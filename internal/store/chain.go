package store

import "slices"

import "sort"

// LinkKind says how a session relates to the one it is linked with.
type LinkKind int

const (
	LinkContinuedIn   LinkKind = iota // the session continues in Link.ID
	LinkContinuedFrom                 // Link.ID continues in the session
	LinkForkedFrom                    // the session carries a fork-context-ref to Link.ID
	LinkForkedInto                    // Link.ID carries a fork-context-ref to the session
)

func (k LinkKind) String() string {
	return [...]string{"continued in", "continued from", "forked from", "forked into"}[k]
}

// Link is one chain relation of a session.
type Link struct {
	Kind   LinkKind
	ID     string
	Title  string // title of the linked session when it is known
	Found  bool   // the linked session exists in the scanned list
	Status Status // marker of the linked session when it is found
}

// ChainLinks returns the forward links recorded in s and the reverse links
// found in the other sessions of all.
func ChainLinks(all []Session, s Session) []Link {
	byID := make(map[string]*Session, len(all))
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	var out []Link
	seen := map[[2]any]bool{}
	add := func(k LinkKind, id string) {
		if id == "" || id == s.ID || seen[[2]any{k, id}] {
			return
		}
		seen[[2]any{k, id}] = true
		l := Link{Kind: k, ID: id}
		if o := byID[id]; o != nil {
			l.Title, l.Found, l.Status = o.Title, true, o.Status()
		}
		out = append(out, l)
	}
	for _, id := range s.ContinuedIn {
		add(LinkContinuedIn, id)
	}
	for _, id := range s.ForkOf {
		add(LinkForkedFrom, id)
	}
	var rev []Link
	for i := range all {
		o := &all[i]
		for _, id := range o.ContinuedIn {
			if id == s.ID {
				rev = append(rev, Link{Kind: LinkContinuedFrom, ID: o.ID, Title: o.Title, Found: true, Status: o.Status()})
			}
		}
		for _, id := range o.ForkOf {
			if id == s.ID {
				rev = append(rev, Link{Kind: LinkForkedInto, ID: o.ID, Title: o.Title, Found: true, Status: o.Status()})
			}
		}
	}
	sort.SliceStable(rev, func(i, j int) bool { return rev[i].ID < rev[j].ID })
	for _, l := range rev {
		add(l.Kind, l.ID)
		if n := len(out); n > 0 && out[n-1].ID == l.ID && out[n-1].Kind == l.Kind {
			out[n-1].Title, out[n-1].Found, out[n-1].Status = l.Title, true, l.Status
		}
	}
	return out
}

func appendUnique(list []string, id string) []string {
	if id == "" {
		return list
	}
	if slices.Contains(list, id) {
		return list
	}
	return append(list, id)
}
