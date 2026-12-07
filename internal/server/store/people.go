package store

import (
	"database/sql"
	"time"
)

// Person is someone with rules.
type Person struct {
	ID              int64
	Name            string
	ResetHHMM       string
	NetLock         bool // switch "Lock network"
	NoAdmin         bool // switch "No admin"
	UpdatesAllowed  bool // switch "Updates allowed"
	NetGraceSec     int
	NetCountdownSec int
	BudgetMin       *int // daily budget, nil = no limit

	// Optional limits for time requests (0 = no limit).
	RequestDailyMax    int
	RequestCooldownMin int
	RequestsOffUntil   time.Time // zero time: requests allowed
}

const personCols = `p.id, p.name, p.reset_hhmm, p.net_lock, p.no_admin, p.updates_allowed,
	p.net_grace_sec, p.net_countdown_sec, b.minutes,
	p.request_daily_max, p.request_cooldown_min, p.requests_off_until`

const personFrom = ` FROM person p LEFT JOIN budget_rule b ON b.person_id = p.id AND b.kind = 'daily'`

func scanPerson(sc interface{ Scan(...any) error }) (Person, error) {
	var p Person
	var budget sql.NullInt64
	var off int64
	err := sc.Scan(&p.ID, &p.Name, &p.ResetHHMM, &p.NetLock, &p.NoAdmin, &p.UpdatesAllowed,
		&p.NetGraceSec, &p.NetCountdownSec, &budget,
		&p.RequestDailyMax, &p.RequestCooldownMin, &off)
	if off > 0 {
		p.RequestsOffUntil = time.Unix(off, 0)
	}
	if budget.Valid {
		n := int(budget.Int64)
		p.BudgetMin = &n
	}
	return p, err
}

// CreatePerson creates a person with defaults (no limit, reset at 04:00).
func (s *Store) CreatePerson(name string) (int64, error) {
	var id int64
	err := s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO person(name, created_at) VALUES (?, ?)`, name, time.Now().Unix())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO budget_rule(person_id, kind, minutes) VALUES (?, 'daily', NULL)`, id)
		return err
	})
	return id, err
}

// UpdatePerson stores all fields of a person, including the budget.
func (s *Store) UpdatePerson(p Person) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE person SET name = ?, reset_hhmm = ?, net_lock = ?, no_admin = ?,
			updates_allowed = ?, net_grace_sec = ?, net_countdown_sec = ?,
			request_daily_max = ?, request_cooldown_min = ? WHERE id = ?`,
			p.Name, p.ResetHHMM, b2i(p.NetLock), b2i(p.NoAdmin), b2i(p.UpdatesAllowed),
			p.NetGraceSec, p.NetCountdownSec, p.RequestDailyMax, p.RequestCooldownMin, p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return setBudget(tx, p.ID, p.BudgetMin)
	})
}

func setBudget(tx *sql.Tx, personID int64, minutes *int) error {
	_, err := tx.Exec(`INSERT INTO budget_rule(person_id, kind, minutes) VALUES (?, 'daily', ?)
		ON CONFLICT(person_id, kind) DO UPDATE SET minutes = excluded.minutes`, personID, nullInt(minutes))
	return err
}

// SetBudget sets the daily budget (nil = no limit).
func (s *Store) SetBudget(personID int64, minutes *int) error {
	return s.tx(func(tx *sql.Tx) error { return setBudget(tx, personID, minutes) })
}

// GetPerson returns a person.
func (s *Store) GetPerson(id int64) (Person, error) {
	p, err := scanPerson(s.db.QueryRow(`SELECT `+personCols+personFrom+` WHERE p.id = ?`, id))
	return p, notFound(err)
}

// ListPersons returns all persons ordered by name.
func (s *Store) ListPersons() ([]Person, error) {
	rows, err := s.db.Query(`SELECT ` + personCols + personFrom + ` ORDER BY p.name COLLATE NOCASE, p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePerson deletes a person; their accounts become unmanaged.
func (s *Store) DeletePerson(id int64) error {
	_, err := s.db.Exec(`DELETE FROM person WHERE id = ?`, id)
	return err
}

// --- Grants and locks --------------------------------------------------

// Grant reasons are stored as language-neutral codes and are not shown in
// the UI: GrantManual for a grant from the web UI, GrantRequestPrefix plus
// the child's reason for an approved request. Rows written before these
// codes existed hold German prose; nothing reads it back.
const (
	GrantManual        = "manual"
	GrantRequestPrefix = "request: "
)

// AddGrant credits a person with minutes for the day starting at dayStart.
// windowUntil, if set, also opens the time windows until then.
// It returns the grant's id.
func (s *Store) AddGrant(personID int64, dayStart time.Time, minutes int, reason, by string, windowUntil *time.Time) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO "grant"(person_id, day_start, minutes, reason, by, created_at, window_until) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		personID, dayStart.Unix(), minutes, reason, by, time.Now().Unix(), nullTime(windowUntil))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Lock is a manual lock.
type Lock struct {
	ID       int64
	PersonID int64
	From     time.Time
	Until    *time.Time // nil = until unlocked
	By       string
}

// SetLock locks a person from now until until (nil = until unlocked). An
// existing lock is replaced.
func (s *Store) SetLock(personID int64, now time.Time, until *time.Time, by string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE lock SET cleared_at = ? WHERE person_id = ? AND cleared_at IS NULL`, now.Unix(), personID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO lock(person_id, from_at, until, by) VALUES (?, ?, ?, ?)`,
			personID, now.Unix(), nullTime(until), by)
		return err
	})
}

// ClearLock lifts the manual lock.
func (s *Store) ClearLock(personID int64, now time.Time) error {
	_, err := s.db.Exec(`UPDATE lock SET cleared_at = ? WHERE person_id = ? AND cleared_at IS NULL`, now.Unix(), personID)
	return err
}

// ActiveLock returns the lock in effect at now, or nil.
func (s *Store) ActiveLock(personID int64, now time.Time) (*Lock, error) {
	var l Lock
	var from int64
	var until sql.NullInt64
	err := s.db.QueryRow(`SELECT id, person_id, from_at, until, by FROM lock
		WHERE person_id = ? AND cleared_at IS NULL AND from_at <= ? AND (until IS NULL OR until > ?)
		ORDER BY id DESC LIMIT 1`, personID, now.Unix(), now.Unix()).Scan(&l.ID, &l.PersonID, &from, &until, &l.By)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.From = time.Unix(from, 0)
	l.Until = unixPtr(until)
	return &l, nil
}

// SetRequestsOff turns requests off until until (zero time: allow again).
func (s *Store) SetRequestsOff(personID int64, until time.Time) error {
	var v int64
	if !until.IsZero() {
		v = until.Unix()
	}
	_, err := s.db.Exec(`UPDATE person SET requests_off_until = ? WHERE id = ?`, v, personID)
	return err
}
