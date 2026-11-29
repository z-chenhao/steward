package terminalinterface

import (
	"context"
	"errors"
	"github.com/z-chenhao/assistant/internal/plugin/terminalinterface/contract"
	"github.com/z-chenhao/assistant/internal/plugin/terminalinterface/legacyv1"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func View() contract.Copy { return legacyv1.View() }

func Choose(f contract.ChoiceFacts) contract.Choice { return legacyv1.Choose(f) }

func Project(q contract.Query) (contract.Result, error) {
	if q.Operation == "view" && q.Facts == nil {
		v := View()
		return contract.Result{View: &v}, nil
	}
	if q.Operation != "choose-model" || q.Facts == nil {
		return contract.Result{}, errors.New("invalid terminal operation")
	}
	f := *q.Facts
	if f.Count < 0 || f.Exact < -1 || f.Exact >= f.Count || f.Number < -1 || f.Number >= f.Count {
		return contract.Result{}, errors.New("invalid terminal facts")
	}
	c := Choose(f)
	return contract.Result{Choice: &c}, nil
}
func Plugin() rsiplugin.Handlers {
	return rsiplugin.Handlers{PluginID: contract.PluginID, Version: "1.0.0", Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){contract.Service: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
		var q contract.Query
		if err := rsiplugin.Decode(call.Input, &q); err != nil {
			return rsiplugin.Result{}, err
		}
		out, err := Project(q)
		if err != nil {
			return rsiplugin.Result{}, err
		}
		return rsiplugin.JSONResult(ctx, out)
	}}}
}
