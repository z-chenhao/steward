package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/z-chenhao/assistant/internal/automation"
	"github.com/z-chenhao/assistant/internal/connectedapps"
	"github.com/z-chenhao/assistant/internal/rsi"
)

const dailyBriefPath = "/tasks/automation/daily-brief"

type dailyBriefOwner interface {
	DailyBrief(context.Context, string) (automation.DailyBriefView, error)
	ConfigureDailyBrief(context.Context, int64, string, string, string, bool) error
	GenerateDailyBrief(context.Context, string, string) error
}

func (s *Server) dailyBriefPage(ctx context.Context, r *http.Request, p *page) error {
	owner, ok := s.Core.(dailyBriefOwner)
	if !ok {
		return errPageNotFound
	}
	v, err := owner.DailyBrief(ctx, r.URL.Query().Get("date"))
	if errors.Is(err, connectedapps.ErrInvalid) {
		return automation.ErrInvalid
	}
	p.DailyBrief = &v
	return err
}

func (s *Server) dailyBriefAction(w http.ResponseWriter, r *http.Request) error {
	owner, ok := s.Core.(dailyBriefOwner)
	if !ok {
		fail(w, http.StatusNotFound)
		return nil
	}
	date := r.PostFormValue("date")
	action := r.PostFormValue("action")
	var err error
	switch action {
	case "generate":
		err = owner.GenerateDailyBrief(r.Context(), r.PostFormValue("grant"), date)
	case "authorize", "stop":
		rev, parseErr := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		if parseErr != nil || rev < 0 || action == "authorize" && (!r.PostForm.Has("calendar") || !r.PostForm.Has("mail")) {
			fail(w, http.StatusBadRequest)
			return nil
		}
		err = owner.ConfigureDailyBrief(r.Context(), rev, r.PostFormValue("calendar"), r.PostFormValue("mail"), r.PostFormValue("zone"), action == "stop")
	default:
		fail(w, http.StatusBadRequest)
		return nil
	}
	if err != nil {
		s.dailyBriefError(w, r, err, date)
		return nil
	}
	target := dailyBriefPath
	if action == "generate" {
		target += "?" + url.Values{"date": {date}}.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
	return nil
}

func (s *Server) dailyBriefError(w http.ResponseWriter, r *http.Request, err error, date string) {
	status, message := http.StatusServiceUnavailable, "The brief is unavailable. Try again later."
	switch {
	case errors.Is(err, connectedapps.ErrConflict):
		status, message = http.StatusConflict, "The brief settings changed. Review the current settings and try again."
	case errors.Is(err, connectedapps.ErrInvalid):
		status, message = http.StatusBadRequest, "Choose at least one account and a valid time zone or date."
	case errors.Is(err, connectedapps.ErrDenied), errors.Is(err, rsi.ErrRevoked):
		status, message = http.StatusForbidden, "The brief authorization changed. Review your sources before trying again."
	}
	r2 := r.Clone(r.Context())
	if _, err := time.Parse(time.DateOnly, date); err == nil && status != http.StatusBadRequest {
		r2.URL.RawQuery = url.Values{"date": {date}}.Encode()
	}
	p, err := s.page(r.Context(), r2)
	if err != nil {
		fail(w, status)
		return
	}
	p.Error = message
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	s.render(w, r, p)
}
