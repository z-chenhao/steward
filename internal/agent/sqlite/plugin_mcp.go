package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	appsmethods "github.com/z-chenhao/assistant/internal/plugin/appsmethods/contract"
	"github.com/z-chenhao/assistant/internal/plugin/mcpbridge/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/internal/tool/mcp"
)

// InvocationContext binds an external adapter to this accepted Run/CodeMode
// owner. The invocation ID is correlation only; each source release verifies
// the actual claim, persisted arguments, privacy epoch and original graph.
func (t *tools) InvocationContext(ctx context.Context, inv tool.Invocation) (context.Context, error) {
	if strings.HasPrefix(inv.Call.Name, appsmethods.ToolPrefix) {
		return t.appsInvocationContext(ctx, inv)
	}
	if !strings.HasPrefix(inv.Call.Name, "mcp__") {
		return ctx, nil
	}
	managed, err := t.runs.managedRunService(ctx, t.claim.RunID(), contract.Method)
	if err != nil || !managed {
		return ctx, err
	}
	if t.runs.plugins == nil {
		return mcp.WithMethod(ctx, nil), nil
	}
	h := t.runs.pluginHostWithFence(t.fence)
	return mcp.WithMethod(ctx, func(ctx context.Context, name, args string, source func(context.Context, string, contract.SourceRequest) (contract.SourceReply, error)) (contract.Plan, error) {
		check := t.connectorInvocationFence(inv, name, args, t.checkMCPResource)
		if err := check(ctx); err != nil {
			return contract.Plan{}, err
		}
		revision, err := requiredRunBinding(ctx, h.Store, t.claim.RunID())
		if err != nil {
			return contract.Plan{}, err
		}
		port := connectorSource(rsi.Resource{Contract: contract.Source,
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"phase":{"type":"string","enum":["list","call"]},"cursor":{"type":"string","maxLength":1048576}},"required":["phase","cursor"],"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","properties":{"next_cursor":{"type":"string","maxLength":1048576},"text":{"type":"array","items":{"type":"string","maxLength":1048576},"maxItems":65536},"is_error":{"type":"boolean"}},"required":["next_cursor","text","is_error"],"additionalProperties":false}`),
		}, check, source, func() { t.runs.host.boundary("after_mcp_source") })
		return driveConnectorMethod[contract.Plan](ctx, h, revision, contract.Method, json.RawMessage(`{}`), port, check,
			func() { t.runs.host.boundary("after_mcp_method") })
	}), nil
}

// The frozen tool grants a particular configured peer, not indefinite access
// after its configuration is removed/replaced. Namespace presentation remains
// independent: its source/description is deliberately absent from this hash.
func (t *tools) checkMCPResource(ctx context.Context, tx *sql.Tx, id string) error {
	var name, resource string
	err := tx.QueryRowContext(ctx, `SELECT i.tool_name,coalesce(json_extract(j.value,'$.resource_hash'),'')
FROM tool_invocation i JOIN run r USING(run_id) JOIN capability_snapshot c ON c.snapshot_id=r.capability_snapshot_id,json_each(c.tools_json) j
WHERE i.invocation_id=? AND i.run_id=? AND i.status='running' AND json_extract(j.value,'$.name')=i.tool_name`, id, t.claim.RunID()).Scan(&name, &resource)
	if err != nil {
		return err
	}
	current, exists := t.runs.registry.Resolve(name)
	if !strings.HasPrefix(name, "mcp__") || resource == "" || !exists || current.Spec.ResourceHash != resource {
		return rsi.ErrRevoked
	}
	return nil
}
