package ocr

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/media/ocr/tsvv1"
)

type Word = tsvv1.Word

type Document struct {
	SourceRef   string   `json:"source_ref"`
	Method      string   `json:"method"`
	Languages   []string `json:"languages"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	Text        string   `json:"text"`
	Words       []Word   `json:"words"`
	Truncated   bool     `json:"truncated"`
	DocumentRef string   `json:"document_ref,omitempty"`
}

func parseTSV(raw []byte, width, height int, languages []string) (Document, error) {
	parsed, err := tsvv1.Parse(raw, width, height)
	d := Document{
		Method: "ocr", Languages: append([]string(nil), languages...), Width: width, Height: height,
		Words: parsed.Words, Text: parsed.Text, Truncated: parsed.Truncated,
	}
	if err != nil {
		return d, ErrUnavailable
	}
	return d, nil
}

// Preview bounds both UTF-8 text and geometry. The full structured document is
// saved by the ordinary Tool output transaction before this ref is exposed.
func (d Document) Preview(ref string) string {
	d.DocumentRef = ref
	if len(d.Text) > 2048 {
		d.Text = clip(d.Text, 2048)
		d.Truncated = true
	}
	if len(d.Words) > 16 {
		d.Words = append([]Word(nil), d.Words[:16]...)
		d.Truncated = true
	} else {
		d.Words = append([]Word{}, d.Words...)
	}
	for i := range d.Words {
		if len(d.Words[i].Text) > 128 {
			d.Words[i].Text = clip(d.Words[i].Text, 128)
			d.Truncated = true
		}
	}
	raw, _ := json.Marshal(d)
	return string(raw)
}
func clip(s string, n int) string {
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
