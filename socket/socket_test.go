package socket

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/jootd/mocker/database"
	"github.com/jootd/mocker/mocks"
)

func TestLogIsBounded(t *testing.T) {
	l := newLog()
	r := httptest.NewRequest("GET", "/x", nil)
	first := l.start(1, r)
	first.Open = true
	id := l.add(first)
	for range maxConnections + 5 {
		l.add(l.start(1, r))
	}
	if n := len(l.list(1)); n != maxConnections {
		t.Errorf("%d connections", n)
	}
	for range maxLines + 50 {
		l.line(id, []byte("x"), false, Line{})
	}
	d, ok := l.get(id)
	if !ok || len(d.Lines) != maxLines || d.Messages != maxLines+50 || d.Lines[0].ID != 51 {
		t.Fatalf("an open connection should stay, with its latest messages: %v %d", ok, len(d.Lines))
	}
	for range 10 {
		l.line(id, []byte(strings.Repeat("x", 60<<10)), false, Line{})
	}
	size := 0
	d, _ = l.get(id)
	for _, line := range d.Lines {
		size += len(line.Body)
	}
	if size > maxTranscript || size == 0 {
		t.Errorf("%d bytes kept", size)
	}
	l.clear(1)
	if n := len(l.list(1)); n != 1 {
		t.Errorf("clearing should keep the open one: %d", n)
	}
	l.end(id, 1000, "", "app")
	l.clear(1)
	l.line(id, []byte("late"), false, Line{}) // no entry, no panic
}

func TestTooManyConnections(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := mocks.NewStore(db).AddProject(ctx, mocks.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.put(ctx, branch{Endpoint{ProjectID: project, Path: "/x"}, []Content{echo()}}); err != nil {
		t.Fatal(err)
	}
	if err := s.reload(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.Serve(w, r) }))
	defer srv.Close()
	s.busy = maxOpen
	if _, resp, err := websocket.Dial(ctx, srv.URL+"/p/x", nil); err == nil || resp.StatusCode != 503 {
		t.Fatalf("%v %v", resp, err)
	}
	s.release()
	c, _, err := websocket.Dial(ctx, srv.URL+"/p/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.CloseNow()
}
