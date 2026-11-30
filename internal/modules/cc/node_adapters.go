package cc

import (
	"context"
	"os"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/engine"
)

// Per-node LoRA adapters (docs/llm/SPEC-tuned-models.md §5 B.6): a node's conversations run
// with its adapter applied, on the model the adapter was trained on.

// NodeAdapters lists the adapters trained on the model file with baseSHA256 whose file is on
// disk, by node id (llm.Module.NodeAdapters). Errors leave the engine without adapters: a
// node then answers as the stock model.
func (m *Module) NodeAdapters(ctx context.Context, baseSHA256 string) []engine.Adapter {
	rows, err := m.deps.DB.Read.QueryContext(ctx,
		`SELECT node_id, path FROM cc_node_adapters WHERE base_sha256 = ? ORDER BY node_id`, baseSHA256)
	if err != nil {
		m.deps.Log.Warn("cc: node adapters", "err", err)
		return nil
	}
	defer rows.Close()
	var out []engine.Adapter
	for rows.Next() {
		var a engine.Adapter
		if err := rows.Scan(&a.NodeID, &a.Path); err != nil {
			m.deps.Log.Warn("cc: node adapters", "err", err)
			return nil
		}
		if _, err := os.Stat(a.Path); err != nil {
			m.deps.Log.Warn("cc: node adapter file missing", "node_id", a.NodeID, "err", err)
			continue
		}
		out = append(out, a)
	}
	return out
}

// SetNodeAdapter makes path (a GGUF LoRA trained on the model file with baseSHA256) the node's
// adapter; an empty path removes it. The engine restarts with the new set.
// shortcut: a node deleted with its adapter (ON DELETE CASCADE) stays loaded, at scale 0,
// until the engine next restarts; notify from node removal if that memory matters.
func (m *Module) SetNodeAdapter(ctx context.Context, nodeID, baseSHA256, path string) error {
	var err error
	if path == "" {
		_, err = m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_node_adapters WHERE node_id = ?`, nodeID)
	} else {
		_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_node_adapters (node_id, base_sha256, path) VALUES (?, ?, ?)
			ON CONFLICT (node_id) DO UPDATE SET base_sha256 = excluded.base_sha256, path = excluded.path,
			created_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`, nodeID, baseSHA256, path)
	}
	if err == nil && m.AdaptersChanged != nil {
		m.AdaptersChanged()
	}
	return err
}
