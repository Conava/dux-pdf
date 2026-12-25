package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"golang.org/x/text/encoding/charmap"
)

const (
	byteRange      = "ByteRange"
	searchBlock    = 1 << 20
	signatureLimit = 20 * time.Second

	// Limits for a file that is small and unfolds into much more.
	maxFormObjects  = 100_000
	maxFormBytes    = 8 << 20  // of all objects, on top of a multiple of the file's size
	maxFormDecoded  = 32 << 20 // of one compressed stream of objects
	maxFormElements = 4_000_000
	maxFormVisits   = 1_000_000
	maxFormDepth    = 64
)

const (
	noChanges   = 1
	formChanges = 2 // what a certification without a level means
)

// pdfcpu needs many times the file's size, so signatures are read from one file at a time.
var parsing = make(chan struct{}, 1)

// WithSignatures completes what Doc.Info said about src, since PDFium misses signatures below the top of the form.
// Everything that decides about a signature needs it.
//
// A signature's /ByteRange is never compressed, so a file without that name isn't signed. A file with it is parsed for
// what the signature allows, and what stays unclear counts as signed against any change.
func WithSignatures(ctx context.Context, src *Source, info DocInfo) DocInfo {
	mentions, err := countByteRanges(ctx, src)
	if err == nil && mentions == 0 && info.Signatures == 0 {
		return info
	}
	count, certification := 0, 0
	if err == nil {
		count, certification, err = readSignatures(ctx, src, mentions)
	}
	if err != nil {
		log.Warnf("counts as signed against any change: %v", err)
		count, certification = 1, noChanges
	}
	info.Signatures = max(info.Signatures, count)
	info.Certification = stricter(info.Certification, certification)
	return info
}

// 0 means no limit.
func stricter(a, b int) int {
	if a == 0 || b == 0 {
		return max(a, b)
	}
	return min(a, b)
}

// The name counts in whatever context it stands.
func countByteRanges(ctx context.Context, src *Source) (int, error) {
	const longest = 3 * len(byteRange) // each letter may be written as #42
	block := make([]byte, longest+searchBlock)
	count, kept := 0, 0
	for at := int64(0); at < src.size; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := src.reader.ReadAt(block[kept:min(int64(len(block)), int64(kept)+src.size-at)], at)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if n == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		at += int64(n)
		data := block[:kept+n]
		// A name that starts near the end of a block may go on in the next, so it is left to that one.
		sure := len(data)
		if at < src.size {
			sure = max(0, len(data)-longest)
		}
		for i := 0; ; i++ {
			slash := bytes.IndexByte(data[i:sure], '/')
			if slash < 0 {
				break
			}
			i += slash
			if startsWithByteRange(data[i+1:]) {
				count++
			}
		}
		kept = copy(block, data[sure:])
	}
	return count, nil
}

func startsWithByteRange(data []byte) bool {
	for i := range len(byteRange) {
		if len(data) == 0 {
			return false
		}
		letter, length := data[0], 1
		if letter == '#' && len(data) >= 3 {
			letter, length = hexDigit(data[1])<<4|hexDigit(data[2]), 3
		}
		if letter != byteRange[i] {
			return false
		}
		data = data[length:]
	}
	return true
}

func hexDigit(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

// It fails unless it comes across each of the mentions of /ByteRange: pdfcpu puts a damaged or too large table together
// from what it finds, so a part of the form may be missing without an error.
func readSignatures(ctx context.Context, src *Source, mentions int) (count, certification int, err error) {
	select {
	case parsing <- struct{}{}:
		defer func() { <-parsing }()
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, signatureLimit)
	defer cancel()
	defer func() {
		// pdfcpu panics on some damaged files.
		if r := recover(); r != nil {
			err = fmt.Errorf("pdfcpu failed: %v", r)
		}
	}()
	file, err := parseFile(ctx, src, src.password)
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		// Files older than PDF 2.0 don't say how a password was encoded.
		if latin, latinErr := charmap.Windows1252.NewEncoder().String(src.password); latinErr == nil {
			file, err = parseFile(ctx, src, latin)
		}
	}
	if err != nil {
		return 0, 0, err
	}
	w := signatureWalk{ctx: ctx, file: file, weighed: map[int]bool{}, seen: map[int]bool{}, signed: map[int]bool{}}
	if err := w.everything(); err != nil {
		return 0, 0, err
	}
	switch {
	case w.ranges < mentions:
		return 0, 0, fmt.Errorf("the file mentions %d signatures and %d are found", mentions, w.ranges)
	case w.count > 0:
		return w.count, stricter(w.certification, w.lock), nil
	}
	return 0, 0, nil
}

