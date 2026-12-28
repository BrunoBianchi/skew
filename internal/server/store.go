package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock impede que dois servidores subindo juntos migrem o banco ao mesmo tempo.
const migrationLock = 7262736561

// Store é o banco de dados.
type Store struct{ db *pgxpool.Pool }

// OpenStore conecta e deixa o esquema na versão deste programa.
func OpenStore(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// A mensagem original repete o endereço, com a senha.
		return nil, errors.New("o endereço do banco de dados não é válido")
	}
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("não foi possível preparar o banco de dados: %w", err)
	}
	return s, nil
}

// Close encerra as conexões.
func (s *Store) Close() { s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(files)
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, int64(migrationLock)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `create table if not exists migrations (name text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		for _, file := range files {
			tag, err := tx.Exec(ctx, `insert into migrations (name) values ($1) on conflict do nothing`, file)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, err := migrations.ReadFile(file)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
		}
		return nil
	})
}

func (s *Store) tx(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, f)
}

// Role é o que um token pode fazer. Cada papel inclui os anteriores.
type Role string

const (
	Read  Role = "read"
	Write Role = "write"
	Admin Role = "admin"
)

func (r Role) includes(needed Role) bool {
	order := []Role{Read, Write, Admin}
	return slices.Index(order, r) >= slices.Index(order, needed)
}

// Token identifica uma credencial, sem o segredo.
type Token struct {
	ID       int64
	Org      string
	Name     string
	Role     Role
	Created  time.Time
	LastUsed *time.Time
	Revoked  *time.Time
}

// principal é quem fez a requisição.
type principal struct {
	org  int64
	role Role
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// org devolve o identificador da organização, criando-a se preciso. Quem chama é sempre quem opera o servidor.
func (s *Store) org(ctx context.Context, name string) (id int64, err error) {
	if name = strings.TrimSpace(name); name == "" {
		return 0, errors.New("informe a organização")
	}
	err = s.db.QueryRow(ctx, `insert into orgs (name) values ($1) on conflict (name) do update set name = excluded.name returning id`, name).Scan(&id)
	return id, err
}

// CreateToken cria uma credencial e devolve o segredo, que não pode ser lido de novo.
func (s *Store) CreateToken(ctx context.Context, org, name string, role Role) (string, error) {
	if !slices.Contains([]Role{Read, Write, Admin}, role) {
		return "", fmt.Errorf("papel desconhecido: %q; use read, write ou admin", role)
	}
	id, err := s.org(ctx, org)
	if err != nil {
		return "", err
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	token := "rl_" + base64.RawURLEncoding.EncodeToString(secret)
	_, err = s.db.Exec(ctx, `insert into tokens (org_id, name, role, hash) values ($1, $2, $3, $4)`, id, name, role, hashToken(token))
	return token, err
}

// Tokens lista as credenciais de todas as organizações.
func (s *Store) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := s.db.Query(ctx, `select t.id, o.name, t.name, t.role, t.created_at, t.last_used_at, t.revoked_at
		from tokens t join orgs o on o.id = t.org_id order by o.name, t.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Token])
}

// RevokeToken desativa uma credencial na hora.
func (s *Store) RevokeToken(ctx context.Context, id int64) error {
	tag, err := s.db.Exec(ctx, `update tokens set revoked_at = now() where id = $1 and revoked_at is null`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("não há token ativo com o número %d", id)
	}
	return err
}

// authenticate devolve nil quando o token não existe ou foi revogado.
func (s *Store) authenticate(ctx context.Context, token string) (*principal, error) {
	var p principal
	var id int64
	err := s.db.QueryRow(ctx, `select id, org_id, role from tokens where hash = $1 and revoked_at is null`, hashToken(token)).Scan(&id, &p.org, &p.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(ctx, `update tokens set last_used_at = now() where id = $1 and (last_used_at is null or last_used_at < now() - interval '1 minute')`, id)
	return &p, err
}
