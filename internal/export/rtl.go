package export

import (
	"os"
	"unicode"
)

// Right-to-left text (Arabic, Urdu, Persian, Hebrew) in PDFs.
//
// The PDF library draws glyphs left to right and knows nothing about Arabic
// joining or direction, so the text is prepared first:
//
//  1. shaping: each Arabic letter is replaced by the form it takes in its
//     place in the word (isolated, initial, medial or final), plus the lam-alef ligature;
//  2. reordering: the text is laid out in visual order (right to left for
//     Arabic runs, left to right for Latin letters and numbers).
//
// This covers names, subjects and room labels in timetable cells. It is a
// compact implementation of the parts of Unicode's bidirectional algorithm that
// such short texts need, not all of it.

type formSet struct{ iso, fin, ini, med rune }

var (
	forms   = map[rune]formSet{}
	lamAlef = map[rune][2]rune{}
)

func init() {
	for _, r := range arabicForms {
		forms[r[0]] = formSet{iso: r[1], fin: r[2], ini: r[3], med: r[4]}
	}
	for _, r := range lamAlefForms {
		lamAlef[r[0]] = [2]rune{r[1], r[2]}
	}
}

// The bundled DejaVu font lacks two Urdu letters, so they are drawn with their
// closest look-alikes unless a complete font is supplied (PDF_FONT_REGULAR).
var dejaVuGaps = map[rune]rune{0x06C1: 0x0647, 0x06C3: 0x0629, 0x06D2: 0x06CC, 0x06D3: 0x06CC}

func fontIsComplete() bool { return os.Getenv("PDF_FONT_REGULAR") != "" }

func isRTLRune(r rune) bool {
	return (r >= 0x0590 && r <= 0x08FF && !isArabicDigit(r)) || (r >= 0xFB1D && r <= 0xFDFF) || (r >= 0xFE70 && r <= 0xFEFF)
}

func isArabicDigit(r rune) bool { return (r >= 0x0660 && r <= 0x0669) || (r >= 0x06F0 && r <= 0x06F9) }

// joinClass: 'D' joins both sides, 'R' joins only the letter before it, 'T' is a mark that is skipped, 0 does not join.
func joinClass(r rune) byte {
	switch {
	case r == 0x0640 || r == 0x200D:
		return 'D'
	case r == 0x200C:
		return 0
	case unicode.Is(unicode.Mn, r):
		return 'T'
	}
	f, ok := forms[r]
	switch {
	case !ok:
		return 0
	case f.ini != 0 && f.med != 0:
		return 'D'
	case f.fin != 0:
		return 'R'
	}
	return 0
}

func shape(in []rune) []rune {
	out := make([]rune, 0, len(in))
	prevDual := false // the previous letter reaches forward to join this one
	// next finds the following character that is not a mark
	next := func(i int) (int, bool) {
		for j := i + 1; j < len(in); j++ {
			if joinClass(in[j]) != 'T' {
				return j, true
			}
		}
		return 0, false
	}
	for i := 0; i < len(in); i++ {
		r := in[i]
		class := joinClass(r)
		if class == 'T' {
			continue // vowel marks cannot be placed by the PDF library, so they are left out
		}
		if r == 0x200C || r == 0x200D {
			prevDual = r == 0x200D
			continue
		}
		if class == 0 {
			out = append(out, r)
			prevDual = false
			continue
		}
		if r == 0x0644 { // lam followed by an alef: one ligature
			if j, ok := next(i); ok {
				if l, isLig := lamAlef[in[j]]; isLig {
					if prevDual {
						out = append(out, l[1])
					} else {
						out = append(out, l[0])
					}
					i = j
					prevDual = false
					continue
				}
			}
		}
		nextJoins := false
		if class == 'D' {
			if j, ok := next(i); ok {
				c := joinClass(in[j])
				nextJoins = c == 'D' || c == 'R'
			}
		}
		f := forms[r]
		pick := func(form, fallback rune) rune {
			if form != 0 {
				return form
			}
			if fallback != 0 {
				return fallback
			}
			return r
		}
		switch {
		case r == 0x0640:
			out = append(out, r)
		case prevDual && nextJoins:
			out = append(out, pick(f.med, f.fin))
		case prevDual:
			out = append(out, pick(f.fin, f.iso))
		case nextJoins:
			out = append(out, pick(f.ini, f.iso))
		default:
			out = append(out, pick(f.iso, 0))
		}
		prevDual = class == 'D'
	}
	return out
}

var mirror = map[rune]rune{'(': ')', ')': '(', '[': ']', ']': '[', '{': '}', '}': '{', '<': '>', '>': '<', '«': '»', '»': '«'}

type kind int

const (
	kN kind = iota // neutral: space, punctuation
	kL             // left to right: Latin letters, digits
	kR             // right to left: Arabic, Hebrew
)

func classify(r rune) kind {
	switch {
	case isRTLRune(r):
		return kR
	case unicode.IsLetter(r) || unicode.IsDigit(r) || isArabicDigit(r):
		return kL
	}
	return kN
}

// reorder puts logical text into visual (left-to-right drawing) order.
func reorder(in []rune) []rune {
	kinds := make([]kind, len(in))
	para := kL
	for i, r := range in {
		kinds[i] = classify(r)
	}
	for _, k := range kinds {
		if k != kN {
			para = k
			break
		}
	}
	// neutrals take the direction of the text around them when both sides agree, else the paragraph's
	for i := 0; i < len(kinds); {
		if kinds[i] != kN {
			i++
			continue
		}
		j := i
		for j < len(kinds) && kinds[j] == kN {
			j++
		}
		before, after := para, para
		if i > 0 {
			before = kinds[i-1]
		}
		if j < len(kinds) {
			after = kinds[j]
		}
		k := para
		if before == after {
			k = before
		}
		for x := i; x < j; x++ {
			kinds[x] = k
		}
		i = j
	}
	type run struct {
		k    kind
		text []rune
	}
	var runs []run
	for i, r := range in {
		if len(runs) == 0 || runs[len(runs)-1].k != kinds[i] {
			runs = append(runs, run{k: kinds[i]})
		}
		runs[len(runs)-1].text = append(runs[len(runs)-1].text, r)
	}
	out := make([]rune, 0, len(in))
	emit := func(r run) {
		if r.k != kR {
			out = append(out, r.text...)
			return
		}
		for x := len(r.text) - 1; x >= 0; x-- {
			c := r.text[x]
			if m, ok := mirror[c]; ok {
				c = m
			}
			out = append(out, c)
		}
	}
	if para == kR {
		for i := len(runs) - 1; i >= 0; i-- {
			emit(runs[i])
		}
	} else {
		for _, r := range runs {
			emit(r)
		}
	}
	return out
}

// PrepareRTL turns logical text into what the PDF library must draw. Text with no
// right-to-left characters is returned untouched.
func PrepareRTL(s string) string {
	has := false
	for _, r := range s {
		if isRTLRune(r) {
			has = true
			break
		}
	}
	if !has {
		return s
	}
	rs := []rune(s)
	if !fontIsComplete() {
		for i, r := range rs {
			if sub, ok := dejaVuGaps[r]; ok {
				rs[i] = sub
			}
		}
	}
	return string(reorder(shape(rs)))
}
