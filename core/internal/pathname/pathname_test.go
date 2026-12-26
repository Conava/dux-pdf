package pathname

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The interface's own conversion is tested against the same spellings.
// shown is the address as Qt writes it.
var spellings = []struct{ path, text, shown string }{
	{"/x/ä b%41#?.pdf", "/x/ä b%41#?.pdf", "file:///x/ä b%2541%23%3F.pdf"},
	{"/x/caf%E9.pdf", "/x/caf%E9.pdf", "file:///x/caf%25E9.pdf"},
	{"/x/caf\xe9.pdf", "file:///x/caf%E9.pdf", "file:///x/caf%E9.pdf"},
	{"/x/caf\xe9 é%41#.pdf", "file:///x/caf%E9%20%C3%A9%2541%23.pdf", "file:///x/caf%E9 é%2541%23.pdf"},
	{"/b\xff/a;b.pdf", "file:///b%FF/a%3Bb.pdf", "file:///b%FF/a;b.pdf"},
}

func TestEveryPathHasOneSpelling(t *testing.T) {
	for _, s := range spellings {
		assert.Equal(t, s.text, Text(s.path))
		path, err := FromAddress(s.shown)
		require.NoError(t, err, s.shown)
		assert.Equal(t, s.path, path)
	}
}

func TestEveryPathSurvivesTheWayThereAndBack(t *testing.T) {
	valid := []string{
		"/x/caf%E9.pdf", "/x/caf%25E9.pdf", "/x/caf\uFFFD.pdf",
		"/", "/x/a b.pdf", "/x/ä.pdf", "/x/100%.pdf", "/x/a%2Fb.pdf", "/x/a#b.pdf", "/x/a?b.pdf", "/x/a+b&c;d.pdf", "/x/a\nb.pdf", "/file:/x.pdf",
	}
	invalid := []string{
		"/x/caf\xe9.pdf", "/x/caf\xe8.pdf",
		"/b\xff/a b#c?d%E9+e\nf.pdf",
		"/x/\xed\xa0\x80.pdf", // half of a UTF-16 pair
		"/l/../b\xe9.pdf", "/a//b\xe9.pdf", "//b\xe9.pdf", "/b\xe9/",
	}
	for _, s := range spellings {
		if s.path == s.text {
			valid = append(valid, s.path)
		} else {
			invalid = append(invalid, s.path)
		}
	}
	for _, path := range valid {
		assert.Equal(t, path, Text(path), "a readable path isn't touched")
	}

	for _, path := range append(valid, invalid...) {
		back, err := Parse(Text(path))
		require.NoError(t, err, "%q", path)
		assert.Equal(t, path, back)

		back, err = FromAddress(Address(path))
		require.NoError(t, err, "%q", path)
		assert.Equal(t, filepath.Clean(path), back)

		for name, codec := range map[string]struct {
			marshal   func(any) ([]byte, error)
			unmarshal func([]byte, any) error
		}{
			"v1": {json.Marshal, json.Unmarshal},
			"v2": {
				func(v any) ([]byte, error) { return jsonv2.Marshal(v) },
				func(data []byte, v any) error { return jsonv2.Unmarshal(data, v) },
			},
		} {
			type stored struct {
				Path Path `json:"path"`
			}
			data, err := codec.marshal(stored{Path(path)})
			require.NoError(t, err, "%s %q", name, path)
			plain, err := codec.marshal(map[string]string{"path": Text(path)})
			require.NoError(t, err)
			assert.Equal(t, string(plain), string(data), name)
			var read stored
			require.NoError(t, codec.unmarshal(data, &read), "%s %s", name, data)
			assert.Equal(t, path, string(read.Path), name)
		}
	}
}

func TestAStoredPathThroughALinkStillReachesTheSameFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "sub"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(dir, "real", "sub"), filepath.Join(dir, "link")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "real", "b\xe9.pdf"), []byte("meant"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b\xe9.pdf"), []byte("other"), 0o600))

	data, err := json.Marshal(Path(dir + "/link/../b\xe9.pdf"))
	require.NoError(t, err)
	var read Path
	require.NoError(t, json.Unmarshal(data, &read))

	content, err := os.ReadFile(string(read))
	require.NoError(t, err)
	assert.Equal(t, "meant", string(content))
}

func TestPunctuationIsEscapedAsGLibDoes(t *testing.T) {
	assert.Equal(t, "file:///!%22%23$%25&'()*+,-.:%3B%3C=%3E%3F@%5B%5C%5D%5E_%60%7B%7C%7D~%E9",
		Address("/!\"#$%&'()*+,-.:;<=>?@[\\]^_`{|}~\xe9"))
}

func TestTextThatIsNoAddressStaysAsItIs(t *testing.T) {
	for _, text := range []string{"", "a.pdf", "../a%20b.pdf", "/x/../a.pdf", "file:/a.pdf", "https://example.org/a.pdf"} {
		path, err := Parse(text)
		require.NoError(t, err)
		assert.Equal(t, text, path)
	}
}

func TestAnAddressIsCleaned(t *testing.T) {
	for _, address := range []string{"file:///x/a%20b.pdf", "file://localhost/x/a%20b.pdf", "file:///x/y/..//./a b.pdf"} {
		path, err := FromAddress(address)
		require.NoError(t, err, address)
		assert.Equal(t, "/x/a b.pdf", path)
	}
}

func TestAnAddressThatNamesNoLocalFileIsRefused(t *testing.T) {
	for _, address := range []string{
		"file:///tmp/a#b.pdf", "file:///tmp/a?b.pdf", "file:///tmp/a#", "file:///tmp/a?",
		"file:///a%00", "file:///%zz", "file:///a%", "file:///a%E",
		"file:///a%2Fb.pdf", "file:///a%2fb.pdf",
		"file://server/a", "file://", "file://localhost",
		"file://user@/a", "file://user@localhost/a", "file://@/a",
	} {
		_, err := FromAddress(address)
		assert.Error(t, err, address)
		_, err = Parse(address)
		assert.Error(t, err, address)
		read := Path("/before")
		assert.Error(t, read.UnmarshalText([]byte(address)), address)
		assert.Equal(t, Path("/before"), read)
	}
	for _, address := range []string{"", "/a.pdf", "file:a.pdf", "https://localhost/a.pdf"} {
		_, err := FromAddress(address)
		assert.Error(t, err, address)
	}
}

// Its address would start with a host: localhost/caf\xe9.pdf would come back as /caf\xe9.pdf.
func TestARelativePathIsNotStoredAsAnotherFile(t *testing.T) {
	for _, path := range []Path{"localhost/caf\xe9.pdf", "caf\xe9.pdf", "file:///a.pdf"} {
		_, err := json.Marshal(path)
		assert.Error(t, err, "%q", path)
	}
	for _, path := range []Path{"", "a.pdf"} {
		text, err := path.MarshalText()
		require.NoError(t, err)
		assert.Equal(t, string(path), string(text))
	}
}
