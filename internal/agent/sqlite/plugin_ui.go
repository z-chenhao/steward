package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// uiPreparation keeps business interpretation outside the writer transaction.
// Host retains invocation authority, privacy fences and publication quotas.
type uiPreparation struct {
	managed bool
	views   [len(uiViewContributions)]struct {
		managed bool
		raw     json.RawMessage
	}
	args     string
	document string
	failure  string
	access   evidenceAccess
}

func (t *tools) prepareUI(ctx context.Context, inv tool.Invocation) (p uiPreparation, err error) {
	p.managed, err = t.runs.managedRunService(ctx, t.claim.RunID(), contract.Normalize)
	if err != nil || !p.managed {
		return p, err
	}
	for slot, view := range uiViewContributions {
		p.views[slot].managed, err = t.runs.managedRunService(ctx, t.claim.RunID(), view.service)
		if err != nil {
			return p, err
		}
	}
	needed := false
	err = t.runs.evidenceReadTx(ctx, func(tx *sql.Tx) error {
		kind, name, args, e := t.acceptedBuiltin(ctx, tx, inv)
		if e != nil {
			return e
		}
		if kind != "main" || name != ui.ShowName {
			return nil
		}
		p.args = args
		// Staging is already an accepted artifact. Recovery reuses its exact bytes.
		var saved string
		e = tx.QueryRowContext(ctx, `SELECT document_json FROM ui_widget WHERE invocation_id=? AND run_id=?`, inv.ID, t.claim.RunID()).Scan(&saved)
		if e == nil {
			p.document = saved
			for slot, view := range uiViewContributions {
				if p.views[slot].managed {
					if err := view.recover(ctx, tx, inv.ID, t.claim.RunID(), saved); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		needed = true
		return nil
	})
	if err != nil || !needed {
		return p, err
	}
	h, a, err := t.pureToolPolicyHost(ctx, inv)
	if err != nil {
		return p, err
	}
	p.access = a
	b, err := h.ServiceInstance(ctx, a.pluginGraph, contract.Normalize)
	if err != nil {
		return p, err
	}
	d, err := h.ServiceInstance(ctx, a.pluginGraph, contract.DefinitionContract)
	if err != nil {
		return p, err
	}
	if b.InstanceID != d.InstanceID || b.PackageDigest != d.PackageDigest {
		return p, rsi.ErrInvalid
	}
	raw, err := h.CallWithInput(ctx, rsiplugin.Execution{RunID: t.claim.RunID()}, b.InstanceID, contract.Normalize, "ui-normalize:"+inv.ID, []byte(`{}`), []rsi.InputData{{ID: contract.DocumentInput, Data: []byte(p.args)}})
	if err != nil {
		return p, err
	}
	var result contract.Result
	if err = rsiplugin.DecodeResult(raw, &result); err != nil {
		return p, err
	}
	if result.ErrorCode != "" {
		if result.ErrorCode != "INVALID_ARGUMENT" || result.DocumentJSON != "" || result.Readable != "" {
			return p, rsi.ErrInvalid
		}
		p.failure = result.ErrorCode
		return p, nil
	}
	if !json.Valid([]byte(result.DocumentJSON)) {
		return p, rsi.ErrInvalid
	}
	pkg, err := h.Catalog.Load(b.PackageDigest)
	if err != nil {
		return p, err
	}
	acceptedDocument, _, err := storedUIAtVersion(result.DocumentJSON, true, string(raw), pkg.Manifest.Version)
	if err != nil {
		return p, rsi.ErrInvalid
	}
	// Persist resource identity alongside normalization before staging. Reads can
	// resolve original resources without executing a later plugin version.
	raw, err = h.Call(ctx, rsiplugin.Execution{RunID: t.claim.RunID()}, d.InstanceID, contract.DefinitionContract, "ui-definition:"+inv.ID, []byte(`{}`))
	if err != nil {
		return p, err
	}
	var definition contract.Definition
	if err = rsiplugin.DecodeResult(raw, &definition); err != nil {
		return p, err
	}
	viewCtx, cancelViews := context.WithCancel(ctx)
	defer cancelViews()
	viewSem := make(chan struct{}, 3)
	var viewWG sync.WaitGroup
	var viewErrs [len(uiViewContributions)]error
	runView := func(slot int, fn func() error) {
		viewWG.Add(1)
		go func() {
			defer viewWG.Done()
			select {
			case viewSem <- struct{}{}:
				defer func() { <-viewSem }()
			case <-viewCtx.Done():
				viewErrs[slot] = viewCtx.Err()
				return
			}
			if e := fn(); e != nil {
				viewErrs[slot] = e
				cancelViews()
			}
		}()
	}
	for slot, view := range uiViewContributions {
		if p.views[slot].managed {
			runView(slot, func() error {
				raw, err := view.read(viewCtx, h, a.pluginGraph, b, result.DocumentJSON, acceptedDocument.Components)
				p.views[slot].raw = raw
				return err
			})
		}
	}
	viewWG.Wait()
	for _, e := range viewErrs {
		if e != nil {
			return p, e
		}
	}
	p.document = result.DocumentJSON
	return p, nil
}
