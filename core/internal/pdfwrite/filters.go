package pdfwrite

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	scanStep = 1 << 20
	// What is unpacked in total to find shared lists, on top of a share of the file.
	fewSearched = 256 << 20
)

// checkFilters fails when streams share long lists of filters, since pdfcpu copies such a list for each of them. The
// dictionary of a stream is never packed or encrypted, so every reference stands in the file as it is.
func (t *table) checkFilters(data source, header int64) error {
	uses, err := t.filterUses(data)
	if err != nil {
		return err
	}
	lists := &lists{data: data, table: t, header: header, streams: map[int64]*objectStream{}, left: fewSearched + 8*data.Size()}
	most := fewElements + data.Size()
	var total int64
	for number, count := range uses {
		if count < 2 {
			continue
		}
		length, err := lists.length(number, most/int64(count)+1)
		if err != nil {
			return err
		}
		if total += int64(count) * length; total > most {
			return fmt.Errorf("%w: its streams share a long list of filters", ErrTooLarge)
		}
	}
	return nil
}

// filterUses counts the references that follow a key named Filter, for each object they lead to.
func (t *table) filterUses(data source) (map[int]int, error) {
	uses := map[int]int{}
	// Comments can lead from each of many keys to the same end.
	walk := scanStep + 2*data.Size()
	var held []byte
	for at := int64(0); at < data.Size(); {
		// It grows with what is held back, so a long comment is not read again and again.
		chunk := make([]byte, max(scanStep, len(held)))
		n, err := data.ReadAt(chunk, at)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if n == 0 {
			break
		}
		at += int64(n)
		held = append(held, chunk[:n]...)
		from := 0
		for {
			slash := bytes.IndexByte(held[from:], '/')
			if slash < 0 {
				from = len(held)
				break
			}
			from += slash
			number, walked, complete := filterReference(held[from:])
			if walk -= int64(walked); walk < 0 {
				return nil, fmt.Errorf("%w: its filters are too hard to find", ErrTooLarge)
			}
			if !complete && at < data.Size() {
				break
			}
			// Object 0 stands for no reference, even where a table has it in use.
			if found := t.byNumber[number]; number > 0 && found.used {
				uses[number]++
			}
			from++
		}
		held = held[from:]
	}
	return uses, nil
}

// filterReference returns the object number when text starts with "/Filter 5 0 R", and 0 otherwise. walked is how far
// it had to read. complete is false when text ends before the answer is known.
func filterReference(text []byte) (number, walked int, complete bool) {
	const name = "Filter"
	rest := text[1:]
	end := func() int { return len(text) - len(rest) }
	for i := range len(name) {
		if len(rest) == 0 {
			return 0, end(), false
		}
		c, size := rest[0], 1
		if c == '#' {
			if len(rest) < 3 {
				return 0, end(), false
			}
			var decoded [1]byte
			if _, err := hex.Decode(decoded[:], rest[1:3]); err != nil {
				return 0, end(), true
			}
			c, size = decoded[0], 3
		}
		if c != name[i] {
			return 0, end(), true
		}
		rest = rest[size:]
	}
	if len(rest) == 0 {
		return 0, len(text), false
	}
	if strings.IndexByte(delimiters, rest[0]) < 0 {
		return 0, end(), true
	}
	// Object number, generation and R.
	var words [2]int
	for i := range words {
		rest = trimSpace(rest)
		size := bytes.IndexAny(rest, delimiters)
		if size < 0 {
			return 0, len(text), false
		}
		value, err := strconv.Atoi(string(rest[:size]))
		if err != nil {
			return 0, end(), true
		}
		words[i], rest = value, rest[size:]
	}
	if rest = trimSpace(rest); len(rest) == 0 {
		return 0, len(text), false
	}
	if rest[0] != 'R' {
		return 0, end(), true
	}
	return words[0], end(), true
}

// lists finds how long the arrays are that the table leads to.
type lists struct {
	data    source
	table   *table
	header  int64
	streams map[int64]*objectStream // nil for one that can't be unpacked
	left    int64
}

