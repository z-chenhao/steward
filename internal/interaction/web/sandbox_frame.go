package web

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"strings"

	"golang.org/x/net/html"
)

const (
	frameWorkers = "worker-src blob:; "
	frameStyles  = "style-src 'unsafe-inline'; font-src data:; "
	frameNoImage = "img-src 'none'; "
	frameImages  = "img-src data: blob:; "
)

// The callers supply fixed directives for the resources their renderer needs.
func sandboxFrame(w http.ResponseWriter, resources string) (string, bool) {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		fail(w, 500)
		return "", false
	}
	nonce := base64.RawStdEncoding.EncodeToString(random[:])
	headers := w.Header()
	headers.Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'nonce-"+nonce+"'; "+resources+"connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'")
	headers.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), clipboard-read=(), clipboard-write=()")
	headers.Set("Origin-Agent-Cluster", "?1")
	headers.Set("Referrer-Policy", "no-referrer")
	return nonce, true
}

func serveFrameText(w http.ResponseWriter, r *http.Request, markup string, skipTemplates bool) bool {
	if r.Header.Get("Sec-Fetch-Dest") != "document" {
		return false
	}
	root, _ := html.Parse(strings.NewReader(markup))
	var parts []string
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if skipTemplates && n.Type == html.ElementNode && n.Data == "template" {
			return
		}
		if n.Type == html.TextNode && strings.TrimSpace(n.Data) != "" {
			parts = append(parts, n.Data)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	if root != nil {
		visit(root)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, strings.Join(parts, "\n"))
	return true
}

func frameTheme(r *http.Request) string {
	if r.URL.Query().Get("theme") == "dark" {
		return "dark"
	}
	return "light"
}
