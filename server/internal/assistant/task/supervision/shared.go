package supervision

import "time"

// Copies of the supervision triage's model contract, which the digest's urgency verdict shares with the briefing
// triage, each under its root name and naming the root file it copies (supervise_triage.go): the root keeps its own for
// the triage, which stays there.

// The two decisions a verdict makes (supervise_triage.go).
const (
	supervisionWake  = "wake"
	supervisionDefer = "defer"
)

// supervisionTriageTimeout bounds one model call (supervise_triage.go).
const supervisionTriageTimeout = 8 * time.Second

// supervisionTriageItem is one notice as the small model reads it (supervise_triage.go).
type supervisionTriageItem struct {
	Number  int    `json:"number"`
	Signal  string `json:"signal"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Orphan  string `json:"orphan,omitempty"`
}

// supervisionTriageVerdict is the small model's verdict on one item (supervise_triage.go).
type supervisionTriageVerdict struct {
	Number   int    `json:"number"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}
