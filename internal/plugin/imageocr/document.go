package imageocr

import (
	"github.com/z-chenhao/assistant/internal/media/ocr/tsvv1"
	"github.com/z-chenhao/assistant/internal/plugin/imageocr/contract"
)

func parseTSV(raw []byte, width, height int, languages []string) (contract.Document, error) {
	parsed, err := tsvv1.Parse(raw, width, height)
	return contract.Document{
		Method: "ocr", Languages: append([]string(nil), languages...), Width: width, Height: height,
		Words: parsed.Words, Text: parsed.Text, Truncated: parsed.Truncated,
	}, err
}
