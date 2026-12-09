package keyproxy

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
)

// maxKey bounds the key line: provider API keys are well under 1 KiB, a ChatGPT access token (a JWT) is a few KiB.
const maxKey = 8192

// ReadKey reads the key from the first line of r (a final newline is optional at end of input) and checks it. Its
// errors never contain the key. The rest of r is left unread, so the caller can wait for its end.
func ReadKey(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		b, err := r.ReadByte()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("reading the key from stdin: %w", err)
		}
		if b == '\n' {
			break
		}
		if len(line) == maxKey {
			return "", fmt.Errorf("the key on stdin is longer than %d bytes", maxKey)
		}
		line = append(line, b)
	}
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	key := string(line)
	return key, CheckKey(key)
}

// CheckKey refuses an empty key and one holding a character outside A-Z a-z 0-9 . _ - ~ + / = (design §3.3): every
// provider key format fits that set, and nothing else can end up in a header.
func CheckKey(key string) error {
	if key == "" {
		return errors.New("no key on stdin")
	}
	for i := range len(key) {
		if !keyChar(key[i]) {
			return fmt.Errorf("the key holds a character outside A-Za-z0-9._-~+/= (at byte %d)", i)
		}
	}
	return nil
}

// maxBearer bounds an OAuth token emu stores and sends.
const maxBearer = 8192

// CheckBearer refuses an empty OAuth token, one longer than 8192 bytes, and one holding a byte outside visible ASCII
// or a quote or backslash. Authorization servers issue tokens outside CheckKey's set (Linear's hold ':'), and a header
// value, the gateway's token line and the token store carry any visible ASCII but space; the quote and backslash stay
// out so no quoting layer has to escape a token. The error names the byte's position, never the token.
func CheckBearer(tok string) error {
	switch {
	case tok == "":
		return errors.New("the token is empty")
	case len(tok) > maxBearer:
		return fmt.Errorf("the token is %d bytes, over %d", len(tok), maxBearer)
	}
	for i := range len(tok) {
		if c := tok[i]; c < 0x21 || c > 0x7e || c == '"' || c == '\\' {
			return fmt.Errorf("the token holds a space, control, non-ASCII, quote or backslash byte (at byte %d)", i)
		}
	}
	return nil
}

func keyChar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	switch c {
	case '.', '_', '-', '~', '+', '/', '=':
		return true
	}
	return false
}

// EgressProxy is the HTTP proxy every request leaves through: HTTPS_PROXY (or https_proxy), required, because the
// forwarder must not reach the provider any other way.
func EgressProxy(getenv func(string) string) (*url.URL, error) {
	v := getenv("HTTPS_PROXY")
	if v == "" {
		v = getenv("https_proxy")
	}
	if v == "" {
		return nil, errors.New("HTTPS_PROXY is not set; the forwarder egresses only through the proxy")
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("HTTPS_PROXY %q is not an http:// or https:// proxy URL", v)
	}
	return u, nil
}
