// Package pathname writes file paths as text that JSON can carry. A file name
// can hold bytes that are not valid UTF-8, and JSON would replace them.
package pathname

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const scheme = "file://"

// Path is a raw path that is stored in JSON as its Text.
// Not for map keys: encoding/json writes those without MarshalText.
type Path string

func (p Path) MarshalText() ([]byte, error) {
	text := Text(string(p))
	if strings.HasPrefix(text, scheme) && !filepath.IsAbs(string(p)) {
		return nil, fmt.Errorf("not an absolute path: %q", string(p))
	}
	return []byte(text), nil
}

func (p *Path) UnmarshalText(text []byte) error {
	path, err := Parse(string(text))
	if err != nil {
		return err
	}
	*p = Path(path)
	return nil
}

// Text returns an absolute path as it is, or its address when it isn't valid UTF-8.
func Text(path string) string {
	if utf8.ValidString(path) {
		return path
	}
	return Address(path)
}

// Parse is the exact inverse of Text. It doesn't clean the path, because a/link/..
// is not always a. Anything but an address comes back unchanged.
func Parse(text string) (string, error) {
	if !strings.HasPrefix(text, scheme) {
		return text, nil
	}
	return decode(text)
}

const kept = "!$&'()*+,-./:=@_~"

// Address escapes as GLib does, so GTK applications find the same entry in the recent files.
func Address(path string) string {
	var out strings.Builder
	out.WriteString(scheme)
	for _, b := range []byte(path) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', strings.IndexByte(kept, b) >= 0:
			out.WriteByte(b)
		default:
			fmt.Fprintf(&out, "%%%02X", b)
		}
	}
	return out.String()
}

// FromAddress returns the cleaned path of any address of a local file.
func FromAddress(address string) (string, error) {
	path, err := decode(address)
	if err != nil {
		return "", err
	}
	return filepath.Clean(path), nil
}

var errAddress = errors.New("not the address of a local file")

// decode refuses what doesn't name exactly one file here. A bare ? or # would
// cut the path off, and an escaped slash can't be part of a name.
func decode(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "file" || u.User != nil || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
		return "", errAddress
	}
	if strings.ContainsAny(address, "?#") || strings.Contains(address, "%2F") || strings.Contains(address, "%2f") ||
		strings.Contains(u.Path, "\x00") {
		return "", errAddress
	}
	return u.Path, nil
}
