package store_test

import (
	"context"
	"slices"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// onLine is what a client says its window showed as it wrote a mail.
const onLine = "Line · footplate · default · review"

// A call that came through a device marks what it writes as the device's
// user, and nothing else: a write the same call makes as another actor
// carries no mark, nor does any write without the device.
func TestViaMarksTheUsersOwnWrites(t *testing.T) {
	t.Parallel()
	// The mark is the listener's to set, in the process that owns the store.
	_, st := storetest.NewOwned(t)
	ctx := context.Background()
	if _, err := st.AddUser(ctx, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Paint the shed"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	gone, err := st.CreateBead(ctx, store.NewBead{Title: "Mow the lawn"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	head, _ := st.Head(ctx)
	away := store.WithVia(ctx, "jo", "phone")
	retitled := "Paint the shed blue"
	for _, write := range []func() error{
		func() error { return st.Mail(away, "yardmaster", "through the phone", "jo") },
		func() error { return st.AddNote(away, b.ID, "through the phone", "jo") },
		func() error {
			_, err := st.UpdateBead(away, b.ID, store.BeadPatch{Title: &retitled}, store.Expect{}, "jo")
			return err
		},
		func() error {
			_, err := st.CloseBead(away, gone.ID, "through the phone", store.Expect{}, "jo")
			return err
		},
		// Not the device's user: whatever let the call in, it is not theirs.
		func() error { return st.Mail(away, "jo", "as the yardmaster", "yardmaster") },
		func() error { return st.AddNote(away, b.ID, "as the yardmaster", "yardmaster") },
		func() error { return st.Mail(ctx, "yardmaster", "at the terminal", "jo") },
		// The window a client says it wrote from rides with the mail alone,
		// through a device or at the terminal alike.
		func() error { return st.Mail(store.WithOn(away, onLine), "yardmaster", "from a window", "jo") },
		func() error { return st.Mail(store.WithOn(ctx, onLine), "yardmaster", "from a window here", "jo") },
	} {
		if err := write(); err != nil {
			t.Fatal(err)
		}
	}
	evs, err := st.EventsSince(ctx, head, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"phone", "phone", "phone", "phone", "", "", "", "phone", ""}
	if len(evs) != len(want) {
		t.Fatalf("%d events, want %d", len(evs), len(want))
	}
	for i, e := range evs {
		if got := store.Via(e); got != want[i] {
			t.Errorf("event %d (%s by %s) is via %q, want %q", i, e.Kind, e.Actor, got, want[i])
		}
		// Only the two mails that came with a window carry one.
		wantOn := ""
		if i >= 7 {
			wantOn = onLine
		}
		if got := store.On(e); got != wantOn {
			t.Errorf("event %d (%s by %s) is on %q, want %q", i, e.Kind, e.Actor, got, wantOn)
		}
	}
	for i, want := range map[int]string{0: "jo (via phone)", 7: "jo (via phone) (on " + onLine + ")", 8: "jo (on " + onLine + ")"} {
		if got := store.MailFrom(evs[i]); got != want {
			t.Errorf("an inbox names the sender of event %d %q, want %q", i, got, want)
		}
	}
	// The letters read back say it too, in the one place they are filled.
	letters, _, err := st.Conversation(ctx, "jo", "yardmaster", 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, l := range letters {
		if l.On != "" {
			seen = append(seen, l.Text+" via "+l.Via+" on "+l.On)
		}
	}
	if want := []string{"from a window via phone on " + onLine, "from a window here via  on " + onLine}; !slices.Equal(seen, want) {
		t.Errorf("the letters with a window are %q, want %q", seen, want)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil || len(notes) != 2 || notes[0].Via != "phone" || notes[1].Via != "" {
		t.Errorf("the notes are %+v (%v), want the first via phone", notes, err)
	}
	if got := store.ViaMark("jo", "phone") + ", " + store.ViaMark("jo", ""); got != "jo (via phone), jo" {
		t.Errorf("the marks read %q", got)
	}
	if got := store.OnMark("jo", "Line") + ", " + store.OnMark("jo", ""); got != "jo (on Line), jo" {
		t.Errorf("the window marks read %q", got)
	}
	if got := store.ReMark("jo", 12) + ", " + store.ReMark("jo", 0); got != "jo re 12, jo" {
		t.Errorf("the reply marks read %q", got)
	}
}
