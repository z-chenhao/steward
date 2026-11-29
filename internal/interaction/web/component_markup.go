package web

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Cards image and link targets are Host-mediated. The fragment only supplies
// inert markup, separate from the accepted runtime.
func cardsMarkup(source string) string {
	return componentMarkup(source,
		" section article div h3 span p button a img svg path ",
		" class type disabled loading alt data-slot data-selected data-card-image data-card-text viewbox width height fill stroke stroke-width stroke-linecap stroke-linejoin d ")
}

// Table markup is inert. Candidate policy runs separately in a Worker.
func tableMarkup(source string) string {
	return componentMarkup(source,
		" section div p button table caption thead tbody tr th td svg path template ",
		" class type disabled role tabindex scope data-numeric data-table-facts data-table-sort-icon viewbox width height fill stroke stroke-width stroke-linecap stroke-linejoin d ")
}

func componentMarkup(source, tags, attributes string) string {
	nodes, err := html.ParseFragment(strings.NewReader(source), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return ""
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, node := range nodes {
		root.AppendChild(node)
	}
	var clean func(*html.Node)
	clean = func(parent *html.Node) {
		for node := parent.FirstChild; node != nil; {
			next := node.NextSibling
			if node.Type == html.ElementNode {
				if !strings.Contains(tags, " "+node.Data+" ") {
					parent.RemoveChild(node)
					node = next
					continue
				}
				attrs := node.Attr[:0]
				for _, attr := range node.Attr {
					key := strings.ToLower(attr.Key)
					if strings.HasPrefix(key, "aria-") || strings.Contains(attributes, " "+key+" ") {
						attrs = append(attrs, attr)
					}
				}
				node.Attr = attrs
				clean(node)
			} else if node.Type != html.TextNode {
				parent.RemoveChild(node)
			}
			node = next
		}
	}
	clean(root)
	var out bytes.Buffer
	for node := root.FirstChild; node != nil; node = node.NextSibling {
		if err := html.Render(&out, node); err != nil {
			return ""
		}
	}
	return out.String()
}
