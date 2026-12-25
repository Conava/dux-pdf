package text

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

const (
	maxMatches   = 5000
	maxQuery     = 1000
	contextRunes = 40
	batchEvery   = 50 * time.Millisecond
)

// Quads are in page coordinates.
type Match struct {
	Page   string       `json:"page"`
	Quads  [][8]float64 `json:"quads"`
	Before string       `json:"before"`
	After  string       `json:"after"`
}

// Items are the matches since the step before, Total counts all so far.
type Results struct {
	DocID    string  `json:"docId"`
	SearchID any     `json:"searchId"`
	Items    []Match `json:"items"`
	Total    int     `json:"total"`
	Done     bool    `json:"done"`
	Limited  bool    `json:"limited"`
}

// hit is in user space, so that it holds however the page is turned.
type hit struct {
	quads         [][8]float64
	before, after string
}

// The same search again doesn't read any page twice.
type lastSearch struct {
	query string
	hits  map[pageKey][]hit
}

type search struct {
	id     any
	cancel context.CancelFunc
	done   atomic.Bool

	mu      sync.Mutex // held while publishing, so that nothing follows a stop
	stopped bool
	publish func(Results)
}

func (s *search) send(r Results) {
	if r.Done {
		s.done.Store(true)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		s.publish(r)
	}
}

// Search goes around the end of the document to where it began, and ends the document's search before it. Requests may
// overtake each other, so one with a lower number than the running search came late and does nothing.
func (s *Service) Search(docID, query string, searchID any, fromPage string, publish func(Results)) error {
	if utf8.RuneCountInString(query) > maxQuery {
		return newError("INVALID", "query is longer than %d characters", maxQuery)
	}
	d, pages, err := s.document(docID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &search{id: searchID, cancel: cancel, publish: publish}
	s.mu.Lock()
	if s.open[docID] != d {
		s.mu.Unlock()
		cancel()
		return newError("NODOC", "document %q was closed", docID)
	}
	previous := d.search
	if previous != nil && !previous.done.Load() && older(searchID, previous.id) {
		s.mu.Unlock()
		cancel()
		return nil
	}
	d.search = run
	s.searches.Add(1)
	s.mu.Unlock()
	// One that is done has at most its last event on the way, which may be a newer search's only "done".
	if previous != nil && !previous.done.Load() {
		previous.stop()
	}
	start := max(slices.Index(pages, fromPage), 0)
	ordered := append(slices.Clone(pages[start:]), pages[:start]...)
	go func() {
		defer s.searches.Done()
		defer cancel()
		s.run(ctx, run, d, docID, ordered, lowered(fold(query, false).text), searchID)
	}()
	return nil
}

func older(id, than any) bool {
	a, isNumber := id.(float64)
	b, alsoNumber := than.(float64)
	return isNumber && alsoNumber && a < b
}

// Nothing is published for the search once Stop has returned.
func (s *Service) Stop(docID string) {
	s.mu.Lock()
	var run *search
	if d := s.open[docID]; d != nil {
		run, d.search = d.search, nil
	}
	s.mu.Unlock()
	run.stop()
}

func (s *search) stop() {
	if s == nil {
		return
	}
	s.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
}

func (s *Service) run(ctx context.Context, run *search, d *openDoc, docID string, pages []string, query string, searchID any) {
	step := Results{DocID: docID, SearchID: searchID, Items: []Match{}}
	var sent time.Time
	if strings.TrimSpace(query) != "" {
		for _, id := range pages {
			p, err := s.resolve(d, docID, id)
			if err != nil {
				// The page was deleted while the search ran.
				continue
			}
			hits, t, err := s.find(ctx, p, query)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				log.Warnf("search: %s page %d: %v", docID, p.key.index+1, err)
				continue
			}
			if room := maxMatches - step.Total; len(hits) > room {
				hits, step.Limited = hits[:room], true
			}
			for _, h := range hits {
				step.Items = append(step.Items, Match{Page: id, Quads: toPage(p.geometry(t), h.quads), Before: h.before, After: h.after})
			}
			step.Total += len(hits)
			if step.Limited {
				break
			}
			if len(step.Items) > 0 && time.Since(sent) >= batchEvery {
				run.send(step)
				step.Items, sent = []Match{}, time.Now()
			}
		}
	}
	step.Done = true
	run.send(step)
}

func (s *Service) find(ctx context.Context, p page, query string) ([]hit, *stored, error) {
	t, index, err := s.read(ctx, p, engine.Background, false, false)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	last := &p.doc.last
	if last.query != query {
		*last = lastSearch{query: query, hits: map[pageKey][]hit{}}
	}
	known, ok := last.hits[p.key]
	s.mu.Unlock()
	if ok {
		return known, t, nil
	}

	// A hyphen at a line end may have been a real one, which only a query with a hyphen can tell.
	readings := []bool{false}
	if strings.ContainsRune(query, '-') && strings.ContainsRune(t.text, hyphenMark) {
		readings = append(readings, true)
	}
	var found []occurrence
	for _, keepHyphens := range readings {
		found = append(found, occurrences(fold(t.text, keepHyphens), query)...)
	}
	if len(found) == 0 {
		return nil, t, nil
	}
	if index == nil {
		if t, index, err = s.read(ctx, p, engine.Background, true, false); err != nil {
			return nil, nil, err
		}
	}
	slices.SortStableFunc(found, func(a, b occurrence) int { return a.from - b.from })
	found = slices.CompactFunc(found, func(a, b occurrence) bool { return a.from == b.from })
	hits := make([]hit, len(found))
	for i, o := range found {
		hits[i] = hit{quads: index.quads(o.from, o.to), before: o.before, after: o.after}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if last.query == query && last.hits != nil {
		last.hits[p.key] = hits
	}
	return hits, t, nil
}

type occurrence struct {
	from, to      int
	before, after string
}

func occurrences(f folded, query string) []occurrence {
	haystack := lowered(f.text)
	length := utf8.RuneCountInString(query)
	var found []occurrence
	at := 0 // in runes
	for rest := haystack; len(found) <= maxMatches; {
		next := strings.Index(rest, query)
		if next < 0 {
			break
		}
		at += utf8.RuneCountInString(rest[:next])
		end := at + length
		found = append(found, occurrence{
			from: f.at[at], to: f.at[end-1] + 1,
			before: string(f.text[max(at-contextRunes, 0):at]),
			after:  string(f.text[end:min(end+contextRunes, len(f.text))]),
		})
		at, rest = end, rest[next+len(query):]
	}
	return found
}

// folded has the place of each of its runes in the original.
type folded struct {
	text []rune
	at   []int
}

func fold(text string, keepHyphens bool) folded {
	runes := []rune(text)
	f := folded{text: make([]rune, 0, len(runes)), at: make([]int, 0, len(runes))}
	readable(runes, 0, len(runes), keepHyphens, func(r rune, at int) {
		if unicode.IsSpace(r) {
			if n := len(f.text); n > 0 && f.text[n-1] == ' ' {
				return
			}
			r = ' '
		}
		f.text = append(f.text, r)
		f.at = append(f.at, at)
	})
	return f
}

// One rune for each rune, so places in it hold in the original.
func lowered(text []rune) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
