package harness

import (
	"slices"

	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// Keyed is one settled transcript entry plus the harness record id it came
// from. One record can map onto several entries (a user line carrying both a
// tool result and a prompt), so a cursor names the record, not the entry.
type Keyed struct {
	ID    string
	Entry protocol.TranscriptEntry
}

// PageEntries slices a transcript back from the cursor: the entries strictly
// older than before, at most limit of them, and the cursor for the page before
// that. The harnesses keep one file per thread in memory whole, so paging is a
// slice; a cursor that is no longer present answers an empty page.
func PageEntries(entries []Keyed, before string, limit int) protocol.TranscriptPage {
	empty := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}
	end := len(entries)
	if before != "" {
		end = slices.IndexFunc(entries, func(k Keyed) bool { return k.ID == before })
		if end < 0 {
			return empty
		}
	}
	start := max(end-limit, 0)
	page := protocol.TranscriptPage{Entries: make([]protocol.TranscriptEntry, 0, end-start)}
	for _, k := range entries[start:end] {
		page.Entries = append(page.Entries, k.Entry)
	}
	if start > 0 {
		cursor := entries[start].ID
		page.NextCursor = &cursor
	}
	return page
}
