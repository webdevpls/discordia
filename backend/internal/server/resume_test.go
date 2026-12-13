package server

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"discordia/internal/sfu"
	"discordia/internal/store"
)

func waitFor(t *testing.T, c *wsClient, typ string) Event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-c.evs:
			if !ok {
				t.Fatalf("socket closed waiting for %s", typ)
			}
			if ev.T == typ {
				return ev
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %s", typ)
		}
	}
}

// A call survives its websocket dropping: the reconnected socket takes it back,
// and a call nobody takes back ends after the grace period.
func TestVoiceResume(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfu.New(sfu.Config{UDPPort: 17885})
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(st, sf, []string{"*"})
	t.Setenv("BOOTSTRAP_INVITE", "boot")
	ts := httptest.NewServer(New(st, hub, ""))
	defer ts.Close()

	var a struct {
		Token string     `json:"token"`
		User  store.User `json:"user"`
	}
	post(t, ts.URL+"/api/auth/register", "", map[string]string{"username": "alice", "password": "secret12", "invite_code": "boot"}, &a)
	var g store.Group
	post(t, ts.URL+"/api/groups", a.Token, map[string]string{"name": "Teste"}, &g)
	chans, _ := st.Channels(g.ID)
	var voiceID int64
	for _, c := range chans {
		if c.Kind == "voice" {
			voiceID = c.ID
		}
	}

	c1 := dial(t, ts.URL, a.Token)
	waitFor(t, c1, "ready")
	c1.send("voice.join", map[string]any{"channel_id": voiceID})
	waitFor(t, c1, "voice.joined")
	p := sf.Participant(a.User.ID)
	if p == nil {
		t.Fatal("not in the call")
	}

	c1.conn.CloseNow()
	time.Sleep(200 * time.Millisecond)
	if sf.Participant(a.User.ID) != p {
		t.Fatal("call ended with the socket")
	}

	c2 := dial(t, ts.URL, a.Token)
	waitFor(t, c2, "ready")
	c2.send("ping", nil)
	waitFor(t, c2, "pong")
	c2.send("voice.resume", map[string]any{"channel_id": voiceID + 1000})
	waitFor(t, c2, "voice.resume_failed")
	c2.send("voice.resume", map[string]any{"channel_id": voiceID})
	waitFor(t, c2, "voice.resumed")
	if sf.Participant(a.User.ID) != p {
		t.Fatal("resume replaced the call")
	}

	// Nobody comes back: the call ends after the grace period.
	hub.voiceMu.Lock()
	hub.grace = 300 * time.Millisecond
	hub.voiceMu.Unlock()
	c2.conn.CloseNow()
	time.Sleep(time.Second)
	if sf.Participant(a.User.ID) != nil {
		t.Fatal("parked call never ended")
	}
}
