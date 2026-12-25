package pdfwrite

import (
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Metadata has the descriptions taken out of a file, by object number. PDFium never encrypts them, so in an encrypted
// file they would be readable for everybody after a page change.
type Metadata map[int]types.StreamDict

// The object left in place of a description has its number under this key.
const takenKey = "DuxPDFTaken"

// StoredMetadata has the start of a description as it is meant to be and as it stands in the file.
type StoredMetadata struct {
	Clear, Stored string
	Encrypted     bool // whether Stored should differ from Clear
}

const comparedMetadata = 64

func isMetadata(o types.Object) (types.StreamDict, bool) {
	stream, ok := o.(types.StreamDict)
	if !ok {
		return stream, false
	}
	kind := stream.Type()
	return stream, kind != nil && *kind == "Metadata"
}

// readable says whether a description is meant to be readable without the password.
func (f *file) readable(stream *types.StreamDict) bool {
	return f.EncKey != nil && (!f.E.Emd || cryptFilter(stream) == identity)
}

const identity = "Identity"

func cryptFilter(stream *types.StreamDict) string {
	if len(stream.FilterPipeline) == 0 || stream.FilterPipeline[0].Name != "Crypt" {
		return ""
	}
	if name := stream.FilterPipeline[0].DecodeParms.NameEntry("Name"); name != nil {
		return *name
	}
	return identity
}

func setFilters(stream *types.StreamDict, filters []types.PDFFilter) {
	stream.FilterPipeline = filters
	delete(stream.Dict, "Filter")
	delete(stream.Dict, "DecodeParms")
	if len(filters) == 0 {
		return
	}
	names, parms := make(types.Array, len(filters)), make(types.Array, len(filters))
	for i, filter := range filters {
		names[i] = types.Name(filter.Name)
		if filter.DecodeParms != nil {
			parms[i] = filter.DecodeParms
		}
	}
	stream.Dict["Filter"], stream.Dict["DecodeParms"] = names, parms
}

// pdfcpu doesn't look at /EncryptMetadata itself.
func leaveReadable(stream *types.StreamDict) {
	if cryptFilter(stream) != "" {
		return
	}
	crypt := types.PDFFilter{Name: "Crypt", DecodeParms: types.Dict{"Name": types.Name(identity)}}
	setFilters(stream, append([]types.PDFFilter{crypt}, stream.FilterPipeline...))
}

// With drop the descriptions are gone for good, and empty ones stand in for them.
func (w *writer) takeMetadata(drop bool) Metadata {
	taken := Metadata{}
	for number, entry := range w.Table {
		if entry == nil || entry.Free {
			continue
		}
		stream, ok := isMetadata(entry.Object)
		if !ok {
			continue
		}
		if drop {
			none := int64(0)
			entry.Object = types.StreamDict{
				Dict:         types.Dict{"Type": types.Name("Metadata"), "Subtype": types.Name("XML"), "Length": types.Integer(0)},
				StreamLength: &none,
			}
		} else {
			// Whatever its dictionary refers to may be gone after PDFium wrote the file.
			copied := types.StreamDict{Dict: types.Dict{
				"Type": types.Name("Metadata"), "Subtype": types.Name("XML"), "Length": types.Integer(len(stream.Raw)),
			}, Raw: stream.Raw}
			length := int64(len(stream.Raw))
			copied.StreamLength = &length
			setFilters(&copied, stream.FilterPipeline)
			if w.readable(&copied) {
				leaveReadable(&copied)
			}
			taken[number] = copied
			entry.Object = types.Dict{takenKey: types.Integer(number)}
		}
		w.Write.IncrementWithObjNr(number)
	}
	return taken
}

// taken comes from an earlier form of the file.
func (w *writer) putMetadata(taken Metadata) error {
	if len(taken) == 0 {
		return nil
	}
	for number, entry := range w.Table {
		if entry == nil {
			continue
		}
		d, ok := entry.Object.(types.Dict)
		if !ok {
			continue
		}
		mark, ok := d[takenKey].(types.Integer)
		if !ok {
			continue
		}
		if stream, ok := taken[mark.Value()]; ok {
			// The file may have marks of its own, all with the same number.
			if err := w.spend(1 + len(stream.Raw)/elementSize); err != nil {
				return err
			}
			entry.Object = stream
			w.Write.IncrementWithObjNr(number)
		}
	}
	return nil
}

func (f *file) metadata() ([]StoredMetadata, error) {
	var found []StoredMetadata
	encrypted := f.EncKey != nil && !f.streamsReadable()
	const longest = 16 << 10
	for _, entry := range f.Table {
		if err := f.ctx.Err(); err != nil {
			return nil, err
		}
		if entry == nil || entry.Free || entry.Offset == nil {
			continue
		}
		stream, ok := isMetadata(entry.Object)
		if !ok {
			continue
		}
		m := StoredMetadata{Clear: start(stream.Raw), Encrypted: encrypted && !f.readable(&stream)}
		object := trailer{offset: *entry.Offset}
		if _, err := object.load(f.data, longest); err == nil {
			if at, err := object.streamStart(f.data); err == nil {
				stored, _ := part(f.data, at, int64(min(len(stream.Raw), comparedMetadata)))
				m.Stored = start(stored)
			}
		}
		found = append(found, m)
	}
	return found, nil
}

func start(data []byte) string { return string(data[:min(len(data), comparedMetadata)]) }

func (f *file) streamsReadable() bool {
	d, err := f.EncryptDict()
	if err != nil {
		return false
	}
	filter := d.NameEntry("StmF")
	return slices.Contains([]int{4, 5}, f.E.V) && (filter == nil || *filter == identity)
}

// Some programs write descriptions in plain text that are meant to be encrypted, so what one of the files before
// already showed doesn't count.
func Reveals(before []Report, after Report) bool {
	secret, shown := map[string]bool{}, map[string]bool{}
	for _, report := range before {
		for _, m := range report.Metadata {
			secret[m.Clear] = true
			if report.Encryption != "" {
				shown[m.Stored] = true
			}
		}
	}
	for _, m := range after.Metadata {
		if m.Encrypted && m.Stored != "" && secret[m.Stored] && !shown[m.Stored] {
			return true
		}
	}
	return false
}
