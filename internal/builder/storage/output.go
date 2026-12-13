package storage

import (
	"io"
	"os"
	"unicode/utf8"
)

const (
	// DefaultMaxCompilerOutputSize is the default maximum byte budget for captured or cached
	// compiler diagnostic output, including CompilerOutputTruncatedMarker.
	DefaultMaxCompilerOutputSize = 64 * 1024

	// CompilerOutputTruncatedMarker is appended when compiler output exceeds the configured limit.
	CompilerOutputTruncatedMarker = "\n... (output truncated)"
)

// ResolveMaxCompilerOutputSize returns limit when positive, or DefaultMaxCompilerOutputSize otherwise.
func ResolveMaxCompilerOutputSize(limit int) int {
	if limit <= 0 {
		return DefaultMaxCompilerOutputSize
	}
	return limit
}

// BoundedBuffer captures up to maxSize bytes while draining and discarding
// any further writes so child processes never block on a full pipe.
type BoundedBuffer struct {
	buf       []byte
	maxSize   int
	truncated bool
}

// NewBoundedBuffer creates a BoundedBuffer capped at maxSize bytes.
func NewBoundedBuffer(maxSize int) *BoundedBuffer {
	if maxSize < 0 {
		maxSize = 0
	}
	return &BoundedBuffer{
		maxSize: maxSize,
	}
}

// Write implements io.Writer. It always returns len(p), nil.
func (b *BoundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}

	if b.truncated {
		return n, nil
	}

	remaining := b.maxSize - len(b.buf)
	if n <= remaining {
		b.buf = append(b.buf, p...)
		return n, nil
	}

	if remaining > 0 {
		b.buf = append(b.buf, p[:remaining]...)
	}
	b.truncated = true
	return n, nil
}

// Truncated reports whether written data exceeded the buffer limit.
func (b *BoundedBuffer) Truncated() bool {
	return b.truncated
}

// Bytes returns the captured output, truncated within maxSize (including the
// truncation marker) if writes exceeded the limit.
func (b *BoundedBuffer) Bytes() []byte {
	if !b.truncated {
		out := make([]byte, len(b.buf))
		copy(out, b.buf)
		return out
	}

	return TruncateCompilerOutput(b.buf, b.maxSize)
}

// String implements fmt.Stringer.
func (b *BoundedBuffer) String() string {
	return string(b.Bytes())
}

// TruncateCompilerOutput truncates data to fit within limit bytes including
// CompilerOutputTruncatedMarker, avoiding splitting a UTF-8 sequence.
func TruncateCompilerOutput(data []byte, limit int) []byte {
	if limit <= 0 {
		return nil
	}

	marker := []byte(CompilerOutputTruncatedMarker)
	if limit <= len(marker) {
		out := make([]byte, limit)
		copy(out, marker[:limit])
		return out
	}

	prefixMax := limit - len(marker)
	prefix := data
	if len(prefix) > prefixMax {
		prefix = prefix[:prefixMax]
	}
	prefix = trimIncompleteUTF8(prefix)

	out := make([]byte, 0, len(prefix)+len(marker))
	out = append(out, prefix...)
	out = append(out, marker...)
	return out
}

func trimIncompleteUTF8(b []byte) []byte {
	for i := 1; i <= utf8.UTFMax && i <= len(b); i++ {
		tail := b[len(b)-i:]
		if utf8.RuneStart(tail[0]) {
			r, size := utf8.DecodeRune(tail)
			if r == utf8.RuneError && size == 1 && !utf8.FullRune(tail) {
				return b[:len(b)-i]
			}
			break
		}
	}
	return b
}

func readBoundedFile(path string, limit int) ([]byte, bool, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, false, err
	}

	if len(data) > limit {
		return TruncateCompilerOutput(data, limit), true, nil
	}

	return data, true, nil
}
