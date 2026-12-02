package dispatch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"yardr.dev/yardr/internal/store"
)

type settingsFailingStore struct{ store.API }

func (settingsFailingStore) Settings(context.Context) (map[string]string, error) {
	return nil, errors.New("store unavailable")
}

func TestCodeCardSettingsFailureStopsLeader(t *testing.T) {
	reader, writer := io.Pipe()
	d := &Dispatcher{Store: settingsFailingStore{}, Log: slog.Default()}
	l := &harnessLead{kind: "claude", leader: &LoginLeader{Answers: writer}}

	d.leaderURL(context.Background(), l, leadLine{Need: "open_url", URL: "https://example.test", Code: "ABCD-1234"})

	if _, err := reader.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("leader input read error = %v, want EOF after its input is closed", err)
	}
}
