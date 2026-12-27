package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/report"
)

// releaseDir guarda os arquivos de uma release. O id vem do banco, nunca do relatório.
func (s *Server) releaseDir(id string) string { return filepath.Join(s.Data, "releases", id) }

func (s *Server) removeFiles(id string) error { return os.RemoveAll(s.releaseDir(id)) }

// stored diz se o arquivo já chegou. O que o relatório não cita não pode ser enviado.
func stored(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, org int64, id, name, lock string) (yes bool, err error) {
	err = db.QueryRow(ctx, `select e.size is not null from evidence e join releases r on r.id = e.release_id
		where e.release_id = $1 and e.path = $2 and r.org_id = $3 `+lock, id, name, org).Scan(&yes)
	if errors.Is(err, pgx.ErrNoRows) {
		err = fail(http.StatusNotFound, "o relatório não cita este arquivo")
	}
	return yes, err
}

// storeEvidence grava um arquivo citado no relatório, uma única vez.
func (s *Server) storeEvidence(ctx context.Context, org int64, id, name string, body io.Reader) error {
	if done, err := stored(ctx, s.store.db, org, id, name, ""); done || err != nil {
		return err
	}
	// O arquivo chega inteiro antes de qualquer transação: um envio lento não segura uma conexão com o banco.
	target := filepath.Join(s.releaseDir(id), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".envio-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, body)
	if err := errors.Join(err, tmp.Close()); err != nil {
		if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
			return fail(http.StatusRequestEntityTooLarge, "o arquivo passa de %d MB", api.MaxEvidence>>20)
		}
		return err
	}
	return s.store.tx(ctx, func(tx pgx.Tx) error {
		// De dois envios simultâneos do mesmo arquivo, vale o que travar a linha primeiro.
		if done, err := stored(ctx, tx, org, id, name, "for update of e"); done || err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), target); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update evidence set size = $3 where release_id = $1 and path = $2`, id, name, n)
		return err
	})
}

func (s *Server) putEvidence(w http.ResponseWriter, r *http.Request, who *principal) error {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		return notFound
	}
	name := report.EvidenceDir + "/" + r.PathValue("path")
	if err := s.storeEvidence(r.Context(), who.org, id, name, http.MaxBytesReader(w, r.Body, api.MaxEvidence)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// O navegador só interpreta o que está aqui; o resto é baixado como arquivo.
var viewable = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp",
	".webm": "video/webm", ".log": "text/plain; charset=utf-8", ".txt": "text/plain; charset=utf-8",
}

func (s *Server) getEvidence(w http.ResponseWriter, r *http.Request, who *principal) error {
	id, name := r.PathValue("id"), report.EvidenceDir+"/"+r.PathValue("path")
	if !uuidPattern.MatchString(id) {
		return notFound
	}
	var known bool
	err := s.store.db.QueryRow(r.Context(), `select exists (select 1 from evidence e join releases r on r.id = e.release_id
		where e.release_id = $1 and e.path = $2 and r.org_id = $3 and e.size is not null)`, id, name, who.org).Scan(&known)
	if err != nil {
		return err
	}
	if !known {
		return notFound
	}
	f, err := os.Open(filepath.Join(s.releaseDir(id), filepath.FromSlash(name)))
	if err != nil {
		return err
	}
	defer f.Close()
	kind, ok := viewable[path.Ext(name)]
	if !ok {
		kind = "application/octet-stream"
		w.Header().Set("Content-Disposition", "attachment")
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

// cleanup apaga o que passou do prazo de retenção e arquivos que ficaram sem registro.
func (s *Server) cleanup(ctx context.Context) (bool, error) {
	if s.Retention > 0 {
		limit := time.Now().Add(-s.Retention)
		tag, err := s.store.db.Exec(ctx, `delete from releases where received_at < $1`, limit)
		if err != nil {
			return false, err
		}
		if n := tag.RowsAffected(); n > 0 {
			s.Log.Info("retenção", "releases apagadas", n)
		}
		for _, query := range []string{
			`delete from runs where created_at < $1 and status not in ('queued', 'running')`,
			`delete from github_deliveries where received_at < $1`,
		} {
			if _, err := s.store.db.Exec(ctx, query, limit); err != nil {
				return false, err
			}
		}
	}
	for folder, query := range map[string]string{
		"releases": `select exists (select 1 from releases where id = $1)`,
		"runs":     `select exists (select 1 from runs where id = $1)`,
	} {
		entries, err := os.ReadDir(filepath.Join(s.Data, folder))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		for _, e := range entries {
			var exists bool
			if !uuidPattern.MatchString(e.Name()) {
				continue
			}
			if err := s.store.db.QueryRow(ctx, query, e.Name()).Scan(&exists); err != nil {
				return false, err
			}
			if !exists {
				if err := os.RemoveAll(filepath.Join(s.Data, folder, e.Name())); err != nil {
					return false, err
				}
			}
		}
	}
	return false, nil
}
