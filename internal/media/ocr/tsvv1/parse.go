// Package tsvv1 interprets the original bounded Tesseract TSV output.
package tsvv1

import (
	"bufio"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

var errInvalid = errors.New("invalid OCR engine output")

type Word struct {
	Text       string  `json:"text"`
	X          int     `json:"x"`
	Y          int     `json:"y"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	Confidence float64 `json:"confidence"` // Engine score, 0–100; not a probability.
}
type Output struct {
	Text      string
	Words     []Word
	Truncated bool
}

// The final TSV column is unquoted, untrusted text. Box coordinates must be
// within the original image.
func Parse(raw []byte, width, height int) (Output, error) {
	d := Output{Words: []Word{}}
	s := bufio.NewScanner(strings.NewReader(string(raw)))
	s.Buffer(make([]byte, 4096), 64<<10)
	if !s.Scan() || s.Text() != "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext" {
		return d, errInvalid
	}
	var text strings.Builder
	line := ""
	for s.Scan() {
		cols := strings.SplitN(s.Text(), "\t", 12)
		if len(cols) != 12 {
			return d, errInvalid
		}
		if cols[0] != "5" || strings.TrimSpace(cols[11]) == "" {
			continue
		}
		w := Word{Text: cols[11]}
		if !utf8.ValidString(w.Text) {
			return d, errInvalid
		}
		values := []*int{&w.X, &w.Y, &w.Width, &w.Height}
		for i, v := range values {
			n, err := strconv.Atoi(cols[6+i])
			if err != nil || n < 0 {
				return d, errInvalid
			}
			*v = n
		}
		if w.Width < 1 || w.Height < 1 || w.X > width-w.Width || w.Y > height-w.Height {
			return d, errInvalid
		}
		confidence, err := strconv.ParseFloat(cols[10], 64)
		if err != nil || math.IsNaN(confidence) || math.IsInf(confidence, 0) || confidence < 0 || confidence > 100 {
			return d, errInvalid
		}
		w.Confidence = confidence
		if len(d.Words) >= 4096 || text.Len()+len(w.Text)+1 > 128<<10 {
			d.Truncated = true
			break
		}
		current := strings.Join(cols[1:5], ":")
		if text.Len() > 0 {
			if current != line {
				text.WriteByte('\n')
			} else {
				text.WriteByte(' ')
			}
		}
		text.WriteString(w.Text)
		line = current
		d.Words = append(d.Words, w)
	}
	if s.Err() != nil {
		return d, errInvalid
	}
	d.Text = text.String()
	return d, nil
}
