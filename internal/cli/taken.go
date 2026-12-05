package cli

import "yardr.dev/yardr/internal/store"

// takenWords is what the owner line of bead show adds for a bead whose live
// session, live, a person took (store.TakeBead): who has it, through which
// connection and since when; "" for one nobody took. Only the live session is
// read, so a take that ended with its session is never shown.
func takenWords(sessions []store.Session, live *string) string {
	if live == nil {
		return ""
	}
	for _, s := range sessions {
		if s.ID != *live {
			continue
		}
		by, via, at, ok := s.TakenBy()
		if !ok {
			return ""
		}
		return ", taken by " + takenBy(by, via) + " since " + at.Local().Format("01-02 15:04")
	}
	return ""
}

// takenBy names who took a session and, where the take came through one, the
// connection, as session list's RUNNER cell and bead show's owner line say it.
func takenBy(by, via string) string {
	if via == "" {
		return by
	}
	return by + " via " + via
}
