package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	printIface = "org.freedesktop.portal.Print"
	// The most pages and empty places a print can have, copies included.
	maxPrinted = 20_000
)

// PrintChoice is what is left to do of what was chosen in the print dialog.
type PrintChoice struct {
	Pages    []int      // indexes in the order they are printed; -1 leaves a place on a sheet empty
	Scale    float64    // 1 is the page's own size
	PerSheet int        // 1, 2, 4, 6, 9 or 16
	Layout   string     // the order of the places on a sheet, such as "lrtb"; empty for one page per sheet
	Paper    [2]float64 // width and height in points, zero if unknown or for one page per sheet
}

var (
	errNoPrintPortal = &codedError{"NOPORTAL", "no print portal is available"}
	errPrintDisabled = &codedError{"PRINTDISABLED", "printing is disabled on this system"}
	errNoPrintPages  = &codedError{"INVALID", "no page is in what was chosen"}
	errTooManyPrints = &codedError{"TOOMANY", fmt.Sprintf("more than %d pages to print", maxPrinted)}
)

// Printable is a document as it goes to the printer.
type Printable struct {
	Current int // the index of the page that is looked at
	Pages   int
	Make    func(context.Context, PrintChoice) ([]byte, error) // a PDF of what was chosen
}

// Print shows the desktop's print dialog, asks document for what to print once it is closed, and hands the PDF to the
// portal. It returns when the portal has the file. ctx closes a request that waits.
func (m *Module) Print(ctx context.Context, title string, document func() (Printable, error)) error {
	portal, err := dialPortal()
	if err != nil {
		return errNoPrintPortal
	}
	defer portal.close()

	none := map[string]dbus.Variant{}
	code, results, err := portal.request(ctx, printIface+".PreparePrint", map[string]dbus.Variant{
		"modal":                         dbus.MakeVariant(true),
		"has_current_page":              dbus.MakeVariant(true),
		"supported_output_file_formats": dbus.MakeVariant([]string{"pdf"}),
	}, "", title, none, none)
	switch {
	case err != nil:
		return printFailure(err)
	case code == 1:
		return errCanceled
	case code != 0:
		return fmt.Errorf("portal: the print dialog failed (%d)", code)
	}

	printed, err := document()
	if err != nil {
		return err
	}
	choice, err := choose(results, printed.Current, printed.Pages)
	if err != nil {
		return err
	}
	data, err := printed.Make(ctx, choice)
	if err != nil {
		return err
	}
	file, err := sealed(data)
	if err != nil {
		return err
	}
	defer file.Close()

	options := map[string]dbus.Variant{"modal": dbus.MakeVariant(true)}
	if token, ok := results["token"]; ok {
		options["token"] = token
	}
	code, _, err = portal.request(ctx, printIface+".Print", options, "", title, dbus.UnixFD(file.Fd()))
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errNoPortal) || notAllowed(err):
		return printFailure(err)
	// KDE's portal calls a failure to print canceled, so that code doesn't count as one here.
	case err != nil:
		return &codedError{"PRINT", "the desktop didn't confirm the print: " + err.Error()}
	case code != 0:
		return &codedError{"PRINT", fmt.Sprintf("the desktop didn't confirm the print (%d)", code)}
	}
	return nil
}

func notAllowed(err error) bool {
	var failure dbus.Error
	return errors.As(err, &failure) && failure.Name == "org.freedesktop.portal.Error.NotAllowed"
}

func printFailure(err error) error {
	switch {
	case errors.Is(err, errNoPortal):
		return errNoPrintPortal
	case notAllowed(err):
		return errPrintDisabled
	}
	return err
}

// sealed puts data in a file that only exists in memory and can't be changed any more.
func sealed(data []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate("print", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, fmt.Errorf("print: %w", err)
	}
	file := os.NewFile(uintptr(fd), "print")
	_, err = file.Write(data)
	if err == nil {
		_, err = unix.FcntlInt(file.Fd(), unix.F_ADD_SEALS,
			unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL)
	}
	if err == nil {
		// The portal reads from where the position is.
		_, err = file.Seek(0, 0)
	}
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("print: %w", err)
	}
	return file, nil
}

