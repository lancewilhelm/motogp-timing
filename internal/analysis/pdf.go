// Package analysis turns the official "Analysis.pdf" timing documents into
// one row per lap.
package analysis

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/ledongthuc/pdf"
)

const (
	// splitX separates the two columns of an A4 portrait page (595pt wide).
	// Left-column speeds end near x=290; right-column lap numbers start near x=300.
	splitX = 295.0
	// wordGap is the largest gap between glyphs that still counts as one word.
	wordGap = 3.0
	// lineTol groups words whose baselines are this close into one line.
	// Rows are about 12pt apart.
	lineTol = 4.0
)

type glyph struct {
	s          string
	x, y, w, z float64
	code       byte
	font       string
}

type word struct {
	text string
	x, y float64
}

type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) mul(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func translate(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }

type pageFont struct {
	name string
	font pdf.Font
	enc  pdf.TextEncoding
}

// pageGlyphs walks the page's content stream and returns every drawn glyph with
// its position. The library's own Content() adds a spurious glyph after each
// TJ array in these PDFs, so text positioning is tracked here instead.
func pageGlyphs(p pdf.Page) (out []glyph, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("read page text: %v", r)
		}
	}()
	fonts := map[string]*pageFont{}
	var (
		ctm              = identity
		stack            []matrix
		tm, tlm          = identity, identity
		cur              *pageFont
		size, tc, tw, tl float64
		th               = 1.0
		rise             float64
	)
	show := func(s string) {
		if cur == nil {
			return
		}
		for i := 0; i < len(s); i++ {
			code := s[i]
			w0 := cur.font.Width(int(code)) / 1000
			trm := matrix{size * th, 0, 0, size, 0, rise}.mul(tm).mul(ctm)
			out = append(out, glyph{s: cur.enc.Decode(string([]byte{code})), x: trm[4], y: trm[5], w: w0 * trm[0], z: size, code: code, font: cur.name})
			adv := w0*size + tc
			if code == ' ' {
				adv += tw
			}
			tm = translate(adv*th, 0).mul(tm)
		}
	}
	nextLine := func(x, y float64) {
		tlm = translate(x, y).mul(tlm)
		tm = tlm
	}
	op := func(stk *pdf.Stack, op string) {
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		num := func(i int) float64 {
			if i < len(args) {
				return args[i].Float64()
			}
			return 0
		}
		switch op {
		case "q":
			stack = append(stack, ctm)
		case "Q":
			if n := len(stack); n > 0 {
				ctm, stack = stack[n-1], stack[:n-1]
			}
		case "cm":
			if len(args) == 6 {
				ctm = matrix{num(0), num(1), num(2), num(3), num(4), num(5)}.mul(ctm)
			}
		case "BT":
			tm, tlm = identity, identity
		case "Tf":
			if len(args) == 2 {
				name := args[0].Name()
				if fonts[name] == nil {
					f := p.Font(name)
					fonts[name] = &pageFont{name: name, font: f, enc: f.Encoder()}
				}
				cur, size = fonts[name], num(1)
			}
		case "Tc":
			tc = num(0)
		case "Tw":
			tw = num(0)
		case "Tz":
			th = num(0) / 100
		case "TL":
			tl = num(0)
		case "Ts":
			rise = num(0)
		case "Td":
			nextLine(num(0), num(1))
		case "TD":
			tl = -num(1)
			nextLine(num(0), num(1))
		case "Tm":
			if len(args) == 6 {
				tlm = matrix{num(0), num(1), num(2), num(3), num(4), num(5)}
				tm = tlm
			}
		case "T*":
			nextLine(0, -tl)
		case "Tj":
			if len(args) == 1 {
				show(args[0].RawString())
			}
		case "'":
			nextLine(0, -tl)
			if len(args) == 1 {
				show(args[0].RawString())
			}
		case "\"":
			if len(args) == 3 {
				tw, tc = num(0), num(1)
				nextLine(0, -tl)
				show(args[2].RawString())
			}
		case "TJ":
			if len(args) == 1 && args[0].Kind() == pdf.Array {
				a := args[0]
				for i := 0; i < a.Len(); i++ {
					v := a.Index(i)
					if v.Kind() == pdf.String {
						show(v.RawString())
					} else {
						tm = translate(-v.Float64()/1000*size*th, 0).mul(tm)
					}
				}
			}
		}
	}
	// Interpret the Contents array as one stream: operations can span stream boundaries.
	pdf.Interpret(p.V.Key("Contents"), op)
	return out, nil
}

func glyphWords(gs []glyph) []word {
	var words []word
	var cur strings.Builder
	var start, prev glyph
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, word{text: cur.String(), x: start.x, y: start.y})
			cur.Reset()
		}
	}
	for i, g := range gs {
		if strings.TrimSpace(g.s) == "" {
			flush()
			continue
		}
		if cur.Len() > 0 && (i == 0 || math.Abs(g.y-prev.y) > 0.5 || g.x > prev.x+prev.w+wordGap || g.x < prev.x-0.5) {
			flush()
		}
		if cur.Len() == 0 {
			start = g
		}
		cur.WriteString(g.s)
		prev = g
	}
	flush()
	return words
}

// columnLines yields the page's text lines, left column top to bottom, then
// the right column.
func columnLines(words []word) []string {
	var lines []string
	for _, left := range []bool{true, false} {
		var col []word
		for _, w := range words {
			if (w.x < splitX) == left {
				col = append(col, w)
			}
		}
		sort.SliceStable(col, func(i, j int) bool { return col[i].y > col[j].y })
		var group []word
		emit := func() {
			if len(group) == 0 {
				return
			}
			sort.SliceStable(group, func(i, j int) bool { return group[i].x < group[j].x })
			parts := make([]string, len(group))
			for i, w := range group {
				parts[i] = w.text
			}
			lines = append(lines, strings.Join(parts, " "))
			group = group[:0]
		}
		for _, w := range col {
			if len(group) > 0 && group[0].y-w.y >= lineTol {
				emit()
			}
			group = append(group, w)
		}
		emit()
	}
	return lines
}

// Lines returns the text lines of every page of the PDF at path, in reading order.
func Lines(path string) ([]string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	var lines []string
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		gs, err := pageGlyphs(p)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", i, err)
		}
		lines = append(lines, columnLines(glyphWords(gs))...)
	}
	return lines, nil
}
