package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"strings"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/artifact"
	artifactsqlite "github.com/z-chenhao/assistant/internal/artifact/sqlite"
	"github.com/z-chenhao/assistant/internal/interaction"
	"github.com/z-chenhao/assistant/internal/plugin/artifactworkbench/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	taskpolicy "github.com/z-chenhao/assistant/internal/task"
	tasksqlite "github.com/z-chenhao/assistant/internal/task/sqlite"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type taskRevisionAccess struct {
	scope artifact.Scope
	guard artifact.TaskRevisionGuard
}

func (s *Store) taskRevisionAccessTx(ctx context.Context, tx *sql.Tx, taskRef string) (taskRevisionAccess, error) {
	access := taskRevisionAccess{scope: artifact.Scope{UserID: s.OwnerID(), Owner: true}}
	err := tx.QueryRowContext(ctx, `SELECT t.task_id,t.agent_id,coalesce(p.epoch,0),
 coalesce(k.active_graph,''),k.epoch,b.version
 FROM task t JOIN agent_config c ON c.agent_id=t.agent_id AND c.singleton=1
 JOIN channel_binding b ON b.channel='web' AND b.subject=? AND b.destination=? AND b.enabled=1
 JOIN rsi_control k ON k.singleton=1 LEFT JOIN memory_privacy p ON p.agent_id=t.agent_id
 WHERE t.task_ref=?`, interaction.WebSubject, interaction.WebDestination, taskRef).Scan(
		&access.scope.TaskID, &access.scope.AgentID, &access.guard.PrivacyEpoch, &access.guard.Graph, &access.guard.PolicyEpoch, &access.guard.BindingVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return access, artifact.ErrNotFound
	}
	return access, err
}

