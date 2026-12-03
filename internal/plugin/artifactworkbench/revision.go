package artifactworkbench

import (
	"bytes"
	"context"
	"mime"
	"strings"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/plugin/artifactworkbench/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func revision(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	var request contract.RevisionRequest
	if err := rsiplugin.Decode(call.Input, &request); err != nil {
		return rsiplugin.Result{}, err
	}
	decision := contract.UnsupportedRevision
	kind, params, err := mime.ParseMediaType(request.MediaType)
	charset := params["charset"]
	if err == nil && (kind == "text/plain" || kind == "text/markdown") &&
		(charset == "" || strings.EqualFold(charset, "utf-8")) &&
		request.ByteSize <= contract.RevisionMaxBytes && len(call.Inputs) == 1 &&
		call.Inputs[0].ID == contract.RevisionInput && call.Inputs[0].Size <= contract.RevisionMaxBytes {
		body, err := rsiplugin.ReadInput(ctx, call.Inputs[0])
		if err != nil {
			return rsiplugin.Result{}, err
		}
		if utf8.Valid(body) && !bytes.ContainsRune(body, 0) {
			decision = contract.AcceptRevision
			if request.Unchanged {
				decision = contract.UnchangedRevision
			}
		}
	}
	return rsiplugin.JSONResult(ctx, contract.RevisionPlan{Decision: decision})
}
