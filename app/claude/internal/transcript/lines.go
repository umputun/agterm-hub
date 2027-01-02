package transcript

import (
	"bufio"
	"errors"
	"io"
)

// eachLine calls fn for every line of r, with its newline, and for a last one that has none. The line is only good
// during the call. It holds no more than the longest line in memory.
func eachLine(r io.Reader, fn func(line []byte) error) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var long []byte
	for {
		line, err := br.ReadSlice('\n')
		if len(long) > 0 || errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, line...)
			line = long
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		over := errors.Is(err, io.EOF)
		if err != nil && !over {
			return err //nolint:wrapcheck // the caller knows the file
		}
		if len(line) > 0 {
			if fnErr := fn(line); fnErr != nil {
				return fnErr
			}
		}
		if over {
			return nil
		}
		long = long[:0]
	}
}
