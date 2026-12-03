CREATE TABLE artifact_revision (
 task_id TEXT NOT NULL REFERENCES task(task_id),
 source_ref TEXT NOT NULL REFERENCES artifact(artifact_ref),
 parent_ref TEXT NOT NULL REFERENCES artifact(artifact_ref),
 revision_ref TEXT PRIMARY KEY REFERENCES artifact(artifact_ref),
 revision_number INTEGER NOT NULL CHECK(revision_number>=2),
 UNIQUE(task_id,parent_ref),
 UNIQUE(task_id,source_ref,revision_number),
 CHECK(parent_ref<>revision_ref AND source_ref<>revision_ref),
 CHECK((revision_number=2)=(parent_ref=source_ref))
) STRICT;
CREATE TRIGGER artifact_revision_no_update BEFORE UPDATE ON artifact_revision
 BEGIN SELECT RAISE(ABORT,'immutable artifact revision'); END;
CREATE TRIGGER artifact_revision_no_delete BEFORE DELETE ON artifact_revision
 BEGIN SELECT RAISE(ABORT,'immutable artifact revision'); END;