func parseFile(ctx context.Context, src *Source, password string) (*model.Context, error) {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		return nil, err
	}
	conf.Cmd = model.LISTINFO
	conf.UserPW, conf.OwnerPW = password, password
	conf.Offline = true
	conf.Limits.MaxObjectCount = maxFormObjects
	conf.Limits.MaxXRefEntries = maxFormObjects
	conf.Limits.MaxObjectStreamCount = maxFormObjects
	conf.Limits.MaxObjectBytes = maxFormBytes
	conf.Limits.MaxDecodeBytes = maxFormDecoded
	return api.ReadContext(ctx, io.NewSectionReader(src.reader, 0, src.size), conf)
}

type signatureWalk struct {
	ctx  context.Context
	file *model.Context

	// By object number: what was measured, fields and pages, signatures.
	weighed, seen, signed map[int]bool
	elements, visits      int

	ranges        int // signatures with a /ByteRange, signed or only prepared
	count         int
	certification int
	lock          int // what the fields want once they are signed
}

func (w *signatureWalk) everything() error {
	catalog, err := w.file.Catalog()
	if err != nil {
		return err
	}
	form, err := w.dict(catalog["AcroForm"])
	if err != nil {
		return err
	}
	if err := w.each(form["Fields"], w.field, 0); err != nil {
		return err
	}
	if err := w.page(catalog["Pages"], 0); err != nil {
		return err
	}
	permissions, err := w.dict(catalog["Perms"])
	if err != nil {
		return err
	}
	if err := w.signature(permissions["DocMDP"]); err != nil {
		return err
	}
	if permissions["DocMDP"] != nil && w.certification == 0 {
		w.certification = noChanges
	}
	if permissions["UR3"] != nil {
		// It lists what may change in its own way, which isn't read.
		w.certification = noChanges
		if err := w.signature(permissions["UR3"]); err != nil {
			return err
		}
	}
	return nil
}

var errDangling = errors.New("reference to a missing object")

// Compressed objects unfold only here, so this is where their size counts.
func (w *signatureWalk) resolve(o types.Object) (types.Object, error) {
	if err := w.ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := w.file.Dereference(o)
	if _, ok := o.(types.IndirectRef); !ok || err != nil {
		return resolved, err
	}
	if resolved == nil {
		return nil, errDangling
	}
	if !known(w.weighed, o) {
		if w.elements += elements(resolved, 0); w.elements > maxFormElements {
			return nil, errors.New("the form is too large")
		}
	}
	return resolved, nil
}

func elements(o types.Object, depth int) int {
	count := 1
	if depth > maxFormDepth {
		return count
	}
	switch o := o.(type) {
	case types.Array:
		for _, entry := range o {
			count += elements(entry, depth+1)
		}
	case types.Dict:
		for _, entry := range o {
			count += elements(entry, depth+1)
		}
	}
	return count
}

func (w *signatureWalk) dict(o types.Object) (types.Dict, error) {
	resolved, err := w.resolve(o)
	if err != nil || resolved == nil {
		return nil, err
	}
	d, ok := resolved.(types.Dict)
	if !ok {
		return nil, fmt.Errorf("%T instead of a dictionary", resolved)
	}
	return d, nil
}

