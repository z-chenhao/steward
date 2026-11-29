package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
)

func (s *Server) planPreview(w http.ResponseWriter, r *http.Request) {
	readComponentPreview(s, w, r, false, func(p ui.Preview) (map[int]ui.PlanView, bool) {
		return p.PlanViews, p.PlanManaged
	}, func(view ui.PlanView, styles []byte) {
		view.Styles = styles
		renderPlanView(w, r, view, true)
	})
}

func (s *Server) cardsPreview(w http.ResponseWriter, r *http.Request) {
	readComponentPreview(s, w, r, false, func(p ui.Preview) (map[int]ui.CardsView, bool) {
		return p.CardsViews, p.CardsManaged
	}, func(view ui.CardsView, styles []byte) {
		renderReadonlyView(w, r, ui.PlanView{
			HTML: view.HTML, CSS: view.CSS, Styles: styles, CompactMaxWidth: view.CompactMaxWidth,
		}, true, "Cards preview", cardsMarkup(view.HTML))
	})
}

func (s *Server) tablePreview(w http.ResponseWriter, r *http.Request) {
	readComponentPreview(s, w, r, true, func(p ui.Preview) (map[int]ui.TableView, bool) {
		return p.TableViews, p.TableManaged
	}, func(view ui.TableView, styles []byte) {
		view.Styles = styles
		renderTableFrame(w, r, view, true)
	})
}

func (s *Server) chartPreview(w http.ResponseWriter, r *http.Request) {
	readComponentPreview(s, w, r, true, func(p ui.Preview) (map[int]ui.ChartView, bool) {
		return p.ChartViews, p.ChartManaged
	}, func(view ui.ChartView, _ []byte) {
		renderChartPolicyFrame(w, r, view, true)
	})
}

// Protect the private draft on both sides of the frozen-style read. Component
// rendering starts only after confirming the same Run and revision still own it.
func readComponentPreview[V any](s *Server, w http.ResponseWriter, r *http.Request, strictQuery bool, views func(ui.Preview) (map[int]V, bool), render func(V, []byte)) {
	query, parseErr := url.ParseQuery(r.URL.RawQuery)
	if strictQuery && (parseErr != nil || !validComponentPreviewQuery(query)) {
		fail(w, 400)
		return
	}
	index, indexErr := strconv.Atoi(query.Get("component"))
	revision, revisionErr := strconv.ParseUint(query.Get("revision"), 10, 64)
	if indexErr != nil || index < 0 || strconv.Itoa(index) != query.Get("component") ||
		strictQuery && (index > 15 || revisionErr != nil || strconv.FormatUint(revision, 10) != query.Get("revision")) {
		fail(w, 404)
		return
	}
	key, itemKey := query.Get("key"), query.Get("item")
	p := &s.uiPreviews
	p.mu.Lock()
	runID := p.runID
	var view V
	found := false
	if p.isDraft(key, revision) {
		for _, item := range p.frame.Items {
			if item.Key != itemKey {
				continue
			}
			components, managed := views(item.Preview)
			if managed {
				view, found = components[index]
				break
			}
		}
	}
	p.mu.Unlock()
	if !found {
		fail(w, 404)
		return
	}

	reader, ok := s.Core.(interface {
		UIPreviewStyles(context.Context, string) ([]byte, bool, error)
	})
	if !ok {
		fail(w, 503)
		return
	}
	styles, managed, err := reader.UIPreviewStyles(r.Context(), runID)
	if err != nil || !managed || len(styles) == 0 {
		fail(w, 503)
		return
	}
	p.mu.Lock()
	current := p.isDraft(key, revision) && p.runID == runID
	p.mu.Unlock()
	if !current {
		fail(w, 404)
		return
	}
	render(view, styles)
}

func validComponentPreviewQuery(query url.Values) bool {
	for _, key := range []string{"key", "item", "component", "revision"} {
		if len(query[key]) != 1 {
			return false
		}
	}
	for key, values := range query {
		if len(values) != 1 {
			return false
		}
		switch key {
		case "key", "item", "component", "revision", "theme":
		default:
			return false
		}
	}
	return true
}

// Caller holds p.mu.
func (p *uiPreview) isDraft(key string, revision uint64) bool {
	return p.frame.State == "draft" && p.frame.Key == key && p.frame.Revision == revision
}
