CREATE TABLE rsi_retention (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  graph_seconds INTEGER NOT NULL CHECK(graph_seconds>=0),
  candidate_seconds INTEGER NOT NULL CHECK(candidate_seconds>=0)
);
INSERT INTO rsi_retention VALUES(1,0,0);

CREATE TABLE rsi_graph_expiry (
  revision TEXT PRIMARY KEY REFERENCES rsi_graph(revision) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL,
  next_attempt INTEGER NOT NULL
);
CREATE INDEX rsi_graph_expiry_due ON rsi_graph_expiry(next_attempt,revision);
CREATE TABLE rsi_candidate_expiry (
  candidate_id TEXT PRIMARY KEY REFERENCES rsi_candidate(candidate_id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL
);
CREATE INDEX rsi_candidate_expiry_due ON rsi_candidate_expiry(expires_at,candidate_id);

CREATE INDEX rsi_graph_lifecycle ON rsi_audit(reference,sequence)
 WHERE kind IN('graph.prepared','graph.abandoned','graph.expired');
CREATE UNIQUE INDEX rsi_candidate_expired ON rsi_audit(reference) WHERE kind='candidate.expired';
CREATE INDEX rsi_candidate_target ON rsi_candidate(target);
CREATE INDEX rsi_candidate_baseline ON rsi_candidate(json_extract(candidate_json,'$.baseline'));
CREATE INDEX rsi_decision_candidate ON rsi_decision(candidate_id);
CREATE INDEX rsi_activation_target ON rsi_activation(json_extract(receipt_json,'$.graph_revision'));
CREATE INDEX rsi_activation_previous ON rsi_activation(json_extract(receipt_json,'$.previous_graph_revision'));

DROP TRIGGER rsi_graph_immutable_delete;
CREATE TRIGGER rsi_graph_immutable_delete BEFORE DELETE ON rsi_graph
 WHEN coalesce((SELECT kind FROM rsi_audit WHERE reference=OLD.revision
                AND kind IN('graph.prepared','graph.abandoned','graph.expired') ORDER BY sequence DESC LIMIT 1),'')
      NOT IN('graph.abandoned','graph.expired')
   OR EXISTS(SELECT 1 FROM rsi_activation WHERE json_extract(receipt_json,'$.graph_revision')=OLD.revision
                                            OR json_extract(receipt_json,'$.previous_graph_revision')=OLD.revision)
   OR EXISTS(SELECT 1 FROM rsi_candidate WHERE json_extract(candidate_json,'$.baseline')=OLD.revision)
 BEGIN SELECT RAISE(ABORT,'retained plugin graph'); END;