// choose takes from the dialog's answer what nobody else does. GTK's printers go through CUPS, which does pages per
// sheet, odd or even, order and copies. KDE's do the same but for pages per sheet, and its answer has no "printer".
// Nobody does anything for a print to a file. An unreadable value counts as not set.
func choose(results map[string]dbus.Variant, current, pages int) (PrintChoice, error) {
	var settings, setup map[string]dbus.Variant
	if v, ok := results["settings"]; ok {
		settings, _ = v.Value().(map[string]dbus.Variant)
	}
	if v, ok := results["page-setup"]; ok {
		setup, _ = v.Value().(map[string]dbus.Variant)
	}
	text := func(key string) string {
		s, _ := settings[key].Value().(string)
		return s
	}
	yes := func(key string, unset bool) bool {
		switch text(key) {
		case "true", "yes":
			return true
		case "false", "no":
			return false
		}
		return unset
	}
	toFile := text("output-uri") != ""
	_, onGTK := settings["printer"]

	choice := PrintChoice{Scale: 1, PerSheet: 1}
	if percent, err := strconv.ParseFloat(text("scale"), 64); err == nil && percent > 0 && !math.IsInf(percent, 0) {
		choice.Scale = min(max(percent/100, 0.01), 10)
	}
	chosen, err := chosenPages(text("print-pages"), text("page-ranges"), current, pages)
	if err != nil {
		return choice, err
	}
	if toFile || !onGTK {
		if n, err := strconv.Atoi(text("number-up")); err == nil && slices.Contains([]int{2, 4, 6, 9, 16}, n) {
			choice.PerSheet = n
			choice.Layout = "lrtb"
			if layout := text("number-up-layout"); slices.Contains(layouts, layout) {
				choice.Layout = layout
			}
			choice.Paper = paperOf(setup)
		}
	}
	if !toFile {
		choice.Pages = chosen
		return choice, nil
	}

	// Odd or even, order and copies are about sheets.
	sheets := slices.Collect(slices.Chunk(chosen, choice.PerSheet))
	if set := text("page-set"); set == "odd" || set == "even" {
		first := 0
		if set == "even" {
			first = 1
		}
		var kept [][]int
		for at := first; at < len(sheets); at += 2 {
			kept = append(kept, sheets[at])
		}
		sheets = kept
	}
	if yes("reverse", false) {
		slices.Reverse(sheets)
	}
	copies, err := strconv.Atoi(text("n-copies"))
	if err != nil || copies < 1 {
		copies = 1
	}
	if len(sheets) == 0 {
		return choice, errNoPrintPages
	}
	if copies > maxPrinted/(len(sheets)*choice.PerSheet) {
		return choice, errTooManyPrints
	}
	collated := yes("collate", true)
	for i := range copies * len(sheets) {
		sheet := sheets[i/copies]
		if collated {
			sheet = sheets[i%len(sheets)]
		}
		// A sheet that isn't full must not take pages of the next one.
		for len(choice.Pages)%choice.PerSheet != 0 {
			choice.Pages = append(choice.Pages, -1)
		}
		choice.Pages = append(choice.Pages, sheet...)
	}
	return choice, nil
}

var layouts = []string{"lrtb", "lrbt", "rltb", "rlbt", "tblr", "tbrl", "btlr", "btrl"}

// chosenPages reads ranges of page indexes, such as "0-2,4,6-".
func chosenPages(which, ranges string, current, pages int) ([]int, error) {
	var chosen []int
	read := false
	switch which {
	case "current":
		return []int{min(max(current, 0), pages-1)}, nil
	case "ranges":
		for part := range strings.SplitSeq(ranges, ",") {
			from, to, several := strings.Cut(strings.TrimSpace(part), "-")
			first, err := strconv.Atoi(from)
			last := first
			switch {
			case err != nil || first < 0:
				continue
			case several && to == "":
				last = pages - 1
			case several:
				if last, err = strconv.Atoi(to); err != nil || last < first {
					continue
				}
			}
			read = true
			for page := first; page <= min(last, pages-1); page++ {
				if len(chosen) == maxPrinted {
					return nil, errTooManyPrints
				}
				chosen = append(chosen, page)
			}
		}
	}
	if !read {
		if pages > maxPrinted {
			return nil, errTooManyPrints
		}
		for page := range pages {
			chosen = append(chosen, page)
		}
	}
	if len(chosen) == 0 {
		return nil, errNoPrintPages
	}
	return chosen, nil
}

// paperOf is the size of the paper in points, as it lies, or zero.
func paperOf(setup map[string]dbus.Variant) [2]float64 {
	side := func(key string) float64 {
		mm, _ := setup[key].Value().(float64)
		if mm > 0 && mm < 10_000 {
			return mm * 72 / 25.4
		}
		return 0
	}
	paper := [2]float64{side("Width"), side("Height")}
	if paper[0] == 0 || paper[1] == 0 {
		return [2]float64{}
	}
	if orientation, _ := setup["Orientation"].Value().(string); strings.HasSuffix(orientation, "landscape") {
		paper[0], paper[1] = paper[1], paper[0]
	}
	return paper
}