func (w *signatureWalk) each(list types.Object, visit func(entry types.Object, depth int) error, depth int) error {
	resolved, err := w.resolve(list)
	if err != nil || resolved == nil {
		return err
	}
	entries, ok := resolved.(types.Array)
	if !ok {
		return fmt.Errorf("%T instead of a list", resolved)
	}
	for _, entry := range entries {
		if w.visits++; w.visits > maxFormVisits {
			return errors.New("too many form fields and annotations")
		}
		if err := visit(entry, depth); err != nil {
			return err
		}
	}
	return nil
}

func (w *signatureWalk) page(node types.Object, depth int) error {
	if known(w.seen, node) {
		return nil
	}
	if depth > maxFormDepth {
		return errors.New("pages are nested too deeply")
	}
	d, err := w.dict(node)
	if err != nil {
		return err
	}
	// An annotation of a page can be a field no form lists.
	if err := w.each(d["Annots"], w.field, 0); err != nil && !errors.Is(err, errDangling) {
		return err
	}
	return w.each(d["Kids"], w.page, depth+1)
}

// A field may leave its type to its parent and its value to a child, but only a signature has a dictionary as its
// value, so that alone tells.
func (w *signatureWalk) field(entry types.Object, depth int) error {
	if known(w.seen, entry) {
		return nil
	}
	if depth > maxFormDepth {
		return errors.New("form fields are nested too deeply")
	}
	d, err := w.dict(entry)
	if errors.Is(err, errDangling) {
		return nil // a signature missing here is noticed at the end
	}
	if err != nil || d == nil {
		return err
	}
	if err := w.signature(d["V"]); err != nil {
		return err
	}
	lock, err := w.dict(d["Lock"])
	if err != nil {
		return err
	}
	level, err := w.level(lock, 0)
	if err != nil {
		return err
	}
	w.lock = stricter(w.lock, level)
	if err := w.each(d["Kids"], w.field, depth+1); err != nil {
		return err
	}
	if d["Parent"] == nil {
		return nil
	}
	return w.field(d["Parent"], depth+1)
}

// An object without a number of its own can't come twice.
func known(seen map[int]bool, o types.Object) bool {
	ref, ok := o.(types.IndirectRef)
	if !ok {
		return false
	}
	number := ref.ObjectNumber.Value()
	before := seen[number]
	seen[number] = true
	return before
}

func (w *signatureWalk) signature(value types.Object) error {
	resolved, err := w.resolve(value)
	if err != nil {
		return err
	}
	d, ok := resolved.(types.Dict)
	if !ok || known(w.signed, value) {
		return nil
	}
	if d["ByteRange"] != nil {
		w.ranges++
	}
	contents, err := w.resolve(d["Contents"])
	if err != nil {
		return err
	}
	switch contents {
	case nil, types.HexLiteral(""), types.StringLiteral(""):
		return nil // prepared, but nobody has signed yet
	}
	w.count++
	return w.each(d["Reference"], w.reference, 0)
}

func (w *signatureWalk) reference(entry types.Object, _ int) error {
	d, err := w.dict(entry)
	if err != nil {
		return err
	}
	method, err := w.resolve(d["TransformMethod"])
	if err != nil {
		return err
	}
	missing := 0
	switch method {
	case types.Name("DocMDP"):
		missing = formChanges
	case types.Name("UR3"), types.Name("UR"):
		missing = noChanges
	}
	params, err := w.dict(d["TransformParams"])
	if err != nil {
		return err
	}
	level, err := w.level(params, missing)
	w.certification = stricter(w.certification, level)
	return err
}

// A value that means nothing counts as the strictest.
func (w *signatureWalk) level(d types.Dict, missing int) (int, error) {
	value, err := w.resolve(d["P"])
	if err != nil || value == nil {
		return missing, err
	}
	if p, ok := value.(types.Integer); ok && p.Value() >= noChanges && p.Value() <= 3 {
		return p.Value(), nil
	}
	return noChanges, nil
}
