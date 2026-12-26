package recovery

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"strconv"
)

// A frame is its length, a nonce, the encrypted payload and a tag.
const (
	frameHeader   = 4
	frameNonce    = 12
	frameOverhead = frameHeader + frameNonce + 16
)

const (
	saltSize  = 32
	keyRounds = 600_000
)

type key struct {
	block cipher.Block
	aead  cipher.AEAD
}

// Without a password the key is no secret, and sealing only finds damage.
func newKey(password string, salt []byte) (*key, error) {
	const size = 32
	var secret []byte
	var err error
	if password == "" {
		secret, err = hkdf.Key(sha256.New, salt, nil, "dpdf recovery", size)
	} else {
		secret, err = pbkdf2.Key(sha256.New, password, salt, keyRounds, size)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &key{block, aead}, nil
}

// place says where a frame belongs, so it opens nowhere else.
func place(file string, number int) string { return file + ":" + strconv.Itoa(number) }

func (k *key) seal(payload []byte, place string) []byte {
	frame := make([]byte, frameHeader, frameOverhead+len(payload))
	binary.BigEndian.PutUint32(frame, uint32(frameOverhead-frameHeader+len(payload)))
	return k.aead.Seal(frame, nil, payload, []byte(place))
}

// open takes the frame at the start of data. The size is 0 when there is no whole one.
func (k *key) open(data []byte, place string) (payload []byte, size int, ok bool) {
	size = frameSize(data)
	if size == 0 {
		return nil, 0, false
	}
	payload, err := k.aead.Open(nil, nil, data[frameHeader:size], []byte(place))
	return payload, size, err == nil
}

func frameSize(data []byte) int {
	if len(data) < frameOverhead {
		return 0
	}
	length := int64(binary.BigEndian.Uint32(data))
	if length < frameOverhead-frameHeader || length > maxFrame-frameHeader || length > int64(len(data)-frameHeader) {
		return 0
	}
	return frameHeader + int(length)
}

// entryStart and the first digit of the version begin every entry in the log. Together they fill exactly one block of the
// cipher.
const entryStart = `{"record":{"v":`

func startsEntry(block []byte) bool {
	digit := block[len(entryStart)]
	return string(block[:len(entryStart)]) == entryStart && digit >= '1' && digit <= '9'
}

// hasEntry looks for the start of an entry at every byte, since a damaged length hides where the next frame is.
// Decrypting one block is enough to know it and keeps the search fast.
func (k *key) hasEntry(data []byte) bool {
	// GCM encrypts the first block of a payload with the nonce followed by the number 2.
	var counter, start [aes.BlockSize]byte
	counter[len(counter)-1] = 2
	const payload = frameHeader + frameNonce
	for ; len(data) >= frameOverhead+len(start); data = data[1:] {
		if frameSize(data) < frameOverhead+len(start) {
			continue
		}
		copy(counter[:], data[frameHeader:payload])
		k.block.Encrypt(start[:], counter[:])
		subtle.XORBytes(start[:], start[:], data[payload:payload+len(start)])
		if startsEntry(start[:]) {
			return true
		}
	}
	return false
}

// torn says whether data, which doesn't start with the frame of this number, is only what a write that never finished
// left behind. It isn't when a whole frame is in it, at the wrong place or after some damage.
func (k *key) torn(data []byte, number int) bool {
	if len(data) > 0 && k.hasEntry(data[1:]) {
		return false
	}
	const mostWork = 1 << 30
	for other, work := number+1, 0; other < number+maxFrames && work < mostWork; other++ {
		_, size, ok := k.open(data, place(logFile, other%maxFrames))
		if ok {
			return false
		}
		if size == 0 {
			break
		}
		work += size
	}
	return true
}