func (s *Store) taskRevisionTx(ctx context.Context, tx *sql.Tx, scope artifact.Scope, target artifact.TaskRevisionTarget) (artifact.TaskRevision, error) {
	var v artifact.TaskRevision
	d, err := s.Artifacts().DescribeTx(ctx, tx, scope, target.Ref, true)
	if err != nil {
		return v, err
	}
	v.Artifact, v.Source, v.Head, v.Number = d, d.Ref, d.Ref, 1
	err = tx.QueryRowContext(ctx, `SELECT source_ref,parent_ref,revision_number FROM artifact_revision WHERE task_id=? AND revision_ref=?`, scope.TaskID, d.Ref).Scan(&v.Source, &v.Parent, &v.Number)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return v, err
	}
	linked, err := tasksqlite.ArtifactInTaskTx(ctx, tx, target.TaskRef, v.Source)
	if err != nil {
		return v, err
	}
	if !linked {
		return v, artifact.ErrNotFound
	}
	if v.Source != d.Ref {
		if _, err := s.Artifacts().DescribeTx(ctx, tx, scope, v.Source, true); err != nil {
			return v, err
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT revision_ref FROM artifact_revision WHERE task_id=? AND source_ref=? ORDER BY revision_number DESC LIMIT 1`, scope.TaskID, v.Source).Scan(&v.Head)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func validTaskRevisionTarget(target artifact.TaskRevisionTarget) bool {
	return taskpolicy.ValidRef(target.TaskRef) && strings.HasPrefix(target.Ref, "artifact:") && len(target.Ref) == len("artifact:")+64
}

func (s *Store) openTaskRevision(ctx context.Context, target artifact.TaskRevisionTarget) (artifact.TaskRevision, taskRevisionAccess, error) {
	var v artifact.TaskRevision
	var access taskRevisionAccess
	var opened *artifactsqlite.Opened
	if !validTaskRevisionTarget(target) {
		return v, access, artifact.ErrNotFound
	}
	err := s.ReadTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		if access, err = s.taskRevisionAccessTx(ctx, tx, target.TaskRef); err != nil {
			return err
		}
		if v, err = s.taskRevisionTx(ctx, tx, access.scope, target); err != nil {
			return err
		}
		mediaType, _, err := mime.ParseMediaType(v.Artifact.MediaType)
		if err != nil || v.Artifact.ByteSize > contract.RevisionMaxBytes ||
			!strings.HasPrefix(mediaType, "text/") && mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
			return artifact.ErrUnsupported
		}
		opened, err = s.Artifacts().OpenFileTx(ctx, tx, access.scope, v.Artifact.Ref)
		return err
	})
	if err != nil {
		return v, access, err
	}
	src, err := opened.Verify(ctx)
	if err != nil {
		return v, access, err
	}
	defer src.Close()
	raw, err := io.ReadAll(io.LimitReader(src, contract.RevisionMaxBytes+1))
	if err != nil {
		return v, access, err
	}
	if int64(len(raw)) != v.Artifact.ByteSize {
		return v, access, artifact.ErrIntegrity
	}
	v.Text = string(raw)
	return v, access, nil
}

func (s *Store) taskRevisionFence(ctx context.Context, tx *sql.Tx, target artifact.TaskRevisionTarget, access taskRevisionAccess) error {
	current, err := s.taskRevisionAccessTx(ctx, tx, target.TaskRef)
	if err != nil {
		return err
	}
	if current.scope != access.scope || current.guard.PrivacyEpoch != access.guard.PrivacyEpoch || current.guard.BindingVersion != access.guard.BindingVersion {
		return artifact.ErrNotFound
	}
	if current.guard.Graph != access.guard.Graph || current.guard.Graph == "" || current.guard.PolicyEpoch != access.guard.PolicyEpoch {
		return artifact.ErrUnavailable
	}
	var stopped bool
	err = tx.QueryRowContext(ctx, `SELECT stopped OR EXISTS(SELECT 1 FROM rsi_quarantine WHERE revision=?) FROM rsi_control WHERE singleton=1`, access.guard.Graph).Scan(&stopped)
	if err != nil {
		return err
	}
	if stopped {
		return artifact.ErrUnavailable
	}
	return nil
}

func (s *Store) taskRevisionPolicy(ctx context.Context, target artifact.TaskRevisionTarget, access taskRevisionAccess, d artifact.Descriptor, text string, unchanged bool) (contract.RevisionDecision, error) {
	catalog := rsi.NewCatalog(s.DataRoot())
	if configured := s.pluginCatalog.Load(); configured != nil {
		catalog = *configured
	}
	control := s.Plugins()
	control.Fence = func(ctx context.Context, tx *sql.Tx) error {
		if err := s.taskRevisionFence(ctx, tx, target, access); err != nil {
			return err
		}
		_, err := s.taskRevisionTx(ctx, tx, access.scope, target)
		return err
	}
	host := rsi.Host{Catalog: catalog, Store: control}
	raw, err := json.Marshal(contract.RevisionRequest{MediaType: d.MediaType, ByteSize: d.ByteSize, Unchanged: unchanged})
	if err != nil {
		return "", err
	}
	reply, err := host.ReadService(ctx, access.guard.Graph, contract.Revision, raw, []rsi.InputData{{ID: contract.RevisionInput, Data: []byte(text)}})
	if err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return "", err
		}
		return "", artifact.ErrUnavailable
	}
	var result contract.RevisionPlan
	if err := rsiplugin.DecodeResult(reply, &result); err != nil {
		return "", artifact.ErrUnavailable
	}
	return result.Decision, nil
}

func (s *Store) ViewTaskArtifactRevision(ctx context.Context, target artifact.TaskRevisionTarget) (artifact.TaskRevision, error) {
	v, access, err := s.openTaskRevision(ctx, target)
	if err != nil {
		return v, err
	}
	decision, err := s.taskRevisionPolicy(ctx, target, access, v.Artifact, v.Text, false)
	if err != nil && !errors.Is(err, artifact.ErrUnavailable) {
		return artifact.TaskRevision{}, err
	}
	// History and the passive preview work across policy rollback/deactivation.
	// Reauthorize the bytes and refresh the version links after external work.
	var latest artifact.TaskRevision
	err = s.ReadTransaction(ctx, func(tx *sql.Tx) error {
		current, err := s.taskRevisionAccessTx(ctx, tx, target.TaskRef)
		if err != nil {
			return err
		}
		if current.scope != access.scope || current.guard.PrivacyEpoch != access.guard.PrivacyEpoch || current.guard.BindingVersion != access.guard.BindingVersion {
			return artifact.ErrNotFound
		}
		latest, err = s.taskRevisionTx(ctx, tx, current.scope, target)
		if err != nil {
			return err
		}
		if decision == contract.AcceptRevision && latest.Head == v.Artifact.Ref && s.taskRevisionFence(ctx, tx, target, access) == nil {
			latest.Guard = &access.guard
		}
		return nil
	})
	latest.Text = v.Text
	return latest, err
}

var editorLineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (s *Store) SaveTaskArtifactRevision(ctx context.Context, request artifact.TaskRevisionSave) (artifact.TaskRevisionReceipt, error) {
	var receipt artifact.TaskRevisionReceipt
	target := request.Target
	if len(request.Text) > 2*contract.RevisionMaxBytes {
		return receipt, artifact.ErrLimit
	}
	text := editorLineEndings.Replace(request.Text)
	if len(text) > contract.RevisionMaxBytes {
		return receipt, artifact.ErrLimit
	}
	v, access, err := s.openTaskRevision(ctx, target)
	if err != nil {
		return receipt, err
	}
	if request.Guard.PrivacyEpoch != access.guard.PrivacyEpoch || request.Guard.BindingVersion != access.guard.BindingVersion {
		return receipt, artifact.ErrNotFound
	}
	if request.Guard.Graph != access.guard.Graph || request.Guard.PolicyEpoch != access.guard.PolicyEpoch {
		return receipt, artifact.ErrUnavailable
	}
	if !utf8.ValidString(v.Text) || strings.ContainsRune(v.Text, 0) {
		return receipt, artifact.ErrUnsupported
	}
	unchanged := text == editorLineEndings.Replace(v.Text)
	decision, err := s.taskRevisionPolicy(ctx, target, access, v.Artifact, text, unchanged)
	if err != nil {
		return receipt, err
	}
	if decision == contract.UnsupportedRevision {
		return receipt, artifact.ErrUnsupported
	}
	if unchanged && decision != contract.UnchangedRevision || !unchanged && decision != contract.AcceptRevision {
		return receipt, artifact.ErrUnavailable
	}
	var staged *artifactsqlite.Staged
	if !unchanged && v.Head == v.Artifact.Ref {
		input, err := s.PrepareArtifactInput(ctx, artifact.Input{OwnerOnly: true, Name: v.Artifact.Name, MediaType: v.Artifact.MediaType})
		if err != nil {
			return receipt, err
		}
		if input.Creation == nil || input.Creation.GraphRevision != access.guard.Graph || input.Creation.PrivacyEpoch != access.guard.PrivacyEpoch {
			return receipt, artifact.ErrUnavailable
		}
		staged, err = s.Artifacts().Stage(ctx, input, strings.NewReader(text))
		if err != nil {
			return receipt, err
		}
		defer staged.Close()
	}
	sum := sha256.Sum256([]byte(text))
	contentHash := hex.EncodeToString(sum[:])
	s.boundary("before_artifact_revision_commit")
	err = s.Transaction(ctx, func(tx *sql.Tx) error {
		if err := s.taskRevisionFence(ctx, tx, target, access); err != nil {
			return err
		}
		current, err := s.taskRevisionTx(ctx, tx, access.scope, target)
		if err != nil {
			return err
		}
		if current.Head != v.Artifact.Ref {
			var ref string
			err := tx.QueryRowContext(ctx, `SELECT revision_ref FROM artifact_revision WHERE task_id=? AND parent_ref=?`, access.scope.TaskID, v.Artifact.Ref).Scan(&ref)
			if err != nil {
				return err
			}
			child, err := s.Artifacts().DescribeTx(ctx, tx, access.scope, ref, true)
			if err != nil {
				return err
			}
			if unchanged || child.ContentHash != contentHash {
				return artifact.ErrConflict
			}
			receipt = artifact.TaskRevisionReceipt{Ref: child.Ref, Reused: true}
			return nil
		}
		if unchanged {
			receipt = artifact.TaskRevisionReceipt{Ref: v.Artifact.Ref, NoChange: true}
			return nil
		}
		ref, err := s.Artifacts().CommitTx(ctx, tx, access.scope, staged, "")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO artifact_revision(task_id,source_ref,parent_ref,revision_ref,revision_number) VALUES(?,?,?,?,?)`, access.scope.TaskID, current.Source, current.Artifact.Ref, ref, current.Number+1); err != nil {
			return err
		}
		receipt.Ref = ref
		return nil
	})
	return receipt, err
}
