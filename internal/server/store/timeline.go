package store

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"time"
)

// Grant is extra time for a person.
type Grant struct {
	ID          int64
	PersonID    int64
	DayStart    time.Time
	Minutes     int
	Reason      string // GrantManual or GrantRequestPrefix + the child's reason
	By          string
	Created     time.Time
	WindowUntil *time.Time
}

// Grants returns a person's grants created in [from, to), oldest first.
func (s *Store) Grants(personID int64, from, to time.Time) ([]Grant, error) {
	rows, err := s.db.Query(`SELECT id, person_id, day_start, minutes, reason, by, created_at, window_until FROM "grant"
		WHERE person_id = ? AND created_at >= ? AND created_at < ? ORDER BY created_at, id`, personID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		var g Grant
		var day, created int64
		var until sql.NullInt64
		if err := rows.Scan(&g.ID, &g.PersonID, &day, &g.Minutes, &g.Reason, &g.By, &created, &until); err != nil {
			return nil, err
		}
		g.DayStart, g.Created, g.WindowUntil = time.Unix(day, 0), time.Unix(created, 0), unixPtr(until)
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteGrant takes back a grant created at or after notBefore. Older or
// unknown grants give ErrNotFound: an undo is meant for a slip of the
// finger, not for rewriting the day.
func (s *Store) DeleteGrant(personID, id int64, notBefore time.Time) error {
	res, err := s.db.Exec(`DELETE FROM "grant" WHERE id = ? AND person_id = ? AND created_at >= ?`, id, personID, notBefore.Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LockRecord is a manual lock with when it ended early (Cleared).
type LockRecord struct {
	Lock
	Cleared *time.Time
}

// Locks returns a person's manual locks that started or were lifted in
// [from, to), oldest first.
func (s *Store) Locks(personID int64, from, to time.Time) ([]LockRecord, error) {
	rows, err := s.db.Query(`SELECT id, person_id, from_at, until, by, cleared_at FROM lock
		WHERE person_id = ? AND ((from_at >= ? AND from_at < ?) OR (cleared_at >= ? AND cleared_at < ?)) ORDER BY from_at, id`,
		personID, from.Unix(), to.Unix(), from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LockRecord
	for rows.Next() {
		var l LockRecord
		var start int64
		var until, cleared sql.NullInt64
		if err := rows.Scan(&l.ID, &l.PersonID, &start, &until, &l.By, &cleared); err != nil {
			return nil, err
		}
		l.From, l.Until, l.Cleared = time.Unix(start, 0), unixPtr(until), unixPtr(cleared)
		out = append(out, l)
	}
	return out, rows.Err()
}

// PersonRequests returns a person's requests created in [from, to),
// oldest first.
func (s *Store) PersonRequests(personID int64, from, to time.Time) ([]Request, error) {
	rows, err := s.db.Query(`SELECT `+requestCols+` FROM request WHERE person_id = ? AND created_at >= ? AND created_at < ? ORDER BY created_at, id`,
		personID, from.Unix(), to.Unix())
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

// PersonEvents returns the device events in [from, to) that concern the
// person's accounts (events with a "uid" of one of them), oldest first.
func (s *Store) PersonEvents(personID int64, from, to time.Time) ([]Event, error) {
	accounts, err := s.PersonAccounts(personID)
	if err != nil {
		return nil, err
	}
	mine := map[int64]map[string]bool{}
	for _, a := range accounts {
		if mine[a.DeviceID] == nil {
			mine[a.DeviceID] = map[string]bool{}
		}
		mine[a.DeviceID][strconv.Itoa(a.UID)] = true
	}
	var out []Event
	for dev, uids := range mine {
		rows, err := s.db.Query(`SELECT id, device_id, kind, at, data_json FROM event WHERE device_id = ? AND at >= ? AND at < ? ORDER BY at, id`,
			dev, from.Unix(), to.Unix())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e Event
			var at int64
			var data string
			if err := rows.Scan(&e.ID, &e.DeviceID, &e.Kind, &at, &data); err != nil {
				rows.Close()
				return nil, err
			}
			e.At = time.Unix(at, 0)
			_ = json.Unmarshal([]byte(data), &e.Data)
			if uids[e.Data["uid"]] {
				out = append(out, e)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Span is a stretch of use without a gap of more than two minutes.
type Span struct {
	From, To time.Time // To is the end of the last minute
	Minutes  int
}

// UsageSpans returns when a person used a computer in [from, to).
func (s *Store) UsageSpans(personID int64, from, to time.Time) ([]Span, error) {
	rows, err := s.db.Query(`SELECT DISTINCT minute FROM usage_minute WHERE person_id = ? AND minute >= ? AND minute < ? ORDER BY minute`,
		personID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Span
	var last int64
	for rows.Next() {
		var m int64
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		if len(out) > 0 && m-last <= 180 {
			out[len(out)-1].To = time.Unix(m+60, 0)
			out[len(out)-1].Minutes++
		} else {
			out = append(out, Span{From: time.Unix(m, 0), To: time.Unix(m+60, 0), Minutes: 1})
		}
		last = m
	}
	return out, rows.Err()
}
