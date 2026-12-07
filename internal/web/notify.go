package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// replyNote is one new reply for a desktop notification.
type replyNote struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// notifyLimit caps how many new replies one poll reports; past it the page
// shows a single summary notification.
const notifyLimit = 20

// handleAPINotifications lists replies stored after ?since (Unix
// milliseconds) for the active profile, for the desktop notifications the
// open page shows. It doesn't count as activity (see markActivity), so a
// page left open still logs out when idle. For an encrypted profile the
// notification names no broker: it can show on a locked screen.
func (s *Server) handleAPINotifications(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	out := struct {
		Now   int64       `json:"now"`
		Items []replyNote `json:"items"`
	}{Now: now.UnixMilli(), Items: []replyNote{}}

	sinceMS, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if err == nil && sinceMS > 0 && s.historyStore != nil {
		since := time.UnixMilli(sinceMS)
		profile := s.activeProfile(r)
		replies, err := s.historyStore.GetBrokerResponses(profile.ID, "", false, notifyLimit)
		if err != nil {
			http.Error(w, "Could not read replies", http.StatusInternalServerError)
			return
		}
		for _, rep := range replies {
			at := rep.CreatedAt
			if at.IsZero() {
				at = rep.ProcessedAt
			}
			if !at.After(since) {
				continue
			}
			n := replyNote{ID: rep.ID, URL: fmt.Sprintf("/pipeline/responses/%d", rep.ID),
				Title: rep.BrokerName + " replied", Body: pipelineLabel(rep.ResponseType)}
			if rep.NeedsReview {
				n.Body += ": needs your review"
			}
			if profile.Sealed != "" {
				n.Title, n.Body = "A broker replied", "Open "+AppName+" to read it."
			}
			out.Items = append(out.Items, n)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
