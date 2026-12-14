package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"discordia/internal/sfu"
	"discordia/internal/store"
)

func TestInviteAndLoginLimit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOOTSTRAP_INVITE", "boot")
	sf, err := sfu.New(sfu.Config{UDPPort: 17883})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(st, NewHub(st, sf, []string{"*"}), ""))
	defer ts.Close()
	do := func(path string, body map[string]string) int {
		b, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := do("/api/auth/register", map[string]string{"username": "eve", "password": "12345678"}); c != 403 {
		t.Fatalf("sem convite: %d", c)
	}
	if c := do("/api/auth/register", map[string]string{"username": "eve", "password": "12345678", "invite_code": "xxx"}); c != 403 {
		t.Fatalf("convite falso: %d", c)
	}
	if c := do("/api/auth/register", map[string]string{"username": "ana", "password": "12345678", "invite_code": "boot"}); c != 201 {
		t.Fatalf("bootstrap: %d", c)
	}
	if c := do("/api/auth/register", map[string]string{"username": "eve", "password": "12345678", "invite_code": "boot"}); c != 403 {
		t.Fatalf("bootstrap reutilizado: %d", c)
	}
	for i := 0; i < 5; i++ {
		if c := do("/api/auth/login", map[string]string{"username": "ana", "password": "errada00"}); c != 401 {
			t.Fatalf("tentativa %d: %d", i, c)
		}
	}
	if c := do("/api/auth/login", map[string]string{"username": "ana", "password": "12345678"}); c != 429 {
		t.Fatalf("esperava bloqueio, veio %d", c)
	}
}

func TestMagicLink(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	sf, err := sfu.New(sfu.Config{UDPPort: 17884})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOOTSTRAP_INVITE", "boot")
	ts := httptest.NewServer(New(st, NewHub(st, sf, []string{"*"}), ""))
	defer ts.Close()
	call := func(path, tok string, body any, out any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", ts.URL+path, bytes.NewReader(b))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if out != nil {
			json.NewDecoder(r.Body).Decode(out)
		}
		return r.StatusCode
	}
	type auth struct{ Token string }
	var admin, ana auth
	call("/api/auth/register", "", map[string]string{"username": "neri", "password": "12345678", "invite_code": "boot"}, &admin)
	var g struct{ ID int64 }
	call("/api/groups", admin.Token, map[string]string{"name": "G"}, &g)
	gid := strconv.FormatInt(g.ID, 10)
	var inv struct{ Token string }
	if c := call("/api/groups/"+gid+"/invites", admin.Token, map[string]string{}, &inv); c != 201 {
		t.Fatalf("criar convite: %d", c)
	}
	link := "https://x/?convite=" + inv.Token
	if c := call("/api/auth/register", "", map[string]string{"username": "ana", "password": "12345678", "invite_code": link}, &ana); c != 201 {
		t.Fatalf("cadastro com link: %d", c)
	}
	if c := call("/api/auth/register", "", map[string]string{"username": "bia", "password": "12345678", "invite_code": inv.Token}, nil); c != 403 {
		t.Fatalf("link reutilizado: %d", c)
	}
	if c := call("/api/groups/"+gid+"/invites", ana.Token, map[string]string{}, nil); c != 403 {
		t.Fatalf("membro comum convidando: %d", c)
	}
}

func TestAdminRole(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	sf, err := sfu.New(sfu.Config{UDPPort: 17886})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOOTSTRAP_INVITE", "boot")
	ts := httptest.NewServer(New(st, NewHub(st, sf, []string{"*"}), ""))
	defer ts.Close()
	call := func(path, tok string, body any, out any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", ts.URL+path, bytes.NewReader(b))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if out != nil {
			json.NewDecoder(r.Body).Decode(out)
		}
		return r.StatusCode
	}
	type auth struct {
		Token string
		User  struct{ ID int64 }
	}
	var dono, ana auth
	call("/api/auth/register", "", map[string]string{"username": "dono", "password": "12345678", "invite_code": "boot"}, &dono)
	var g struct{ ID int64 }
	call("/api/groups", dono.Token, map[string]string{"name": "G"}, &g)
	gid := strconv.FormatInt(g.ID, 10)
	var inv struct{ Token string }
	call("/api/groups/"+gid+"/invites", dono.Token, map[string]string{}, &inv)
	call("/api/auth/register", "", map[string]string{"username": "ana", "password": "12345678", "invite_code": inv.Token}, &ana)
	if c := call("/api/groups/"+gid+"/invites", ana.Token, map[string]string{}, nil); c != 403 {
		t.Fatalf("membro comum convidando: %d", c)
	}
	if c := call("/api/groups/"+gid+"/admins", ana.Token, map[string]any{"user_id": ana.User.ID, "admin": true}, nil); c != 403 {
		t.Fatalf("auto-promoção: %d", c)
	}
	if c := call("/api/groups/"+gid+"/admins", dono.Token, map[string]any{"user_id": ana.User.ID, "admin": true}, nil); c != 204 {
		t.Fatalf("promover: %d", c)
	}
	if c := call("/api/groups/"+gid+"/invites", ana.Token, map[string]string{}, nil); c != 201 {
		t.Fatalf("admin convidando: %d", c)
	}
	if c := call("/api/groups/"+gid+"/channels", ana.Token, map[string]string{"name": "novo", "kind": "text"}, nil); c != 201 {
		t.Fatalf("admin criando canal: %d", c)
	}
	call("/api/groups/"+gid+"/admins", dono.Token, map[string]any{"user_id": ana.User.ID, "admin": false}, nil)
	if c := call("/api/groups/"+gid+"/invites", ana.Token, map[string]string{}, nil); c != 403 {
		t.Fatalf("admin rebaixado ainda convida: %d", c)
	}
}
