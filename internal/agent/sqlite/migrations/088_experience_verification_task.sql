CREATE TABLE experience_verification_task (
 task_id TEXT PRIMARY KEY REFERENCES task(task_id),
 candidate_id TEXT NOT NULL REFERENCES skill_candidate(candidate_id),
 method_hash TEXT NOT NULL,
 request_key TEXT NOT NULL,
 review_version INTEGER NOT NULL CHECK(review_version>0),
 UNIQUE(candidate_id,request_key)
) STRICT;
CREATE TRIGGER experience_verification_task_immutable BEFORE UPDATE ON experience_verification_task
 BEGIN SELECT RAISE(ABORT,'immutable experience verification task'); END;
CREATE TRIGGER experience_verification_task_retained BEFORE DELETE ON experience_verification_task
 BEGIN SELECT RAISE(ABORT,'retain experience verification task'); END;
