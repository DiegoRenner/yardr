package cli

import (
	"fmt"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// askDefaultOf reads --default and --by of yardr bead ask, both or neither,
// before anything is uploaded, and answers what puts them on the ask once the
// clock is read: --by counts from the moment the ask is made, not from the
// moment the command was typed, so a span is taken after the ask's files are
// in the yard. nil for neither. What the yard allows of them is the store's to
// refuse (ask_defaults, ask_default_min), with its reason.
func askDefaultOf(picks, by string, now time.Time) (func(now time.Time) store.AskDefault, error) {
	switch {
	case picks == "" && by == "":
		return nil, nil
	case by == "":
		return nil, fmt.Errorf("--default needs --by: when the yard takes it if nobody has answered, such as --by 4h or --by 15:04")
	case picks == "":
		return nil, fmt.Errorf("--by needs --default: which option the yard takes, as its number (or numbers with commas, for --several)")
	}
	option, list, err := pickArg(picks)
	if err != nil {
		return nil, fmt.Errorf("--default %q: want an option's number, or numbers with commas for --several, as 1,3", picks)
	}
	if list == nil {
		list = []int{option}
	}
	duration, err := store.ParseSpan(by)
	if err == nil {
		return func(now time.Time) store.AskDefault {
			at := now.Add(duration)
			return store.AskDefault{Default: list, By: &at}
		}, nil
	}
	at, err := parseAt(by, now)
	if err != nil {
		return nil, fmt.Errorf("--by %q: use a span from now such as 4h or 1d, or a time: RFC 3339 (%s) or 15:04", strings.TrimSpace(by), now.Format(time.RFC3339))
	}
	return func(now time.Time) store.AskDefault {
		// A clock time is the one read when the command began, even if
		// uploading its files takes it past that time. The store then refuses
		// a deadline that has passed instead of moving it to tomorrow.
		return store.AskDefault{Default: list, By: &at}
	}, nil
}
