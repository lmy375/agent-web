package harness

import (
	"bufio"
	"io"
	"os"
	"slices"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Keyed is one settled transcript entry plus the harness record id it came
// from. One record can map onto several entries (a user line carrying both a
// tool result and a prompt), so a cursor names the record, not the entry.
type Keyed struct {
	ID    string
	Entry protocol.TranscriptEntry
}

// OpenTranscript opens a harness transcript file. A missing file is a thread
// that has not spoken yet: the returned file is nil and the error is nil.
func OpenTranscript(path, label string) (*os.File, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "cannot read %s: %v", label, err)
	}
	return file, nil
}

// ScanLines feeds every line of r to visit, with scanner buffers grown up to
// maxLine. A read failure is reported under label.
func ScanLines(r io.Reader, label string, maxLine int, visit func(line []byte)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLine)
	for scanner.Scan() {
		visit(scanner.Bytes())
	}
	if err := scanner.Err(); err != nil {
		return protocol.Errorf(protocol.CodeInternal, "cannot read %s: %v", label, err)
	}
	return nil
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
