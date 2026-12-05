package export

import (
	_ "embed"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
)

//go:embed fonts/DejaVuSans.ttf
var fontRegular []byte

//go:embed fonts/DejaVuSans-Bold.ttf
var fontBold []byte

type rgb struct{ r, g, b int }

var (
	colLecture = rgb{232, 240, 254}
	colLab     = rgb{255, 241, 214}
	colBreak   = rgb{227, 229, 234}
	colHead    = rgb{238, 240, 244}
	colLine    = rgb{170, 176, 188}
)

func fill(p *fpdf.Fpdf, c rgb) { p.SetFillColor(c.r, c.g, c.b) }

// fit shortens text with an ellipsis so it never spills out of a cell.
func fit(p *fpdf.Fpdf, s string, w float64) string {
	s = PrepareRTL(strings.TrimSpace(s))
	if p.GetStringWidth(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if t := string(r) + "…"; p.GetStringWidth(t) <= w {
			return t
		}
	}
	return string(r)
}

// PDF writes one landscape A4 page per grid.
func PDF(w io.Writer, d Doc) error {
	p := fpdf.New("L", "mm", "A4", "")
	p.SetMargins(10, 10, 10)
	p.SetAutoPageBreak(false, 0)
	reg, bold := fontRegular, fontBold
	// PDF_FONT_REGULAR / PDF_FONT_BOLD replace the bundled font, for example with
	// Noto Naskh Arabic, which has every Urdu and Arabic letter.
	if path := os.Getenv("PDF_FONT_REGULAR"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			reg, bold = b, b
		} else {
			log.Printf("PDF_FONT_REGULAR %s: %v (using the bundled font)", path, err)
		}
	}
	if path := os.Getenv("PDF_FONT_BOLD"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			bold = b
		} else {
			log.Printf("PDF_FONT_BOLD %s: %v", path, err)
		}
	}
	p.AddUTF8FontFromBytes("DejaVu", "", reg)
	p.AddUTF8FontFromBytes("DejaVu", "B", bold)
	p.SetTitle(firstOr(d.Banner, "Timetable"), true)
	p.SetCreator("timetable", true)
	p.AliasNbPages("{nb}")
	stamp := time.Now().Format("2 Jan 2006 15:04")
	p.SetFooterFunc(func() {
		p.SetY(-8)
		p.SetFont("DejaVu", "", 7)
		p.SetTextColor(110, 110, 110)
		p.CellFormat(0, 4, fmt.Sprintf("Generated %s", stamp), "", 0, "L", false, 0, "")
		p.CellFormat(0, 4, fmt.Sprintf("Page %d of {nb}", p.PageNo()), "", 0, "R", false, 0, "")
	})

	if len(d.Grids) == 0 {
		p.AddPage()
		p.SetFont("DejaVu", "", 11)
		p.Cell(0, 8, "There is nothing to show yet.")
	}
	for _, g := range d.Grids {
		p.AddPage()
		p.SetTextColor(20, 24, 35)
		y := 10.0
		for i, line := range d.Banner {
			size, style := 8.0, ""
			if i == 0 {
				size, style = 15, "B"
			}
			p.SetFont("DejaVu", style, size)
			p.SetXY(10, y)
			p.CellFormat(277, size*0.5, fit(p, line, 277), "", 0, "L", false, 0, "")
			y += size*0.5 + 0.8
		}
		y += 2
		p.SetFont("DejaVu", "B", 12)
		p.SetXY(10, y)
		p.CellFormat(277, 7, fit(p, g.Title, 277), "", 0, "L", false, 0, "")
		y += 9

		nP := len(g.Heads)
		if nP == 0 {
			continue
		}
		dayW := 24.0
		colW := (277 - dayW) / float64(nP)
		headH := 11.0
		avail := 200 - y - headH
		rowH := avail / float64(max(len(g.Rows), 1))
		if rowH > 30 {
			rowH = 30
		}

		p.SetDrawColor(colLine.r, colLine.g, colLine.b)
		p.SetLineWidth(0.2)
		// heading row
		x := 10.0
		fill(p, colHead)
		p.SetFont("DejaVu", "B", 8)
		p.Rect(x, y, dayW, headH, "FD")
		p.SetXY(x, y)
		p.CellFormat(dayW, headH, "Day", "", 0, "C", false, 0, "")
		x += dayW
		for _, h := range g.Heads {
			if h.Break {
				fill(p, colBreak)
			} else {
				fill(p, colHead)
			}
			p.Rect(x, y, colW, headH, "FD")
			p.SetFont("DejaVu", "B", 8)
			p.SetXY(x, y+1.2)
			p.CellFormat(colW, 4, fit(p, h.Label, colW-1), "", 0, "C", false, 0, "")
			p.SetFont("DejaVu", "", 6)
			p.SetXY(x, y+5.6)
			p.CellFormat(colW, 4, fit(p, h.Time, colW-1), "", 0, "C", false, 0, "")
			x += colW
		}
		y += headH

		for _, row := range g.Rows {
			fill(p, colHead)
			p.Rect(10, y, dayW, rowH, "FD")
			p.SetFont("DejaVu", "B", 9)
			p.SetXY(10, y)
			p.CellFormat(dayW, rowH, row.Day, "", 0, "C", false, 0, "")
			x := 10 + dayW
			for pi := 0; pi < len(row.Cells); pi++ {
				c := row.Cells[pi]
				switch {
				case c.Skip:
					continue
				case c.E != nil:
					span := max(c.Span, 1)
					w := colW * float64(span)
					if c.E.IsLab {
						fill(p, colLab)
					} else {
						fill(p, colLecture)
					}
					p.Rect(x, y, w, rowH, "FD")
					cy := y + 1
					for li, t := range lines(c) {
						size, style := 6.5, ""
						if li == 0 {
							size, style = 8, "B"
						}
						lh := size * 0.43
						if cy+lh > y+rowH {
							break
						}
						p.SetFont("DejaVu", style, size)
						p.SetXY(x+0.8, cy)
						p.CellFormat(w-1.6, lh, fit(p, t, w-1.6), "", 0, "L", false, 0, "")
						cy += lh + 0.4
					}
				case c.Break:
					fill(p, colBreak)
					p.Rect(x, y, colW, rowH, "FD")
				default:
					p.Rect(x, y, colW, rowH, "D")
				}
				x += colW * float64(max(c.Span, 1))
			}
			y += rowH
		}
	}
	return p.Output(w)
}

func firstOr(xs []string, def string) string {
	if len(xs) > 0 {
		return xs[0]
	}
	return def
}
