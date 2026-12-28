package pdfwrite

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestAnEncryptedFileWithoutStreamLengthsIsReadAndAddedTo(t *testing.T) {
	data := pdftest.Lengthless()
	section := func(b []byte) *io.SectionReader { return io.NewSectionReader(bytes.NewReader(b), 0, int64(len(b))) }
	form, err := ReadForm(t.Context(), section(data), "")
	require.NoError(t, err)
	require.NotEmpty(t, form.Fields)
	assert.Equal(t, []string{"typed"}, form.Fields[0].Values)

	out, _, err := Append(t.Context(), section(data), "", Changes{Pages: []Page{{Page: &doc.Page{ID: "p1"}}}, Encrypted: true,
		Info: Info{Old: doc.Meta{}, New: doc.Meta{Title: "Another"}}})
	require.NoError(t, err)
	assert.Equal(t, data, out[:len(data)])
	form, err = ReadForm(t.Context(), section(out), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"typed"}, form.Fields[0].Values)
}

func TestWhereAStreamWithoutLengthEnds(t *testing.T) {
	block := bytes.Repeat([]byte("x"), 15)
	for name, data := range map[string]string{
		"a line feed of its own":       string(block) + "\n",
		"a carriage return of its own": string(block) + "\r",
		"many of them":                 string(block[:12]) + "\r\n\r\n",
	} {
		for _, eol := range []string{"\n", "\r\n", "\r", ""} {
			file := []byte("head " + data + eol + "endstream endobj")
			length, ok, err := lengthInBlocks(bytes.NewReader(file), 5, int64(len(file)))
			require.NoError(t, err)
			assert.True(t, ok, "%s before %q", name, eol)
			assert.Equal(t, int64(len(data)), length, "%s before %q", name, eol)
		}
	}
	for _, long := range []int{480, 512, 4096, 1 << 20} {
		file := "head " + strings.Repeat("x", long-1) + "\n\nendstream endobj"
		length, ok, err := lengthInBlocks(strings.NewReader(file), 5, int64(len(file)))
		require.NoError(t, err)
		assert.True(t, ok, long)
		assert.Equal(t, int64(long), length)
	}
	for name, file := range map[string]string{
		"data that is no whole blocks": "head abc\nendstream",
		"data without an end":          "head " + string(block),
	} {
		_, ok, err := lengthInBlocks(bytes.NewReader([]byte(file)), 5, int64(len(file)))
		require.NoError(t, err, name)
		assert.False(t, ok, name)
	}
}

// Each stream starts inside the one before it and they all end at the same place.
func TestStreamsInsideOfEachOtherDoNotBlowUpTheView(t *testing.T) {
	const streams, shared = 32, 256 << 10
	var file bytes.Buffer
	file.WriteString("%PDF-1.7\n")
	var table strings.Builder
	for n := range streams {
		fmt.Fprintf(&table, "%010d 00000 n \n", file.Len())
		// Each header is two blocks, so that every stream is whole blocks.
		fmt.Fprintf(&file, "%-24sstream\r\n", fmt.Sprintf("%d 0 obj <<>>", n+1))
	}
	file.WriteString(strings.Repeat("x", shared-1) + "\r\nendstream endobj\n")
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %d/Encrypt<</CF<</StdCF<</CFM/AESV3>>>>>>>>\nstartxref\n%d\n%%%%EOF\n",
		streams+1, table.String(), streams+1, start)

	data := file.Bytes()
	_, size := engine.Restate(bytes.NewReader(data), int64(len(data)))

	assert.LessOrEqual(t, size, int64(2*len(data)))
}

// A wrong "yes" loses data, so anything in doubt counts as not stated.
func TestWhetherEveryStreamStatesItsLength(t *testing.T) {
	const before = "1 0 obj\n<</Length 3>>\nstream\nabc\nendstream\nendobj\n2 0 obj\n"
	stated := map[string]string{
		"as most programs write it": "<</Filter/FlateDecode/Length 10>>\nstream\r\n",
		"with no gaps":              "<</Length 10>>stream\n",
		"with a reference":          "<</Length 3 0 R/Type/XObject>> stream \n",
		"before nested entries":     "<</Length 10/Resources<</Font<<>>>>>>\nstream\n",
		"after nested entries":      "<</Resources<</Font<<>>>>/Length 10>>\nstream\n",
		"no stream at all":          "<</Type/Page>>\nendobj\n",
	}
	unstated := map[string]string{
		"nothing":                   "<<>>\nstream\n",
		"only the one before it":    "<</Type/XObject>>\nstream\r\n",
		"only one of a font":        "<</Length1 10>>\nstream\n",
		"only the others of a font": "<</Length2 10/Length3 0>>\nstream\n",
		"only one of a nested part": "<</DecodeParms<</Length 128>>>>\nstream\n",
		"a comment in front":        "<</Length 10>>%why\nstream\n",
	}
	for want, cases := range map[bool]map[string]string{true: stated, false: unstated} {
		for name, object := range cases {
			// Also across the border of two blocks of the scan.
			for _, pad := range []int{0, scanBlock - len(before) - 12} {
				file := strings.Repeat(" ", pad) + before + object
				got, err := statesLengths(t.Context(), strings.NewReader(file), int64(len(file)))
				require.NoError(t, err)
				assert.Equal(t, want, got, "%s, after %d bytes", name, pad)
			}
		}
	}
}

func TestWhichFilesStateTheLengthOfEveryStream(t *testing.T) {
	var streamed bytes.Buffer
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	require.NoError(t, api.Optimize(t.Context(), bytes.NewReader(pdftest.Text(3)), &streamed, conf, nil))
	require.Contains(t, streamed.String(), "/XRef")
	length := regexp.MustCompile(`/Length \d+`)
	with := func(entry string) []byte { return length.ReplaceAll(pdftest.Text(3), []byte(entry)) }
	for name, test := range map[string]struct {
		data   []byte
		stated bool
	}{
		"a table":                     {pdftest.Text(3), true},
		"cross-reference streams":     {streamed.Bytes(), true},
		"encrypted":                   {pdftest.Locked(), true},
		"lengths as references":       {with("/Length 99 0 R"), true},
		"only Length1":                {with("/Length1 10"), false},
		"only Length2":                {with("/Length2 10"), false},
		"only Length3":                {with("/Length3 10"), false},
		"none":                        {pdftest.Lengthless(), false},
		"none, with a table":          {pdftest.LengthlessText(model.PermissionsAll, 128, false), false},
		"none, with streams of those": {pdftest.LengthlessText(model.PermissionsAll, 256, true), false},
	} {
		stated, err := statesLengths(t.Context(), bytes.NewReader(test.data), int64(len(test.data)))
		require.NoError(t, err, name)
		assert.Equal(t, test.stated, stated, name)
	}
}
