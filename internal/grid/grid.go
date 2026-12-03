// Package grid turns a list of sessions into a weekly table (days x periods).
// The HTML pages, the PDF and the Excel export all draw from this one model.
package grid

import (
	"strconv"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

type Head struct {
	Label, Time string
	Break       bool
}

type Cell struct {
	Skip  bool // covered by a longer session to its left
	Break bool
	Free  bool
	Span  int
	E     *store.EntryView
}

type Row struct {
	Day   string
	Cells []Cell
}

type Grid struct {
	Title string
	Heads []Head
	Rows  []Row
	Free  int // number of free cells (free / check pages)
}

var isoDay = []string{"", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// DayNames lists the institution's working days in order.
func DayNames(inst store.Institution) []string {
	var out []string
	for _, d := range inst.WorkingDays {
		if d >= 1 && d <= 7 {
			out = append(out, isoDay[d])
		}
	}
	return out
}

// Heads builds the column headings using the chosen bell-schedule profile,
// falling back to "default" for periods that do not define it.
func Heads(profile string, periods []store.Period) []Head {
	out := make([]Head, len(periods))
	for i, p := range periods {
		tr, ok := p.Times[profile]
		if !ok {
			tr = p.Times["default"]
		}
		label := p.Label
		if label == "" {
			label = "P" + strconv.Itoa(i+1)
		}
		out[i] = Head{Label: label, Time: tr.Start + " – " + tr.End, Break: p.IsBreak}
	}
	return out
}

// TimeRange gives the clock times of periods [start, start+n) in a profile.
func TimeRange(profile string, periods []store.Period, start, n int) (string, string) {
	if start < 0 || start >= len(periods) || n < 1 {
		return "", ""
	}
	at := func(i int) store.TimeRange {
		if tr, ok := periods[i].Times[profile]; ok {
			return tr
		}
		return periods[i].Times["default"]
	}
	end := start + n - 1
	if end >= len(periods) {
		end = len(periods) - 1
	}
	return at(start).Start, at(end).End
}

// Build lays entries on a day x period table. In freeMode empty teachable cells are marked Free.
func Build(title, profile string, inst store.Institution, periods []store.Period, entries []store.EntryView, freeMode bool) Grid {
	g := Grid{Title: title, Heads: Heads(profile, periods)}
	for d, name := range DayNames(inst) {
		cells := make([]Cell, len(periods))
		for i := range entries {
			e := &entries[i]
			if e.Day != d || e.Start >= len(periods) {
				continue
			}
			cells[e.Start] = Cell{E: e, Span: e.Duration}
			for k := 1; k < e.Duration && e.Start+k < len(periods); k++ {
				cells[e.Start+k].Skip = true
			}
		}
		for p := range cells {
			if cells[p].E == nil && !cells[p].Skip {
				if periods[p].IsBreak {
					cells[p].Break = true
				} else if freeMode {
					cells[p].Free = true
					g.Free++
				}
			}
		}
		g.Rows = append(g.Rows, Row{Day: name, Cells: cells})
	}
	return g
}

// FreeTogether: a cell is Free only if it is free in EVERY given entry list.
func FreeTogether(title, profile string, inst store.Institution, periods []store.Period, lists ...[]store.EntryView) Grid {
	busy := map[[2]int]bool{}
	for _, l := range lists {
		for _, e := range l {
			for k := 0; k < e.Duration; k++ {
				busy[[2]int{e.Day, e.Start + k}] = true
			}
		}
	}
	g := Grid{Title: title, Heads: Heads(profile, periods)}
	for d, name := range DayNames(inst) {
		cells := make([]Cell, len(periods))
		for p := range cells {
			switch {
			case periods[p].IsBreak:
				cells[p].Break = true
			case !busy[[2]int{d, p}]:
				cells[p].Free = true
				g.Free++
			}
		}
		g.Rows = append(g.Rows, Row{Day: name, Cells: cells})
	}
	return g
}
