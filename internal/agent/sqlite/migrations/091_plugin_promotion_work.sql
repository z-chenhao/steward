CREATE TABLE rsi_promotion (
  candidate_id TEXT PRIMARY KEY REFERENCES rsi_candidate(candidate_id) ON DELETE CASCADE,
  decision_id TEXT NOT NULL REFERENCES rsi_decision(decision_id) ON DELETE CASCADE,
  next_attempt INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX rsi_promotion_due ON rsi_promotion(next_attempt,candidate_id);
