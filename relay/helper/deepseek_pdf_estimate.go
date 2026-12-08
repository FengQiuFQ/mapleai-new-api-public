package helper

import "bytes"

// deepSeekPDFPageEstimate is a reservation estimate, never the settled page
// count. Like the reference implementation, it scans /Type /Page with bounded
// overlap and excludes /Pages and longer names. Compressed page objects fall
// back to the upload-size estimate.
type deepSeekPDFPageEstimate struct {
	tail  []byte
	pages int
}

func (s *deepSeekPDFPageEstimate) Write(data []byte) (int, error) {
	const windowSize = 32 << 10
	for remaining := data; len(remaining) > 0; {
		n := min(windowSize, len(remaining))
		s.tail = append(s.tail, remaining[:n]...)
		s.scan(max(0, len(s.tail)-512))
		remaining = remaining[n:]
	}
	return len(data), nil
}

func (s *deepSeekPDFPageEstimate) finish() { s.scan(len(s.tail)) }

func (s *deepSeekPDFPageEstimate) scan(safeEnd int) {
	data := s.tail
	for offset := 0; offset < safeEnd && s.pages < 1000; {
		index := bytes.Index(data[offset:], []byte("/Type"))
		if index < 0 || offset+index >= safeEnd {
			break
		}
		start := offset + index
		position := start + len("/Type")
		for position < len(data) && deepSeekPDFWhitespace(data[position]) {
			position++
		}
		end := position + len("/Page")
		if end <= len(data) && bytes.Equal(data[position:end], []byte("/Page")) && (end == len(data) || !deepSeekPDFNameCharacter(data[end])) {
			s.pages++
		}
		offset = start + len("/Type")
	}
	copy(s.tail, s.tail[safeEnd:])
	s.tail = s.tail[:len(s.tail)-safeEnd]
}

func deepSeekPDFWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == 0
}

func deepSeekPDFNameCharacter(b byte) bool {
	if deepSeekPDFWhitespace(b) {
		return false
	}
	return !bytes.ContainsRune([]byte("/<>[](){}%"), rune(b))
}
