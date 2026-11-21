package export

import (
	"fmt"
	"io"
	"strings"

	"github.com/xuri/excelize/v2"
)

// sheetName makes a legal, unique Excel sheet name (max 31 chars, no []:*?/\).
func sheetName(title string, used map[string]bool) string {
	r := strings.NewReplacer("[", "(", "]", ")", ":", "-", "*", "", "?", "", "/", "-", "\\", "-")
	n := strings.TrimSpace(r.Replace(title))
	if n == "" {
		n = "Sheet"
	}
	if r := []rune(n); len(r) > 31 {
		n = string(r[:31])
	}
	base, i := n, 2
	for used[strings.ToLower(n)] {
		suffix := fmt.Sprintf(" (%d)", i)
		b := []rune(base)
		if len(b)+len(suffix) > 31 {
			b = b[:31-len(suffix)]
		}
		n = string(b) + suffix
		i++
	}
	used[strings.ToLower(n)] = true
	return n
}

// XLSX writes one sheet per grid, then an "All sessions" sheet with one row per session.
func XLSX(w io.Writer, d Doc) error {
	f := excelize.NewFile()
	defer f.Close()

	style := func(s *excelize.Style) int {
		id, err := f.NewStyle(s)
		if err != nil {
			return 0
		}
		return id
	}
	thin := []excelize.Border{{Type: "left", Style: 1, Color: "AAB0BC"}, {Type: "right", Style: 1, Color: "AAB0BC"},
		{Type: "top", Style: 1, Color: "AAB0BC"}, {Type: "bottom", Style: 1, Color: "AAB0BC"}}
	centre := &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true}
	sTitle := style(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	sNote := style(&excelize.Style{Font: &excelize.Font{Size: 9, Color: "555555"}})
	sGrid := style(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 12}})
	sHead := style(&excelize.Style{Font: &excelize.Font{Bold: true}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"EEF0F4"}}, Border: thin, Alignment: centre})
	sBreakHead := style(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "777777"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E3E5EA"}}, Border: thin, Alignment: centre})
	sLecture := style(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E8F0FE"}}, Border: thin, Alignment: centre})
	sLab := style(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFF1D6"}}, Border: thin, Alignment: centre})
	sBreak := style(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E3E5EA"}}, Border: thin})
	sEmpty := style(&excelize.Style{Border: thin})
	sDay := style(&excelize.Style{Font: &excelize.Font{Bold: true}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"EEF0F4"}}, Border: thin, Alignment: &excelize.Alignment{Vertical: "center"}})

	used := map[string]bool{}
	first := true
	for _, g := range d.Grids {
		name := sheetName(g.Title, used)
		if first {
			f.SetSheetName("Sheet1", name)
			first = false
		} else if _, err := f.NewSheet(name); err != nil {
			return err
		}
		row := 1
		for i, line := range d.Banner {
			cell, _ := excelize.CoordinatesToCellName(1, row)
			f.SetCellValue(name, cell, line)
			if i == 0 {
				f.SetCellStyle(name, cell, cell, sTitle)
			} else {
				f.SetCellStyle(name, cell, cell, sNote)
			}
			row++
		}
		row++
		cell, _ := excelize.CoordinatesToCellName(1, row)
		f.SetCellValue(name, cell, g.Title)
		f.SetCellStyle(name, cell, cell, sGrid)
		row += 2

		f.SetColWidth(name, "A", "A", 14)
		hdr := row
		c, _ := excelize.CoordinatesToCellName(1, hdr)
		f.SetCellValue(name, c, "Day")
		f.SetCellStyle(name, c, c, sHead)
		for pi, h := range g.Heads {
			c, _ := excelize.CoordinatesToCellName(pi+2, hdr)
			f.SetCellValue(name, c, h.Label+"\n"+h.Time)
			if h.Break {
				f.SetCellStyle(name, c, c, sBreakHead)
			} else {
				f.SetCellStyle(name, c, c, sHead)
			}
			col, _ := excelize.ColumnNumberToName(pi + 2)
			f.SetColWidth(name, col, col, 22)
		}
		f.SetRowHeight(name, hdr, 32)
		row++
		for _, r := range g.Rows {
			c, _ := excelize.CoordinatesToCellName(1, row)
			f.SetCellValue(name, c, r.Day)
			f.SetCellStyle(name, c, c, sDay)
			f.SetRowHeight(name, row, 84)
			for pi, cl := range r.Cells {
				if cl.Skip {
					continue
				}
				c, _ := excelize.CoordinatesToCellName(pi+2, row)
				switch {
				case cl.E != nil:
					f.SetCellValue(name, c, strings.Join(lines(cl), "\n"))
					st := sLecture
					if cl.E.IsLab {
						st = sLab
					}
					end := c
					if span := max(cl.Span, 1); span > 1 {
						end, _ = excelize.CoordinatesToCellName(pi+1+span, row)
						f.MergeCell(name, c, end)
					}
					f.SetCellStyle(name, c, end, st)
				case cl.Break:
					f.SetCellStyle(name, c, c, sBreak)
				default:
					f.SetCellStyle(name, c, c, sEmpty)
				}
			}
			row++
		}
		f.SetPageLayout(name, &excelize.PageLayoutOptions{Orientation: ptr("landscape"), Size: ptr(9)})
		f.SetSheetProps(name, &excelize.SheetPropsOptions{FitToPage: ptr(true)})
		f.SetPanes(name, &excelize.Panes{Freeze: true, XSplit: 1, YSplit: hdr, TopLeftCell: fmt.Sprintf("B%d", hdr+1), ActivePane: "bottomRight"})
	}

	// flat list
	flat := sheetName("All sessions", used)
	if first {
		f.SetSheetName("Sheet1", flat)
	} else if _, err := f.NewSheet(flat); err != nil {
		return err
	}
	heads := []string{"Day", "From", "To", "Periods", "Code", "Subject", "Teacher", "Room", "Classes", "Retake classes", "Lab", "Source"}
	widths := []float64{12, 8, 8, 8, 12, 28, 26, 14, 28, 24, 6, 9}
	for i, h := range heads {
		c, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(flat, c, h)
		f.SetCellStyle(flat, c, c, sHead)
		col, _ := excelize.ColumnNumberToName(i + 1)
		f.SetColWidth(flat, col, col, widths[i])
	}
	for i, s := range d.Sessions {
		lab := ""
		if s.Lab {
			lab = "yes"
		}
		vals := []any{s.Day, s.From, s.To, s.Periods, s.Code, s.Subject, s.Teacher, s.Room, s.Classes, s.Retake, lab, s.Source}
		for j, v := range vals {
			c, _ := excelize.CoordinatesToCellName(j+1, i+2)
			f.SetCellValue(flat, c, v)
		}
	}
	if n := len(d.Sessions); n > 0 {
		end, _ := excelize.CoordinatesToCellName(len(heads), n+1)
		f.AutoFilter(flat, "A1:"+end, nil)
	}
	f.SetPanes(flat, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	if idx, err := f.GetSheetIndex(flat); err == nil && len(d.Grids) == 0 {
		f.SetActiveSheet(idx)
	}
	return f.Write(w)
}

func ptr[T any](v T) *T { return &v }
