package pdftest

import "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

// Unprintable opens without a password, may be changed and forbids printing.
func Unprintable() []byte {
	const printing = 1<<2 | 1<<11 // also in high quality
	return encrypt(Text(3), "", model.PermissionsAll&^printing)
}
