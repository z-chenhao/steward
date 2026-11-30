package web

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/z-chenhao/assistant/internal/artifact"
	"github.com/z-chenhao/assistant/internal/plugin/artifactworkbench/contract"
)

type taskArtifactRevisions interface {
	ViewTaskArtifactRevision(context.Context, artifact.TaskRevisionTarget) (artifact.TaskRevision, error)
	SaveTaskArtifactRevision(context.Context, artifact.TaskRevisionSave) (artifact.TaskRevisionReceipt, error)
}

type artifactRevisionPage struct {
	Name, Text, Task, Download, Current, Edit, Original, Previous, Latest string
	Notice, Error                                                         string
	Number                                                                int64
	Guard                                                                 *artifact.TaskRevisionGuard
	Draft                                                                 bool
}

func artifactRevisionURL(taskRef, artifactRef, reader string) string {
	return "/artifact/preview?" + (url.Values{"task": {taskRef}, "ref": {artifactRef}, "workbench_revision": {reader}}).Encode()
}

func (s *Server) taskArtifactRevision(w http.ResponseWriter, r *http.Request) bool {
	workbench, ok := s.Core.(taskArtifactRevisions)
	if !ok {
		return false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["task"]) != 1 || len(q["ref"]) != 1 || len(q["workbench_revision"]) != 1 {
		fail(w, http.StatusBadRequest)
		return true
	}
	for key, values := range q {
		if len(values) != 1 || key != "task" && key != "ref" && key != "workbench_revision" && key != "edit" && key != "saved" {
			fail(w, http.StatusBadRequest)
			return true
		}
	}
	target := artifact.TaskRevisionTarget{TaskRef: q.Get("task"), Ref: q.Get("ref")}
	reader := q.Get("workbench_revision")
	if r.Method == http.MethodPost {
		s.saveArtifactRevision(w, r, workbench, target, reader)
		return true
	}
	v, err := workbench.ViewTaskArtifactRevision(r.Context(), target)
	switch {
	case errors.Is(err, artifact.ErrUnsupported):
		fail(w, http.StatusUnsupportedMediaType)
	case errors.Is(err, artifact.ErrNotFound), errors.Is(err, artifact.ErrIntegrity):
		fail(w, http.StatusNotFound)
	case err != nil:
		fail(w, http.StatusServiceUnavailable)
	default:
		p := newArtifactRevisionPage(target, reader, v)
		notice := q.Get("saved")
		switch notice {
		case "new":
			p.Notice = "Revision saved."
		case "duplicate":
			p.Notice = "This revision was already saved."
		case "unchanged":
			p.Notice = "No changes to save."
		}
		status := http.StatusOK
		if q.Get("edit") == "1" {
			if v.Guard != nil {
				p.Guard = v.Guard
			} else if p.Latest != "" {
				status, p.Error = http.StatusConflict, "A newer revision exists. Open it to edit."
			} else {
				status, p.Error = http.StatusUnsupportedMediaType, "Editing is unavailable for this file."
			}
		}
		renderArtifactRevision(w, r, status, p)
	}
	return true
}

func newArtifactRevisionPage(target artifact.TaskRevisionTarget, reader string, v artifact.TaskRevision) artifactRevisionPage {
	link := func(ref string) string { return artifactRevisionURL(target.TaskRef, ref, reader) }
	p := artifactRevisionPage{
		Name: v.Artifact.Name, Number: v.Number, Text: v.Text, Task: taskURL(target.TaskRef), Current: link(v.Artifact.Ref),
		Download: "/artifact?" + (url.Values{"ref": {v.Artifact.Ref}}).Encode(),
	}
	if v.Guard != nil {
		p.Edit = p.Current + "&edit=1"
	}
	if v.Source != v.Artifact.Ref {
		p.Original = link(v.Source)
	}
	if v.Parent != "" && v.Parent != v.Source {
		p.Previous = link(v.Parent)
	}
	if v.Head != v.Artifact.Ref {
		p.Latest = link(v.Head)
	}
	return p
}

func (s *Server) saveArtifactRevision(w http.ResponseWriter, r *http.Request, workbench taskArtifactRevisions, target artifact.TaskRevisionTarget, reader string) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/x-www-form-urlencoded" {
		fail(w, http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6*contract.RevisionMaxBytes+4096)
	if err := r.ParseForm(); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge)
		} else {
			fail(w, http.StatusBadRequest)
		}
		return
	}
	for _, key := range []string{"graph", "policy", "privacy", "binding", "text"} {
		if len(r.PostForm[key]) != 1 || len(r.PostForm) != 5 {
			fail(w, http.StatusBadRequest)
			return
		}
	}
	graph := r.PostForm.Get("graph")
	policy, policyErr := strconv.ParseInt(r.PostForm.Get("policy"), 10, 64)
	epoch, epochErr := strconv.ParseInt(r.PostForm.Get("privacy"), 10, 64)
	binding, bindingErr := strconv.ParseInt(r.PostForm.Get("binding"), 10, 64)
	if !validModelReader(graph) || graph == "" || policyErr != nil || policy < 1 || epochErr != nil || epoch < 0 || bindingErr != nil || binding < 1 {
		fail(w, http.StatusBadRequest)
		return
	}
	guard := artifact.TaskRevisionGuard{Graph: graph, PolicyEpoch: policy, PrivacyEpoch: epoch, BindingVersion: binding}
	text := r.PostForm.Get("text")
	receipt, err := workbench.SaveTaskArtifactRevision(r.Context(), artifact.TaskRevisionSave{Target: target, Guard: guard, Text: text})
	if err == nil {
		saved := "new"
		if receipt.Reused {
			saved = "duplicate"
		} else if receipt.NoChange {
			saved = "unchanged"
		}
		http.Redirect(w, r, artifactRevisionURL(target.TaskRef, receipt.Ref, reader)+"&saved="+saved, http.StatusSeeOther)
		return
	}
	if errors.Is(err, artifact.ErrNotFound) || errors.Is(err, artifact.ErrIntegrity) {
		fail(w, http.StatusNotFound)
		return
	}
	v, readErr := workbench.ViewTaskArtifactRevision(r.Context(), target)
	if readErr != nil {
		fail(w, http.StatusNotFound)
		return
	}
	p := newArtifactRevisionPage(target, reader, v)
	p.Text, p.Draft = text, true
	status := http.StatusServiceUnavailable
	p.Error = "The revision could not be saved. Your draft is below."
	switch {
	case errors.Is(err, artifact.ErrConflict):
		status, p.Error = http.StatusConflict, "A newer revision was saved. Your draft is below. Open the latest revision to continue."
	case errors.Is(err, artifact.ErrLimit):
		status, p.Error = http.StatusRequestEntityTooLarge, "The revision exceeds the file size or storage limit. Your draft is below."
	case errors.Is(err, artifact.ErrUnsupported):
		status, p.Error = http.StatusUnsupportedMediaType, "Save as UTF-8 text without NUL characters. Your draft is below."
	}
	// Only the original still-valid form may submit the preserved draft.
	if v.Guard != nil && *v.Guard == guard {
		p.Guard = v.Guard
	}
	renderArtifactRevision(w, r, status, p)
}

func renderArtifactRevision(w http.ResponseWriter, r *http.Request, status int, p artifactRevisionPage) {
	var body bytes.Buffer
	data := struct {
		Language string
		artifactRevisionPage
	}{requestLanguage(r), p}
	if err := requestLayout(r).ExecuteTemplate(&body, "artifact-revision", data); err != nil {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", data.Language)
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}
