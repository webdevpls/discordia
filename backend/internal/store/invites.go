package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Convites de uso único (link mágico), gerados pelo dono do grupo.
// Só o hash do token fica no banco.

const invitesSchema = `
CREATE TABLE IF NOT EXISTS invites (
	token_hash TEXT PRIMARY KEY,
	group_id INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	created_by INTEGER REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_by INTEGER REFERENCES users(id),
	used_at INTEGER
);
`

var ErrInviteInvalid = errors.New("invite invalid")

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *Store) migrateInvites() error {
	_, err := s.db.Exec(invitesSchema)
	return err
}

// CreateInvite devolve o token em claro (só aparece aqui).
func (s *Store) CreateInvite(groupID, createdBy int64, ttl time.Duration) (string, time.Time, error) {
	token := randomToken(24)
	exp := time.Now().Add(ttl)
	_, err := s.db.Exec(`INSERT INTO invites (token_hash, group_id, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hashToken(token), groupID, createdBy, now(), exp.UnixMilli())
	return token, exp, err
}

// InviteGroup diz a qual grupo o convite leva, sem consumir.
func (s *Store) InviteGroup(token string) (Group, error) {
	var g Group
	err := s.db.QueryRow(`SELECT g.id, g.name, g.owner_id FROM invites i JOIN groups g ON g.id = i.group_id
		WHERE i.token_hash = ? AND i.used_at IS NULL AND i.expires_at > ?`, hashToken(token), now()).Scan(&g.ID, &g.Name, &g.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrInviteInvalid
	}
	return g, err
}

func consume(tx *sql.Tx, token string, userID int64) (int64, error) {
	var groupID int64
	err := tx.QueryRow(`UPDATE invites SET used_by = ?, used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ? RETURNING group_id`,
		userID, now(), hashToken(token), now()).Scan(&groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInviteInvalid
	}
	return groupID, err
}

// RegisterWithInvite cria o usuário, consome o convite e põe no grupo, tudo ou nada.
func (s *Store) RegisterWithInvite(token, username, hash string) (User, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return User{}, 0, err
	}
	defer tx.Rollback()
	if _, err := s.inviteValidTx(tx, token); err != nil {
		return User{}, 0, err
	}
	res, err := tx.Exec(`INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)`, username, hash, now())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, 0, ErrConflict
		}
		return User{}, 0, err
	}
	id, _ := res.LastInsertId()
	groupID, err := consume(tx, token, id)
	if err != nil {
		return User{}, 0, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO members (group_id, user_id, joined_at) VALUES (?, ?, ?)`, groupID, id, now()); err != nil {
		return User{}, 0, err
	}
	return User{ID: id, Username: username}, groupID, tx.Commit()
}

// JoinWithInvite é para quem já tem conta.
func (s *Store) JoinWithInvite(token string, userID int64) (Group, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Group{}, err
	}
	defer tx.Rollback()
	groupID, err := consume(tx, token, userID)
	if err != nil {
		return Group{}, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO members (group_id, user_id, joined_at) VALUES (?, ?, ?)`, groupID, userID, now()); err != nil {
		return Group{}, err
	}
	if err := tx.Commit(); err != nil {
		return Group{}, err
	}
	return s.Group(groupID)
}

func (s *Store) inviteValidTx(tx *sql.Tx, token string) (int64, error) {
	var gid int64
	err := tx.QueryRow(`SELECT group_id FROM invites WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`, hashToken(token), now()).Scan(&gid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInviteInvalid
	}
	return gid, err
}

func (s *Store) UserCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}
