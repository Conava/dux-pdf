//go:build race

package pdftest

// RaceDetector is true in a test binary built with -race.
const RaceDetector = true
