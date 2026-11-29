package contract

import "github.com/z-chenhao/assistant/internal/media/ocr/tsvv1"

type Word = tsvv1.Word

type Document struct {
	Method    string   `json:"method"`
	Languages []string `json:"languages"`
	Width     int      `json:"width"`
	Height    int      `json:"height"`
	Text      string   `json:"text"`
	Words     []Word   `json:"words"`
	Truncated bool     `json:"truncated"`
}
