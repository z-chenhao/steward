CREATE UNIQUE INDEX rsi_graph_abandon_operation ON rsi_audit(json_extract(detail_json,'$.operation_id'))
 WHERE kind='graph.abandoned';

DROP TRIGGER rsi_graph_immutable_delete;
-- Domain facts with foreign keys retain their graphs automatically. Activation
-- history also pins published owner references that carry only a revision.
CREATE TRIGGER rsi_graph_immutable_delete BEFORE DELETE ON rsi_graph
 WHEN coalesce((SELECT kind FROM rsi_audit WHERE reference=OLD.revision
                AND kind IN('graph.prepared','graph.abandoned') ORDER BY sequence DESC LIMIT 1),'')!='graph.abandoned'
   OR EXISTS(SELECT 1 FROM rsi_activation WHERE json_extract(receipt_json,'$.graph_revision')=OLD.revision
                                            OR json_extract(receipt_json,'$.previous_graph_revision')=OLD.revision)
   OR EXISTS(SELECT 1 FROM rsi_candidate WHERE json_extract(candidate_json,'$.baseline')=OLD.revision)
 BEGIN SELECT RAISE(ABORT,'retained plugin graph'); END;
