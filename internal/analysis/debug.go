package analysis

import (
	"fmt"

	"github.com/ledongthuc/pdf"
)

// DebugWords returns every word with its position, for troubleshooting layouts.
func DebugWords(path string, raw bool) ([]string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	for i := 1; i <= r.NumPage(); i++ {
		gs, err := pageGlyphs(r.Page(i))
		if err != nil {
			return nil, err
		}
		if raw {
			for _, g := range gs {
				out = append(out, fmt.Sprintf("p%d x=%.1f y=%.2f %q code=%d font=%s", i, g.x, g.y, g.s, g.code, g.font))
			}
			continue
		}
		for _, w := range glyphWords(gs) {
			out = append(out, fmt.Sprintf("p%d x=%.1f y=%.2f %q", i, w.x, w.y, w.text))
		}
	}
	return out, nil
}
