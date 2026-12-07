package web

import (
	"fmt"
	"net/http"
	"time"
)

// eventsPing is how often the stream sends a comment when nothing changes,
// so proxies keep the connection and the app notices a dead one.
var eventsPing = 25 * time.Second

// apiEvents is GET /api/v1/events, a server-sent event stream. It sends
// "change" whenever something the app shows may have changed; the app then
// fetches what it displays. The stream ends when the session ends.
func (s *Server) apiEvents(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer
	w.WriteHeader(http.StatusOK)
	var gen int64
	if s.Live != nil {
		gen, _ = s.Live.Wait(r.Context(), -1, 0)
	}
	if _, err := fmt.Fprintf(w, "retry: 3000\nevent: hello\ndata: {}\n\n"); err != nil || rc.Flush() != nil {
		return
	}
	for {
		changed := false
		if s.Live != nil {
			start := time.Now()
			gen, changed = s.Live.Wait(r.Context(), gen, eventsPing)
			if !changed && time.Since(start) < eventsPing/2 && r.Context().Err() == nil {
				return // the hub is closed: the server shuts down
			}
		} else {
			select {
			case <-time.After(eventsPing):
			case <-r.Context().Done():
			}
		}
		if r.Context().Err() != nil {
			return
		}
		if _, ok := s.session(r); !ok {
			fmt.Fprintf(w, "event: signed_out\ndata: {}\n\n")
			_ = rc.Flush()
			return
		}
		var err error
		if changed {
			_, err = fmt.Fprintf(w, "event: change\ndata: {}\n\n")
		} else {
			_, err = fmt.Fprintf(w, ": ping\n\n")
		}
		if err != nil || rc.Flush() != nil {
			return
		}
	}
}
