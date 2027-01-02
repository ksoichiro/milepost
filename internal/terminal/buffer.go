// Package terminal passes what is typed and printed between a browser and the
// host of a terminal (docs/superpowers/specs/2027-01-02-milepost-terminal-design.md).
// It is kept in memory only, since it can hold secrets.
package terminal

// BufferSize is how much output of a terminal is kept for a browser that
// connects again.
const BufferSize = 256 << 10

// Buffer holds the last BufferSize bytes of output. Offsets count from the
// first byte the shell ever printed.
type Buffer struct {
	start int64
	data  []byte
}

// End is the offset after the last byte.
func (b *Buffer) End() int64 { return b.start + int64(len(b.data)) }

// Put adds data that starts at offset. Bytes that are already there are
// skipped. A gap drops what was before it.
func (b *Buffer) Put(offset int64, data []byte) {
	if skip := b.End() - offset; skip > 0 {
		if skip >= int64(len(data)) {
			return
		}
		data = data[skip:]
	} else if skip < 0 {
		b.start, b.data = offset, nil
	}
	b.data = append(b.data, data...)
	if over := len(b.data) - BufferSize; over > 0 {
		b.start += int64(over)
		// Copied, so the array does not keep growing behind the slice.
		b.data = append(make([]byte, 0, BufferSize+(64<<10)), b.data[over:]...)
	}
}

// From returns up to limit bytes from offset on, and the offset they really
// start at, which is later when the earlier ones are gone.
func (b *Buffer) From(offset int64, limit int) (int64, []byte) {
	offset = max(offset, b.start)
	if offset >= b.End() {
		return offset, nil
	}
	data := b.data[offset-b.start:]
	return offset, append([]byte(nil), data[:min(limit, len(data))]...)
}
