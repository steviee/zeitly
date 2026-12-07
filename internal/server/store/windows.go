package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
)

// Windows returns a person's time windows for the whole week, by weekday
// and start.
func (s *Store) Windows(personID int64) ([]protocol.Window, error) {
	rows, err := s.db.Query(`SELECT weekday, from_min, to_min FROM time_window WHERE person_id = ? ORDER BY weekday, from_min`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Window
	for rows.Next() {
		var w protocol.Window
		if err := rows.Scan(&w.Weekday, &w.From, &w.To); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// SetWindows replaces the windows of one weekday. An empty list allows the
// whole day. Invalid or overlapping windows change nothing.
func (s *Store) SetWindows(personID int64, weekday int, ws []protocol.Window) error {
	if weekday < 0 || weekday > 6 {
		return fmt.Errorf("invalid weekday %d", weekday)
	}
	day := make([]protocol.Window, len(ws))
	for i, w := range ws {
		w.Weekday = weekday
		day[i] = w
	}
	if err := budget.ValidateDay(day); err != nil {
		return err
	}
	return s.tx(func(tx *sql.Tx) error { return setDay(tx, personID, weekday, day) })
}

// SetAllWindows replaces the whole schedule, all seven days at once.
func (s *Store) SetAllWindows(personID int64, week [7][]protocol.Window) error {
	for d := range week {
		day := make([]protocol.Window, len(week[d]))
		for i, w := range week[d] {
			w.Weekday = d
			day[i] = w
		}
		if err := budget.ValidateDay(day); err != nil {
			return err
		}
		week[d] = day
	}
	return s.tx(func(tx *sql.Tx) error {
		for d, day := range week {
			if err := setDay(tx, personID, d, day); err != nil {
				return err
			}
		}
		return nil
	})
}

func setDay(tx *sql.Tx, personID int64, weekday int, day []protocol.Window) error {
	if _, err := tx.Exec(`DELETE FROM time_window WHERE person_id = ? AND weekday = ?`, personID, weekday); err != nil {
		return err
	}
	for _, w := range day {
		if _, err := tx.Exec(`INSERT INTO time_window(person_id, weekday, from_min, to_min) VALUES (?, ?, ?, ?)`,
			personID, weekday, w.From, w.To); err != nil {
			return err
		}
	}
	return nil
}

// CopySchedule replaces the schedule of person to with that of person from.
func (s *Store) CopySchedule(from, to int64) error {
	if from == to {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM time_window WHERE person_id = ?`, to); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO time_window(person_id, weekday, from_min, to_min)
			SELECT ?, weekday, from_min, to_min FROM time_window WHERE person_id = ?`, to, from)
		return err
	})
}

// WindowUntil returns the latest window extension of a person that is
// still running at now, or the zero time.
func (s *Store) WindowUntil(personID int64, now time.Time) (time.Time, error) {
	var until sql.NullInt64
	err := s.db.QueryRow(`SELECT MAX(window_until) FROM "grant" WHERE person_id = ? AND window_until > ?`, personID, now.Unix()).Scan(&until)
	if err != nil || !until.Valid {
		return time.Time{}, err
	}
	return time.Unix(until.Int64, 0), nil
}
