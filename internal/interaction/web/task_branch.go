package web

import (
	"context"
	"math"
	"net/http"
	"strconv"

	"github.com/z-chenhao/assistant/internal/task"
)

type taskBranchActions interface {
	TaskBranchAvailable(context.Context) bool
	BranchTask(context.Context, task.BranchSource, string) (string, error)
	ContinueTaskBranch(context.Context, string, string, string) error
}

func taskDeliveryURL(source task.BranchSource) string {
	if !source.Valid() || source.Sequence == math.MaxInt64 {
		return ""
	}
	return taskURL(source.TaskRef) + "?delivery_before=" + strconv.FormatInt(source.Sequence+1, 10) +
		"#task-delivery-" + strconv.FormatInt(source.Sequence, 10)
}

func (s *Server) branchFromReply(w http.ResponseWriter, r *http.Request) error {
	core, ok := s.Core.(taskBranchActions)
	if !ok {
		fail(w, http.StatusNotFound)
		return nil
	}
	if !branchForm(r, "task_ref", "sequence", "source_id") {
		return task.ErrInvalid
	}
	seq, err := strconv.ParseInt(r.PostForm.Get("sequence"), 10, 64)
	if err != nil {
		return task.ErrInvalid
	}
	source := task.BranchSource{TaskRef: r.PostForm.Get("task_ref"), Sequence: seq}
	ref, err := core.BranchTask(r.Context(), source, r.PostForm.Get("source_id"))
	if err != nil {
		return err
	}
	http.Redirect(w, r, taskURL(ref), http.StatusSeeOther)
	return nil
}

func (s *Server) continueTaskBranch(w http.ResponseWriter, r *http.Request) error {
	core, ok := s.Core.(taskBranchActions)
	if !ok {
		fail(w, http.StatusNotFound)
		return nil
	}
	if !branchForm(r, "task_ref", "source_id", "instruction") {
		return task.ErrInvalid
	}
	ref := r.PostForm.Get("task_ref")
	if err := core.ContinueTaskBranch(r.Context(), ref, r.PostForm.Get("source_id"), r.PostForm.Get("instruction")); err != nil {
		return err
	}
	if s.Wake != nil {
		s.Wake()
	}
	http.Redirect(w, r, taskURL(ref), http.StatusSeeOther)
	return nil
}

func branchForm(r *http.Request, fields ...string) bool {
	if len(r.PostForm) != len(fields) {
		return false
	}
	for _, field := range fields {
		if len(r.PostForm[field]) != 1 {
			return false
		}
	}
	return true
}
