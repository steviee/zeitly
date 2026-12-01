package store

import (
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// Admin ist ein Eltern-Login.
type Admin struct {
	ID           int64
	Name         string
	PasswordHash string
}

// CreateAdmin legt einen Admin an.
func (s *Store) CreateAdmin(name, passwordHash string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO admin(name, password_hash, created_at) VALUES (?, ?, ?)`, name, passwordHash, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// AdminCount zählt die Admins.
func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM admin`).Scan(&n)
	return n, err
}

// AdminByName liefert einen Admin.
func (s *Store) AdminByName(name string) (Admin, error) {
	var a Admin
	err := s.db.QueryRow(`SELECT id, name, password_hash FROM admin WHERE name = ?`, name).Scan(&a.ID, &a.Name, &a.PasswordHash)
	return a, notFound(err)
}

// ListAdmins liefert alle Admins.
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

// DeleteAdmin löscht einen Admin samt Sitzungen.
func (s *Store) DeleteAdmin(id int64) error {
	_, err := s.db.Exec(`DELETE FROM admin WHERE id = ?`, id)
	return err
}

// SetAdminPassword ersetzt den Passwort-Hash.
func (s *Store) SetAdminPassword(id int64, hash string) error {
	_, err := s.db.Exec(`UPDATE admin SET password_hash = ? WHERE id = ?`, hash, id)
	return err
}

// Session ist eine Anmeldung im Web-UI.
type Session struct {
	AdminID   int64
	AdminName string
	CSRF      string
	Expires   time.Time
}

// CreateSession speichert eine Sitzung unter dem Hash ihres Tokens.
func (s *Store) CreateSession(tokenHash string, adminID int64, csrf string, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO admin_session(token_hash, admin_id, csrf, expires_at) VALUES (?, ?, ?, ?)`,
		tokenHash, adminID, csrf, expires.Unix())
	return err
}

// SessionByToken liefert eine gültige Sitzung, sonst ErrNotFound.
func (s *Store) SessionByToken(tokenHash string, now time.Time) (Session, error) {
	var se Session
	var exp int64
	err := s.db.QueryRow(`SELECT s.admin_id, a.name, s.csrf, s.expires_at FROM admin_session s JOIN admin a ON a.id = s.admin_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, now.Unix()).Scan(&se.AdminID, &se.AdminName, &se.CSRF, &exp)
	se.Expires = time.Unix(exp, 0)
	return se, notFound(err)
}

// DeleteSession beendet eine Sitzung.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM admin_session WHERE token_hash = ?`, tokenHash)
	return err
}

// --- App-Regeln --------------------------------------------------------------------

// AppRule ist eine Regel aus der Datenbank.
type AppRule struct {
	ID int64
	protocol.AppRule
}

// ListAppRules liefert die eigenen App-Regeln.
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

// AddAppRule speichert eine App-Regel.
func (s *Store) AddAppRule(r protocol.AppRule) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO app_rule(key, name, scope_prefix, cmdline_regex) VALUES (?, ?, ?, ?)`,
		r.Key, r.Name, r.ScopePrefix, r.CmdlineRegex)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteAppRule löscht eine App-Regel.
func (s *Store) DeleteAppRule(id int64) error {
	_, err := s.db.Exec(`DELETE FROM app_rule WHERE id = ?`, id)
	return err
}
