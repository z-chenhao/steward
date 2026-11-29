package webcontent

import (
	"context"

	"github.com/z-chenhao/assistant/internal/webcontent/htmlv1"
)

type htmlParserKey struct{}
type HTMLParser func(context.Context, []byte) (string, string, error)

// WithHTMLParser binds only the original fetch operation's HTML decoder. It
// grants no URL, filesystem, model or database operation to the decoder.
func WithHTMLParser(ctx context.Context, parse HTMLParser) context.Context {
	return context.WithValue(ctx, htmlParserKey{}, parse)
}

// ParseHTML uses a frozen managed decoder when attached by the original owner.
// The remaining native entry is restricted to pre-parser Runs/unbundled carriers.
// Errors from a managed decoder never fall back to the legacy recipe.
func ParseHTML(ctx context.Context, data []byte) (string, string, error) {
	if parse, ok := ctx.Value(htmlParserKey{}).(HTMLParser); ok {
		return parse(ctx, data)
	}
	title, text := htmlv1.Parse(string(data))
	return title, text, nil
}
