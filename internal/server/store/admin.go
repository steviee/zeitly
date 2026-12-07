package store

import (
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// Admin is a parent login.
type Admin struct {
	ID           int64
	Name         string
	PasswordHash string
}

// CreateAdmin creates an admin.
func (s *Store) CreateAdmin(name, passwordHash string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO admin(name, password_hash, created_at) VALUES (?, ?, ?)`, name, passwordHash, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// AdminCount counts the admins.
func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM admin`).Scan(&n)
	return n, err
}

// AdminByName returns an admin.
func (s *Store) AdminByName(name string) (Admin, error) {
	var a Admin
	err := s.db.QueryRow(`SELECT id, name, password_hash FROM admin WHERE name = ?`, name).Scan(&a.ID, &a.Name, &a.PasswordHash)
	return a, notFound(err)
}

// ListAdmins returns all admins.
func (s *Store) ListAdmins() ([]Admin, error) {
	rows, err := s.db.Query(`SELECT id, name, password_hash FROM admin ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Admin
	for rows.Next() {
		var a Admin
		if err := rows.Scan(&a.ID, &a.Name, &a.PasswordHash); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteAdmin deletes an admin with their sessions.
func (s *Store) DeleteAdmin(id int64) error {
	_, err := s.db.Exec(`DELETE FROM admin WHERE id = ?`, id)
	return err
}

// SetAdminPassword replaces the password hash.
func (s *Store) SetAdminPassword(id int64, hash string) error {
	_, err := s.db.Exec(`UPDATE admin SET password_hash = ? WHERE id = ?`, hash, id)
	return err
}

// Session is a login to the web UI.
type Session struct {
	ID        int64
	AdminID   int64
	AdminName string
	CSRF      string
	Expires   time.Time
	Created   time.Time
	LastSeen  time.Time
	UserAgent string
}

// CreateSession stores a session under the hash of its token.
func (s *Store) CreateSession(tokenHash string, adminID int64, csrf string, expires, now time.Time, userAgent string) error {
	_, err := s.db.Exec(`INSERT INTO admin_session(token_hash, admin_id, csrf, expires_at, created_at, last_seen, user_agent) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tokenHash, adminID, csrf, expires.Unix(), now.Unix(), now.Unix(), truncate(userAgent, 300))
	return err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

const sessionCols = `s.id, s.admin_id, a.name, s.csrf, s.expires_at, s.created_at, s.last_seen, s.user_agent`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var se Session
	var exp, created, seen int64
	err := row.Scan(&se.ID, &se.AdminID, &se.AdminName, &se.CSRF, &exp, &created, &seen, &se.UserAgent)
	se.Expires, se.Created, se.LastSeen = time.Unix(exp, 0), time.Unix(created, 0), time.Unix(seen, 0)
	return se, err
}

// SessionByToken returns a valid session, otherwise ErrNotFound.
func (s *Store) SessionByToken(tokenHash string, now time.Time) (Session, error) {
	se, err := scanSession(s.db.QueryRow(`SELECT `+sessionCols+` FROM admin_session s JOIN admin a ON a.id = s.admin_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, now.Unix()))
	return se, notFound(err)
}

// TouchSession records a use of a session and moves its expiry to
// expires (rolling expiry; the caller caps it).
func (s *Store) TouchSession(id int64, now, expires time.Time) error {
	_, err := s.db.Exec(`UPDATE admin_session SET last_seen = ?, expires_at = ? WHERE id = ?`, now.Unix(), expires.Unix(), id)
	return err
}

// ListSessions returns the valid sessions of an admin, last used first.
func (s *Store) ListSessions(adminID int64, now time.Time) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionCols+` FROM admin_session s JOIN admin a ON a.id = s.admin_id
		WHERE s.admin_id = ? AND s.expires_at > ? ORDER BY s.last_seen DESC`, adminID, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		se, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, se)
	}
	return out, rows.Err()
}

// DeleteSession ends a session.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM admin_session WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteSessionByID ends a session of an admin (sign out a device).
func (s *Store) DeleteSessionByID(adminID, id int64) error {
	res, err := s.db.Exec(`DELETE FROM admin_session WHERE id = ? AND admin_id = ?`, id, adminID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- App rules --------------------------------------------------------------------

// AppRule is a rule from the database.
type AppRule struct {
	ID int64
	protocol.AppRule
}

// ListAppRules returns the user-defined app rules.
func (s *Store) ListAppRules() ([]AppRule, error) {
	rows, err := s.db.Query(`SELECT id, key, name, scope_prefix, cmdline_regex FROM app_rule ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppRule
	for rows.Next() {
		var r AppRule
		if err := rows.Scan(&r.ID, &r.Key, &r.Name, &r.ScopePrefix, &r.CmdlineRegex); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddAppRule stores an app rule.
func (s *Store) AddAppRule(r protocol.AppRule) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO app_rule(key, name, scope_prefix, cmdline_regex) VALUES (?, ?, ?, ?)`,
		r.Key, r.Name, r.ScopePrefix, r.CmdlineRegex)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteAppRule deletes an app rule.
func (s *Store) DeleteAppRule(id int64) error {
	_, err := s.db.Exec(`DELETE FROM app_rule WHERE id = ?`, id)
	return err
}
