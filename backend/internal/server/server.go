// Package server exposes the REST API and the realtime gateway.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"discordia/internal/store"
)

type Server struct {
	store     *store.Store
	hub       *Hub
	mux       *http.ServeMux
	loginLim  *limiter
	ipLim     *limiter
	signupLim *limiter
	bootstrap string
}

// New wires the routes. staticDir, if set, serves the built frontend (SPA).
func New(st *store.Store, hub *Hub, staticDir string) *Server {
	s := &Server{store: st, hub: hub, mux: http.NewServeMux(),
		loginLim: newLimiter(5, 15*time.Minute), ipLim: newLimiter(20, 15*time.Minute), signupLim: newLimiter(10, time.Hour),
		bootstrap: os.Getenv("BOOTSTRAP_INVITE")}
	m := s.mux

	m.HandleFunc("POST /api/auth/register", s.register)
	m.HandleFunc("POST /api/auth/login", s.login)
	m.HandleFunc("POST /api/auth/logout", s.auth(s.logout))
	m.HandleFunc("GET /api/me", s.auth(s.me))
	m.HandleFunc("POST /api/me/password", s.auth(s.changePassword))
	go func() {
		for range time.Tick(time.Hour) {
			_ = st.PurgeSessions()
		}
	}()

	m.HandleFunc("POST /api/groups", s.auth(s.createGroup))
	m.HandleFunc("POST /api/groups/join", s.auth(s.joinGroup))
	m.HandleFunc("POST /api/groups/{id}/invites", s.auth(s.createInvite))
	m.HandleFunc("GET /api/invites/{token}", s.inviteInfo)
	m.HandleFunc("POST /api/groups/{id}/admins", s.auth(s.setAdmin))
	m.HandleFunc("GET /api/groups/{id}", s.auth(s.getGroup))
	m.HandleFunc("DELETE /api/groups/{id}/members/me", s.auth(s.leaveGroup))
	m.HandleFunc("POST /api/groups/{id}/channels", s.auth(s.createChannel))

	m.HandleFunc("DELETE /api/channels/{id}", s.auth(s.deleteChannel))
	m.HandleFunc("GET /api/channels/{id}/messages", s.auth(s.listMessages))
	m.HandleFunc("POST /api/channels/{id}/messages", s.auth(s.postMessage))

	m.HandleFunc("GET /ws", s.gateway)

	if staticDir != "" {
		m.Handle("/", spa(staticDir))
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// --- helpers ---

type authed func(w http.ResponseWriter, r *http.Request, u store.User)

func bearer(r *http.Request) string {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return t
	}
	return r.URL.Query().Get("token") // websocket can't set headers
}

func (s *Server) auth(next authed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.store.UserBySession(bearer(r))
		if err != nil {
			fail(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		next(w, r, u)
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "json inválido")
		return false
	}
	return true
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func cleanName(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	return s, n > 0 && n <= max
}

// --- auth ---

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_.]{2,32}$`)

type credentials struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	InviteCode string `json:"invite_code"`
}

func inviteCode(raw string) string {
	code := strings.TrimSpace(raw)
	if i := strings.LastIndex(code, "convite="); i >= 0 {
		code = code[i+len("convite="):]
	}
	if i := strings.LastIndex(code, "/"); i >= 0 {
		code = code[i+1:]
	}
	return code
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	ip := "ip:" + clientIP(r)
	if s.signupLim.blocked(ip) {
		fail(w, http.StatusTooManyRequests, "muitas tentativas, tente mais tarde")
		return
	}
	var c credentials
	if !decode(w, r, &c) {
		return
	}
	// Cadastro só com link mágico gerado pelo dono de um grupo.
	// Exceção: o primeiro usuário do servidor entra com BOOTSTRAP_INVITE.
	code := inviteCode(c.InviteCode)
	bootstrap := false
	if code == "" {
		s.signupLim.fail(ip)
		fail(w, http.StatusForbidden, "cadastro só com convite")
		return
	}
	if s.bootstrap != "" && subtle.ConstantTimeCompare([]byte(code), []byte(s.bootstrap)) == 1 {
		if n, err := s.store.UserCount(); err != nil || n > 0 {
			s.signupLim.fail(ip)
			fail(w, http.StatusForbidden, "convite inválido ou já usado")
			return
		}
		bootstrap = true
	} else if _, err := s.store.InviteGroup(code); err != nil {
		s.signupLim.fail(ip)
		fail(w, http.StatusForbidden, "convite inválido ou já usado")
		return
	}
	if !usernameRe.MatchString(c.Username) {
		fail(w, http.StatusBadRequest, "nome de usuário: 2–32 caracteres, letras, números, _ ou .")
		return
	}
	if len(c.Password) < 8 || len(c.Password) > 72 {
		fail(w, http.StatusBadRequest, "a senha precisa ter entre 8 e 72 caracteres")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), 12)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	var u store.User
	var groupID int64
	if bootstrap {
		u, err = s.store.CreateUser(c.Username, string(hash))
	} else {
		u, groupID, err = s.store.RegisterWithInvite(code, c.Username, string(hash))
	}
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "esse nome de usuário já existe")
		return
	} else if errors.Is(err, store.ErrInviteInvalid) {
		s.signupLim.fail(ip)
		fail(w, http.StatusForbidden, "convite inválido ou já usado")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	if groupID != 0 {
		s.hub.SendToGroup(groupID, "member.join", map[string]any{"group_id": groupID, "user": u, "online": true})
	}
	s.issueSession(w, u, http.StatusCreated)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !decode(w, r, &c) {
		return
	}
	ipKey, userKey := "ip:"+clientIP(r), "user:"+strings.ToLower(c.Username)
	// Por usuário: 5 erros. Por IP: 20, porque várias pessoas da mesma casa saem pelo mesmo IP.
	if s.loginLim.blocked(userKey) || s.ipLim.blocked(ipKey) {
		fail(w, http.StatusTooManyRequests, "muitas tentativas, espere 15 minutos")
		return
	}
	u, hash, err := s.store.UserByUsername(c.Username)
	if err != nil {
		hash = dummyHash // mesmo tempo de resposta para usuário inexistente
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) != nil || err != nil {
		s.loginLim.fail(userKey)
		s.ipLim.fail(ipKey)
		fail(w, http.StatusUnauthorized, "usuário ou senha incorretos")
		return
	}
	s.loginLim.reset(userKey)
	s.issueSession(w, u, http.StatusOK)
}

func (s *Server) issueSession(w http.ResponseWriter, u store.User, status int) {
	token, err := s.store.CreateSession(u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	reply(w, status, map[string]any{"token": token, "user": u})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ store.User) {
	_ = s.store.DeleteSession(bearer(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request, u store.User) {
	groups, err := s.store.GroupsForUser(u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	reply(w, http.StatusOK, map[string]any{"user": u, "groups": groups})
}

// --- groups ---

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	name, ok := cleanName(body.Name, 64)
	if !ok {
		fail(w, http.StatusBadRequest, "nome do grupo inválido")
		return
	}
	g, err := s.store.CreateGroup(name, u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	reply(w, http.StatusCreated, g)
}

func (s *Server) joinGroup(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		InviteCode string `json:"invite_code"`
	}
	if !decode(w, r, &body) {
		return
	}
	ip := "ip:" + clientIP(r)
	if s.signupLim.blocked(ip) {
		fail(w, http.StatusTooManyRequests, "muitas tentativas, tente mais tarde")
		return
	}
	g, err := s.store.JoinWithInvite(inviteCode(body.InviteCode), u.ID)
	if err != nil {
		s.signupLim.fail(ip)
		fail(w, http.StatusNotFound, "convite inválido ou já usado")
		return
	}
	s.hub.SendToGroup(g.ID, "member.join", map[string]any{"group_id": g.ID, "user": u, "online": true})
	reply(w, http.StatusOK, g)
}

func (s *Server) memberGroup(w http.ResponseWriter, id int64, u store.User) (store.Group, bool) {
	g, err := s.store.Group(id)
	if err != nil || !s.store.IsMember(g.ID, u.ID) {
		fail(w, http.StatusNotFound, "grupo não encontrado")
		return g, false
	}
	return g, true
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request, u store.User) {
	g, ok := s.memberGroup(w, pathID(r), u)
	if !ok {
		return
	}
	channels, err1 := s.store.Channels(g.ID)
	members, err2 := s.store.Members(g.ID)
	if err1 != nil || err2 != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	type member struct {
		store.User
		Online bool `json:"online"`
	}
	ms := make([]member, len(members))
	for i, m := range members {
		ms[i] = member{m, s.hub.isOnline(m.ID)}
	}
	reply(w, http.StatusOK, map[string]any{"group": g, "channels": channels, "members": ms})
}

func (s *Server) leaveGroup(w http.ResponseWriter, r *http.Request, u store.User) {
	g, ok := s.memberGroup(w, pathID(r), u)
	if !ok {
		return
	}
	if g.OwnerID == u.ID {
		fail(w, http.StatusBadRequest, "o dono não pode sair do próprio grupo")
		return
	}
	if err := s.store.RemoveMember(g.ID, u.ID); err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	s.hub.SendToGroup(g.ID, "member.leave", map[string]any{"group_id": g.ID, "user_id": u.ID})
	w.WriteHeader(http.StatusNoContent)
}

// --- channels ---

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, u store.User) {
	g, ok := s.memberGroup(w, pathID(r), u)
	if !ok {
		return
	}
	if !s.store.CanManage(g, u.ID) {
		fail(w, http.StatusForbidden, "apenas o dono ou admins podem criar canais")
		return
	}
	var body struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if !decode(w, r, &body) {
		return
	}
	name, ok := cleanName(body.Name, 48)
	if !ok || (body.Kind != "text" && body.Kind != "voice") {
		fail(w, http.StatusBadRequest, "canal inválido")
		return
	}
	if body.Kind == "text" {
		name = strings.ToLower(strings.Join(strings.Fields(name), "-"))
	}
	ch, err := s.store.CreateChannel(g.ID, name, body.Kind)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	s.hub.SendToGroup(g.ID, "channel.create", ch)
	reply(w, http.StatusCreated, ch)
}

// memberChannel loads a channel the user can see.
func (s *Server) memberChannel(w http.ResponseWriter, r *http.Request, u store.User) (store.Channel, bool) {
	ch, err := s.store.Channel(pathID(r))
	if err != nil || !s.store.IsMember(ch.GroupID, u.ID) {
		fail(w, http.StatusNotFound, "canal não encontrado")
		return ch, false
	}
	return ch, true
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request, u store.User) {
	ch, ok := s.memberChannel(w, r, u)
	if !ok {
		return
	}
	g, err := s.store.Group(ch.GroupID)
	if err != nil || !s.store.CanManage(g, u.ID) {
		fail(w, http.StatusForbidden, "apenas o dono ou admins podem apagar canais")
		return
	}
	if err := s.store.DeleteChannel(ch.ID); err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	s.hub.SendToGroup(g.ID, "channel.delete", map[string]any{"id": ch.ID, "group_id": g.ID})
	w.WriteHeader(http.StatusNoContent)
}

// --- messages ---

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request, u store.User) {
	ch, ok := s.memberChannel(w, r, u)
	if !ok {
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	msgs, err := s.store.Messages(ch.ID, before, 50)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	reply(w, http.StatusOK, msgs)
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request, u store.User) {
	ch, ok := s.memberChannel(w, r, u)
	if !ok {
		return
	}
	if ch.Kind != "text" {
		fail(w, http.StatusBadRequest, "canal de voz não aceita mensagens")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if !decode(w, r, &body) {
		return
	}
	content, ok := cleanName(body.Content, 2000)
	if !ok {
		fail(w, http.StatusBadRequest, "mensagem vazia ou longa demais")
		return
	}
	msg, err := s.store.CreateMessage(ch.ID, u, content)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	s.hub.SendToGroup(ch.GroupID, "message.create", msg)
	reply(w, http.StatusCreated, msg)
}

// --- gateway & static ---

func (s *Server) gateway(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.UserBySession(bearer(r))
	if err != nil {
		fail(w, http.StatusUnauthorized, "não autenticado")
		return
	}
	s.hub.Serve(w, r, u)
}

func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(filepath.Join(dir, filepath.Clean(r.URL.Path))); err != nil {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}

var dummyHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("dummy-password-x"), 12)
	return string(h)
}()

// createInvite: só o dono do grupo gera link mágico (uso único, 7 dias).
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, u store.User) {
	g, ok := s.memberGroup(w, pathID(r), u)
	if !ok {
		return
	}
	if !s.store.CanManage(g, u.ID) {
		fail(w, http.StatusForbidden, "só o dono ou admins do grupo podem convidar")
		return
	}
	token, exp, err := s.store.CreateInvite(g.ID, u.ID, 7*24*time.Hour)
	if err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	reply(w, http.StatusCreated, map[string]any{"token": token, "expires_at": exp})
}

// inviteInfo mostra o nome do grupo na tela de cadastro.
func (s *Server) inviteInfo(w http.ResponseWriter, r *http.Request) {
	ip := "ip:" + clientIP(r)
	if s.signupLim.blocked(ip) {
		fail(w, http.StatusTooManyRequests, "muitas tentativas, tente mais tarde")
		return
	}
	g, err := s.store.InviteGroup(r.PathValue("token"))
	if err != nil {
		s.signupLim.fail(ip)
		fail(w, http.StatusNotFound, "convite inválido ou já usado")
		return
	}
	reply(w, http.StatusOK, map[string]any{"group": g.Name})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decode(w, r, &body) {
		return
	}
	key := "user:" + strings.ToLower(u.Username)
	if s.loginLim.blocked(key) {
		fail(w, http.StatusTooManyRequests, "muitas tentativas, espere 15 minutos")
		return
	}
	hash, err := s.store.PasswordHash(u.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.Current)) != nil {
		s.loginLim.fail(key)
		fail(w, http.StatusForbidden, "senha atual incorreta")
		return
	}
	if len(body.New) < 8 || len(body.New) > 72 {
		fail(w, http.StatusBadRequest, "a senha nova precisa ter entre 8 e 72 caracteres")
		return
	}
	if body.New == body.Current {
		fail(w, http.StatusBadRequest, "a senha nova precisa ser diferente da atual")
		return
	}
	nh, err := bcrypt.GenerateFromPassword([]byte(body.New), 12)
	if err != nil || s.store.SetPassword(u.ID, string(nh), bearer(r)) != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setAdmin: só o dono promove ou rebaixa admins.
func (s *Server) setAdmin(w http.ResponseWriter, r *http.Request, u store.User) {
	g, ok := s.memberGroup(w, pathID(r), u)
	if !ok {
		return
	}
	if g.OwnerID != u.ID {
		fail(w, http.StatusForbidden, "só o dono do grupo define admins")
		return
	}
	var body struct {
		UserID int64 `json:"user_id"`
		Admin  bool  `json:"admin"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.UserID == g.OwnerID {
		fail(w, http.StatusBadRequest, "o dono já tem todos os poderes")
		return
	}
	if done, err := s.store.SetAdmin(g.ID, body.UserID, body.Admin); err != nil {
		fail(w, http.StatusInternalServerError, "erro interno")
		return
	} else if !done {
		fail(w, http.StatusNotFound, "essa pessoa não está no grupo")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
