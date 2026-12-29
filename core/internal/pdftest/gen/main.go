// Command gen writes the test PDFs into a directory.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen DIR")
		os.Exit(2)
	}
	if err := write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	files := pdftest.Fixtures()
	// not among the fixtures, which are about opening
	files["unprintable.pdf"] = pdftest.Unprintable
	files["questions.pdf"] = func() []byte { return pdftest.Questionnaire(0) }
	files["questions-signed.pdf"] = func() []byte { return pdftest.Questionnaire(1) }
	files["questions-restricted.pdf"] = pdftest.FillingOnly
	files["invoice.pdf"] = func() []byte { return pdftest.Invoice("mine()") }
	files["choices.pdf"] = func() []byte { return pdftest.ManyChoices(5000) }
	files["adobe-form.pdf"] = pdftest.AdobeForm
	files["odd-values.pdf"] = pdftest.OddValues
	files["boxes.pdf"] = pdftest.Boxes
	files["colored.pdf"] = pdftest.ColoredFields
	files["fields-and-links.pdf"] = pdftest.FieldsAndLinks
	files["personal.pdf"] = func() []byte { return pdftest.Personal("Complaint of Mrs Oduya") }
	files["secret-form.pdf"] = pdftest.SecretForm
	files["callout.pdf"] = func() []byte {
		return pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/ClosedArrow", Cloud: 1})
	}
	for name, build := range files {
		if err := os.WriteFile(filepath.Join(dir, name), build(), 0o644); err != nil {
			return err
		}
	}
	return nil
}
