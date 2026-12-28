package keyproxy

import (
	"bytes"
	"io"
)

// ReplaceStream copies at most limit bytes of src to dst, replacing every from with to, and returns how many it read.
// It keeps the last len(from)-1 bytes of each chunk back, so an occurrence split across two reads is still found.
func ReplaceStream(dst io.Writer, src io.Reader, from, to []byte, limit int64) (int64, error) {
	buf := make([]byte, 64<<10)
	carry := 0
	var read int64
	src = io.LimitReader(src, limit)
	for {
		// Not io.ReadFull: it reports a source that was cut off the same way as one that ended.
		n := carry
		var rerr error
		for n < len(buf) && rerr == nil {
			var m int
			m, rerr = src.Read(buf[n:])
			n += m
			read += int64(m)
		}
		if rerr != nil && rerr != io.EOF {
			return read, rerr
		}
		data, eof := buf[:n], rerr == io.EOF
		i := 0
		for {
			j := bytes.Index(data[i:], from)
			if j < 0 {
				break
			}
			if _, err := dst.Write(data[i : i+j]); err != nil {
				return read, err
			}
			if _, err := dst.Write(to); err != nil {
				return read, err
			}
			i += j + len(from)
		}
		keep := 0
		if !eof {
			keep = min(len(from)-1, len(data)-i)
		}
		if _, err := dst.Write(data[i : len(data)-keep]); err != nil {
			return read, err
		}
		if eof {
			return read, nil
		}
		carry = copy(buf, data[len(data)-keep:])
	}
}
