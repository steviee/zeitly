package store

import (
	"database/sql"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// Request states.
const (
	RequestOpen     = "open"
	RequestApproved = protocol.RequestApproved
	RequestDenied   = protocol.RequestDenied
	RequestExpired  = "expired"
)

// RequestTTL is how long a request stays open (as do its action tokens).
const RequestTTL = 12 * time.Hour

// Request is a request for more time.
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

// expire marks open requests older than RequestTTL as expired.
func (s *Store) expire(now time.Time) error {
	_, err := s.db.Exec(`UPDATE request SET status = ?, decided_at = ? WHERE status = ? AND created_at <= ?`,
		RequestExpired, now.Unix(), RequestOpen, now.Add(-RequestTTL).Unix())
	return err
}

// CreateRequest creates an open request.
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

// GetRequest returns a request.
func (s *Store) GetRequest(id int64) (Request, error) {
	r, err := scanRequest(s.db.QueryRow(`SELECT `+requestCols+` FROM request WHERE id = ?`, id))
	return r, notFound(err)
}

// OpenRequest returns a person's open request, or nil.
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

// ListRequests returns open requests (open=true) or the history, newest first.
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

// DecideRequest decides an open request. On approval, minutes are credited
// for the day starting at dayStart, and windowUntil (if set) opens the
// time windows until then. All of the request's action tokens are
// invalidated. If the request is no longer open, it returns ErrNotFound.
func (s *Store) DecideRequest(id int64, approve bool, minutes int, by string, dayStart, now time.Time, windowUntil *time.Time) (Request, error) {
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
			if _, err := tx.Exec(`INSERT INTO "grant"(person_id, day_start, minutes, reason, by, created_at, window_until) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				personID, dayStart.Unix(), minutes, GrantRequestPrefix+reason, by, now.Unix(), nullTime(windowUntil)); err != nil {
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

// UndeliveredDecisions returns a device's decided requests that the agent
// has not been told about yet.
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

// MarkDelivered records that the agent has received the decisions.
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

// --- Action tokens (ntfy) -------------------------------------------------------

// AddActionToken stores the hash of a one-time token for a request.
func (s *Store) AddActionToken(tokenHash string, requestID int64, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO action_token(token_hash, request_id, expires_at) VALUES (?, ?, ?)`, tokenHash, requestID, expires.Unix())
	return err
}

// ActionToken returns the request of a valid token, otherwise ErrNotFound.
func (s *Store) ActionToken(tokenHash string, now time.Time) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT request_id FROM action_token WHERE token_hash = ? AND expires_at > ?`, tokenHash, now.Unix()).Scan(&id)
	return id, notFound(err)
}

// RequestStats returns how many requests a person has made since since
// (expired ones do not count) and when one was last denied.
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