type objectStream struct {
	content []byte
	starts  []int
}

// length returns the number of entries, up to most. It is 1 for what isn't an array or can't be read, which leaves it
// to the limit on memory.
func (l *lists) length(number int, most int64) (int64, error) {
	found := l.table.byNumber[number]
	if !found.packed {
		return l.inFile(found.at, most)
	}
	stream, ok := l.streams[found.at]
	if !ok {
		var err error
		if stream, err = l.unpack(int(found.at)); err != nil {
			return 0, err
		}
		l.streams[found.at] = stream
	}
	if stream == nil || found.index < 0 || found.index >= int64(len(stream.starts)) {
		return 1, nil
	}
	length, walked, _ := arrayLength(stream.content[stream.starts[found.index]:], most)
	// Entries can start at the same place of a long stream.
	if l.left -= int64(walked); l.left < 0 {
		return 0, fmt.Errorf("%w: its streams of objects are too large", ErrTooLarge)
	}
	return length, nil
}

func (l *lists) inFile(at, most int64) (int64, error) {
	for size := int64(1 << 10); ; size *= 4 {
		text, err := part(l.data, l.header+at, size)
		if err != nil {
			return 0, err
		}
		cut := int64(len(text)) == size && size < maxTable
		start := objectStart.Find(trimSpace(text))
		if start == nil {
			return 1, nil
		}
		length, _, ended := arrayLength(trimSpace(text)[len(start):], most)
		if ended || !cut {
			return length, nil
		}
	}
}

// arrayLength counts the entries of the array that text starts with, up to most. ended is false when text ends first.
func arrayLength(text []byte, most int64) (length int64, walked int, ended bool) {
	rest := trimSpace(text)
	if len(rest) == 0 {
		return 1, len(text), false
	}
	if rest[0] != '[' {
		return 1, len(text) - len(rest), true
	}
	for rest = trimSpace(rest[1:]); length < most; rest = trimSpace(rest) {
		if len(rest) > 0 && rest[0] == ']' {
			break
		}
		size := objectSize(rest)
		if size == 0 {
			return length, len(text), false
		}
		rest = rest[size:]
		length++
	}
	return length, len(text) - len(rest), true
}

// unpack returns nil for a stream of objects that can't be read, like an encrypted one.
func (l *lists) unpack(number int) (*objectStream, error) {
	found, ok := l.table.byNumber[number]
	if !ok || !found.used || found.packed {
		return nil, nil
	}
	object := trailer{header: l.header, offset: found.at}
	if _, err := object.load(l.data, maxTable); err != nil {
		return nil, l.tolerated(err)
	}
	count, errN := strconv.Atoi(string(object.entries["N"]))
	first, errFirst := strconv.Atoi(string(object.entries["First"]))
	if errN != nil || errFirst != nil || count < 1 || count > 2*l.table.limit || first < 0 {
		return nil, nil
	}
	most := min(fewDecoded+l.data.Size()/2, l.left)
	content, err := object.content(l.data, 1, int(most+1))
	if err != nil {
		return nil, l.tolerated(err)
	}
	if l.left -= int64(len(content)); int64(len(content)) > most {
		return nil, fmt.Errorf("%w: its streams of objects are too large", ErrTooLarge)
	}
	if first > len(content) {
		return nil, nil
	}
	head := bytes.Fields(content[:first])
	stream := &objectStream{content: content}
	for i := 1; i < len(head) && len(stream.starts) < count; i += 2 {
		at, err := strconv.Atoi(string(head[i]))
		if err != nil || at < 0 || at > len(content)-first {
			return nil, nil
		}
		stream.starts = append(stream.starts, first+at)
	}
	return stream, nil
}

// Damage is for pdfcpu to report, but not the end of the time or of the reading that is allowed.
func (l *lists) tolerated(err error) error {
	if errors.Is(err, ErrTooLarge) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
