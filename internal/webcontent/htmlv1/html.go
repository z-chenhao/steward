// Package htmlv1 decodes the original simple HTML title and text.
package htmlv1

import (
	"strings"

	"github.com/z-chenhao/assistant/internal/webcontent/textlimit"
	"golang.org/x/net/html"
)

func Parse(raw string) (string, string) {
	doc, e := html.Parse(strings.NewReader(raw))
	if e != nil {
		return "", ""
	}
	var title, body strings.Builder
	var visit func(*html.Node, bool)
	visit = func(n *html.Node, inTitle bool) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "svg", "nav", "footer", "form", "iframe", "template", "head":
				if n.Data == "head" {
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Data == "title" {
							visit(c, true)
						}
					}
				}
				return
			}
			if n.Data == "title" {
				inTitle = true
			}
		}
		if n.Type == html.TextNode {
			if inTitle {
				title.WriteString(n.Data)
			} else {
				body.WriteString(n.Data)
				body.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, inTitle)
		}
	}
	visit(doc, false)
	return textlimit.Prefix(strings.Join(strings.Fields(title.String()), " "), 1024), strings.Join(strings.Fields(body.String()), " ")
}
