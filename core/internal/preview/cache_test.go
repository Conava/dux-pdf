package preview

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheFolderDropsThePicturesUsedLongestAgo(t *testing.T) {
	cache := NewFolderCache(t.TempDir(), 25)
	key := func(path string, modified int64) Key {
		return Key{Path: path, Size: 1, Modified: modified, Height: 100}
	}
	put := func(k Key) Picture {
		p, err := cache.Put(k, make([]byte, 10), 1, 1)
		require.NoError(t, err)
		return p
	}
	a, b := put(key("/a", 1)), put(key("/b", 1))
	_, ok := cache.Get(key("/a", 1))
	require.True(t, ok)
	_, ok = cache.Get(key("/a", 2))
	assert.False(t, ok, "another version of the file")

	c := put(key("/c", 1))

	assert.FileExists(t, a.File, "used a moment ago")
	assert.NoFileExists(t, b.File)
	assert.FileExists(t, c.File)

	cache.Remove("/a")
	assert.NoFileExists(t, a.File)
	_, ok = cache.Get(key("/a", 1))
	assert.False(t, ok)
}
