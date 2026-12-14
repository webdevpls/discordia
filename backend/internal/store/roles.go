package store

import "strings"

// Admins: membros com poder de convidar e gerenciar canais, além do dono.

func (s *Store) migrateRoles() error {
	_, err := s.db.Exec(`ALTER TABLE members ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	return nil
}

func (s *Store) admins(groupID int64) []int64 {
	out := []int64{}
	rows, err := s.db.Query(`SELECT user_id FROM members WHERE group_id = ? AND is_admin = 1 ORDER BY user_id`, groupID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// CanManage: dono ou admin do grupo.
func (s *Store) CanManage(g Group, userID int64) bool {
	if g.OwnerID == userID {
		return true
	}
	for _, id := range g.Admins {
		if id == userID {
			return true
		}
	}
	return false
}

// SetAdmin só vale para quem já é membro.
func (s *Store) SetAdmin(groupID, userID int64, admin bool) (bool, error) {
	v := 0
	if admin {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE members SET is_admin = ? WHERE group_id = ? AND user_id = ?`, v, groupID, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
