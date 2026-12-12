package store

import (
	"database/sql"
	"strings"
	"time"
)

// MessageMaxLen is the longest message text in bytes.
const MessageMaxLen = 500

// Message states as the app shows them.
const (
	MessageSent      = "sent"
	MessageShown     = "shown"
	MessageRead      = "read"
	MessageExpired   = "expired"
	MessageWithdrawn = "withdrawn"
)

// Message is a message from the parents to a kid.
type Message struct {
	ID          int64
	PersonID    int64
	Text        string
	AckRequired bool
	Sound       bool
	SentBy      string
	SentAt      time.Time
	ExpiresAt   time.Time
	WithdrawnAt *time.Time
	ShownAt     *time.Time
	ShownDevice *int64
	AckedAt     *time.Time
	AckedDevice *int64
}

// State returns the message's state at now.
func (m Message) State(now time.Time) string {
	switch {
	case m.AckedAt != nil:
		return MessageRead
	case m.WithdrawnAt != nil:
		return MessageWithdrawn
	case m.ShownAt != nil:
		return MessageShown
	case !now.Before(m.ExpiresAt):
		return MessageExpired
	}
	return MessageSent
}

const messageCols = `id, person_id, text, ack_required, sound, sent_by, sent_at, expires_at, withdrawn_at, shown_at, shown_device_id, acked_at, acked_device_id`

func scanMessage(sc interface{ Scan(...any) error }) (Message, error) {
	var m Message
	var sent, expires int64
	var withdrawn, shown, acked, shownDev, ackedDev sql.NullInt64
	err := sc.Scan(&m.ID, &m.PersonID, &m.Text, &m.AckRequired, &m.Sound, &m.SentBy, &sent, &expires,
		&withdrawn, &shown, &shownDev, &acked, &ackedDev)
	m.SentAt, m.ExpiresAt = time.Unix(sent, 0), time.Unix(expires, 0)
	m.WithdrawnAt, m.ShownAt, m.AckedAt = unixPtr(withdrawn), unixPtr(shown), unixPtr(acked)
	if shownDev.Valid {
		m.ShownDevice = &shownDev.Int64
	}
	if ackedDev.Valid {
		m.AckedDevice = &ackedDev.Int64
	}
	return m, err
}

func (s *Store) queryMessages(q string, args ...any) ([]Message, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMessage stores a message for a person that is valid until expires.
func (s *Store) CreateMessage(personID int64, text string, ackRequired, sound bool, by string, now, expires time.Time) (Message, error) {
	res, err := s.db.Exec(`INSERT INTO message(person_id, text, ack_required, sound, sent_by, sent_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		personID, text, ackRequired, sound, by, now.Unix(), expires.Unix())
	if err != nil {
		return Message{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Message{}, err
	}
	return s.GetMessage(id)
}

// GetMessage returns a message.
func (s *Store) GetMessage(id int64) (Message, error) {
	m, err := scanMessage(s.db.QueryRow(`SELECT `+messageCols+` FROM message WHERE id = ?`, id))
	return m, notFound(err)
}

// PersonMessages returns a person's messages sent in [from, to), oldest first.
func (s *Store) PersonMessages(personID int64, from, to time.Time) ([]Message, error) {
	return s.queryMessages(`SELECT `+messageCols+` FROM message WHERE person_id = ? AND sent_at >= ? AND sent_at < ? ORDER BY sent_at, id`,
		personID, from.Unix(), to.Unix())
}

// WithdrawMessage takes back a message that is not read yet. A read,
// withdrawn or unknown message gives ErrNotFound.
func (s *Store) WithdrawMessage(personID, id int64, now time.Time) error {
	res, err := s.db.Exec(`UPDATE message SET withdrawn_at = ? WHERE id = ? AND person_id = ? AND acked_at IS NULL AND withdrawn_at IS NULL`,
		now.Unix(), id, personID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeviceMessage is an open message for one account on a device.
type DeviceMessage struct {
	Message
	UID int
}

// OpenDeviceMessages returns the messages a device should show: for every
// account of the message's person on the device, messages that are not
// withdrawn, expired or read, and info messages only until they were shown.
func (s *Store) OpenDeviceMessages(deviceID int64, now time.Time) ([]DeviceMessage, error) {
	rows, err := s.db.Query(`SELECT a.uid, `+prefixed("m.", messageCols)+` FROM message m
		JOIN account a ON a.person_id = m.person_id AND a.device_id = ?
		WHERE m.withdrawn_at IS NULL AND m.acked_at IS NULL AND m.expires_at > ?
		  AND (m.ack_required = 1 OR m.shown_at IS NULL)
		ORDER BY m.sent_at, m.id, a.uid`, deviceID, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceMessage
	for rows.Next() {
		var uid int
		m, err := scanMessage(scanPrefix{rows, &uid})
		if err != nil {
			return nil, err
		}
		out = append(out, DeviceMessage{m, uid})
	}
	return out, rows.Err()
}

// scanPrefix scans a leading column into first, then the rest.
type scanPrefix struct {
	rows  *sql.Rows
	first any
}

func (p scanPrefix) Scan(dest ...any) error { return p.rows.Scan(append([]any{p.first}, dest...)...) }

func prefixed(p, cols string) string { return p + strings.ReplaceAll(cols, ", ", ", "+p) }

// onDevice reports whether a message's person has an account on a device.
func (s *Store) onDevice(tx *sql.Tx, deviceID, messageID int64) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM message m JOIN account a ON a.person_id = m.person_id AND a.device_id = ? WHERE m.id = ?`,
		deviceID, messageID).Scan(&n)
	return n > 0, err
}

// MessageShown records that a device showed a message (the first time
// counts). It reports whether anything changed.
func (s *Store) MessageShown(deviceID, id int64, at time.Time) (bool, error) {
	changed := false
	err := s.tx(func(tx *sql.Tx) error {
		if ok, err := s.onDevice(tx, deviceID, id); err != nil || !ok {
			return err
		}
		res, err := tx.Exec(`UPDATE message SET shown_at = ?, shown_device_id = ? WHERE id = ? AND shown_at IS NULL`, at.Unix(), deviceID, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return nil
	})
	return changed, err
}

// MessageRead records that the kid clicked "Read" on a device (the first
// time counts). It reports whether anything changed.
func (s *Store) MessageRead(deviceID, id int64, at time.Time) (bool, error) {
	changed := false
	err := s.tx(func(tx *sql.Tx) error {
		if ok, err := s.onDevice(tx, deviceID, id); err != nil || !ok {
			return err
		}
		if _, err := tx.Exec(`UPDATE message SET shown_at = ?, shown_device_id = ? WHERE id = ? AND shown_at IS NULL`, at.Unix(), deviceID, id); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE message SET acked_at = ?, acked_device_id = ? WHERE id = ? AND acked_at IS NULL`, at.Unix(), deviceID, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return nil
	})
	return changed, err
}
