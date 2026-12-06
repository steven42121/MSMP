package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRequestCounterPreservesWebSocketUpgrade(t *testing.T) {
	upgrader := websocket.Upgrader{}
	status := make(chan int, 1)
	srv := httptest.NewServer(requestCounterMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade failed: %v", err)
			return
		}
		defer conn.Close()
		status <- w.(*statusRecorder).status
		if err := conn.WriteMessage(websocket.TextMessage, []byte("connected")); err != nil {
			t.Errorf("write message: %v", err)
		}
	})))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("WebSSH transport cannot upgrade through request counter: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != "connected" {
		t.Fatalf("message = %q, error = %v", msg, err)
	}
	select {
	case got := <-status:
		if got != http.StatusSwitchingProtocols {
			t.Fatalf("recorded status = %d, want 101", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upgrade did not finish")
	}
}

func TestStatusRecorderKeepsCommittedStatus(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit", true: "implicit"}[implicit], func(t *testing.T) {
			out := httptest.NewRecorder()
			rec := &statusRecorder{ResponseWriter: out}
			want := http.StatusCreated
			if implicit {
				_, _ = rec.Write([]byte("ok"))
				want = http.StatusOK
			} else {
				rec.WriteHeader(want)
			}
			rec.WriteHeader(http.StatusInternalServerError)
			if rec.status != want || out.Code != want {
				t.Fatalf("recorded=%d actual=%d, want %d", rec.status, out.Code, want)
			}
		})
	}
}

func TestStatusRecorderPreservesFlush(t *testing.T) {
	out := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: out}
	if err := http.NewResponseController(rec).Flush(); err != nil {
		t.Fatal(err)
	}
	if !out.Flushed || rec.status != http.StatusOK {
		t.Fatalf("flush lost: flushed=%v status=%d", out.Flushed, rec.status)
	}
}
