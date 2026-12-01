package store

import (
	"database/sql"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// Status einer Anfrage.
const (
	RequestOpen     = "open"
	RequestApproved = protocol.RequestApproved
	RequestDenied   = protocol.RequestDenied
	RequestExpired  = "expired"
)

// RequestTTL: so lange bleibt eine Anfrage offen (wie ihre Aktions-Token).
const RequestTTL = 12 * time.Hour

// Request ist eine Anfrage nach mehr Zeit.
type Request struct {
	ID         int64
	PersonID   int64
	DeviceID   int64
	UID        int
	Minutes    int
	Reason     string
	Status     string
	GrantedMin int
	DecidedBy  string
	CreatedAt  time.Time
	DecidedAt  *time.Time
}

const requestCols = `id, person_id, device_id, uid, minutes, reason, status, granted_min, decided_by, created_at, decided_at`

func scanRequest(sc interface{ Scan(...any) error }) (Request, error) {
	var r Request
	var created int64
	var decided sql.NullInt64
	err := sc.Scan(&r.ID, &r.PersonID, &r.DeviceID, &r.UID, &r.Minutes, &r.Reason, &r.Status, &r.GrantedMin, &r.DecidedBy, &created, &decided)
	r.CreatedAt = time.Unix(created, 0)
	r.DecidedAt = unixPtr(decided)
	return r, err
}

// expire markiert offene Anfragen älter als RequestTTL als abgelaufen.
func (s *Store) expire(now time.Time) error {
	_, err := s.db.Exec(`UPDATE request SET status = ?, decided_at = ? WHERE status = ? AND created_at <= ?`,
		RequestExpired, now.Unix(), RequestOpen, now.Add(-RequestTTL).Unix())
	return err
}

// CreateRequest legt eine offene Anfrage an.
func (s *Store) CreateRequest(personID, deviceID int64, uid, minutes int, reason string, now time.Time) (Request, error) {
	res, err := s.db.Exec(`INSERT INTO request(person_id, device_id, uid, minutes, reason, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		personID, deviceID, uid, minutes, reason, now.Unix())
	if err != nil {
		return Request{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Request{}, err
	}
	return s.GetRequest(id)
}

// GetRequest liefert eine Anfrage.
func (s *Store) GetRequest(id int64) (Request, error) {
	r, err := scanRequest(s.db.QueryRow(`SELECT `+requestCols+` FROM request WHERE id = ?`, id))
	return r, notFound(err)
}

// OpenRequest liefert die offene Anfrage einer Person oder nil.
func (s *Store) OpenRequest(personID int64, now time.Time) (*Request, error) {
	if err := s.expire(now); err != nil {
		return nil, err
	}
	r, err := scanRequest(s.db.QueryRow(`SELECT `+requestCols+` FROM request WHERE person_id = ? AND status = ? ORDER BY id DESC LIMIT 1`,
		personID, RequestOpen))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListRequests liefert offene Anfragen (open=true) oder den Verlauf, neueste zuerst.
func (s *Store) ListRequests(open bool, now time.Time, limit int) ([]Request, error) {
	if err := s.expire(now); err != nil {
		return nil, err
	}
	op := "="
	if !open {
		op = "<>"
	}
	rows, err := s.db.Query(`SELECT `+requestCols+` FROM request WHERE status `+op+` ? ORDER BY id DESC LIMIT ?`, RequestOpen, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DecideRequest entscheidet eine offene Anfrage. Bei Genehmigung werden
// minutes für den Tag ab dayStart gutgeschrieben. Alle Aktions-Token der
// Anfrage verfallen. Ist die Anfrage nicht mehr offen, liefert es ErrNotFound.
func (s *Store) DecideRequest(id int64, approve bool, minutes int, by string, dayStart, now time.Time) (Request, error) {
	if err := s.expire(now); err != nil {
		return Request{}, err
	}
	err := s.tx(func(tx *sql.Tx) error {
		var personID int64
		var reason string
		err := tx.QueryRow(`SELECT person_id, reason FROM request WHERE id = ? AND status = ?`, id, RequestOpen).Scan(&personID, &reason)
		if err != nil {
			return notFound(err)
		}
		status, granted := RequestDenied, 0
		if approve {
			status, granted = RequestApproved, minutes
			if _, err := tx.Exec(`INSERT INTO "grant"(person_id, day_start, minutes, reason, by, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
				personID, dayStart.Unix(), minutes, "Anfrage: "+reason, by, now.Unix()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE request SET status = ?, granted_min = ?, decided_by = ?, decided_at = ? WHERE id = ?`,
			status, granted, by, now.Unix(), id); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM action_token WHERE request_id = ?`, id)
		return err
	})
	if err != nil {
		return Request{}, err
	}
	return s.GetRequest(id)
}

// UndeliveredDecisions liefert entschiedene Anfragen eines Rechners, die der
// Agent noch nicht erfahren hat.
func (s *Store) UndeliveredDecisions(deviceID int64) ([]Request, error) {
	rows, err := s.db.Query(`SELECT `+requestCols+` FROM request WHERE device_id = ? AND status IN (?, ?) AND delivered_at IS NULL ORDER BY id`,
		deviceID, RequestApproved, RequestDenied)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkDelivered vermerkt, dass der Agent die Entscheidungen bekommen hat.
func (s *Store) MarkDelivered(ids []int64, now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE request SET delivered_at = ? WHERE id = ?`, now.Unix(), id); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- Aktions-Token (ntfy) -------------------------------------------------------

// AddActionToken speichert den Hash eines Einmal-Tokens für eine Anfrage.
func (s *Store) AddActionToken(tokenHash string, requestID int64, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO action_token(token_hash, request_id, expires_at) VALUES (?, ?, ?)`, tokenHash, requestID, expires.Unix())
	return err
}

// ActionToken liefert die Anfrage zu einem gültigen Token, sonst ErrNotFound.
func (s *Store) ActionToken(tokenHash string, now time.Time) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT request_id FROM action_token WHERE token_hash = ? AND expires_at > ?`, tokenHash, now.Unix()).Scan(&id)
	return id, notFound(err)
}

// RequestStats liefert, wie viele Anfragen eine Person seit since gestellt
// hat (abgelaufene zählen nicht) und wann zuletzt eine abgelehnt wurde.
func (s *Store) RequestStats(personID int64, since time.Time) (count int, lastDenied time.Time, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM request WHERE person_id = ? AND created_at >= ? AND status <> ?`,
		personID, since.Unix(), RequestExpired).Scan(&count)
	if err != nil {
		return 0, time.Time{}, err
	}
	var d sql.NullInt64
	err = s.db.QueryRow(`SELECT MAX(decided_at) FROM request WHERE person_id = ? AND status = ?`,
		personID, RequestDenied).Scan(&d)
	if d.Valid {
		lastDenied = time.Unix(d.Int64, 0)
	}
	return count, lastDenied, err
}
