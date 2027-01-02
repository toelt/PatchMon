package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestRouterRebootsHostThroughTheAgentConnection(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	hostID := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, package_manager, agent_version)
		VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1, 'apt', '2.4.0')`, hostID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", hostID) })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, _ := NewRouter(ctx, cfg, d, rdb, agentregistry.New(), nil, nil, nil, nil, nil, nil, log, nil)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	login := func(role string) string {
		t.Helper()
		const password = "Router-Test-Pass-9!"
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		hashStr := string(hash)
		user := &models.User{ID: uuid.NewString(), Username: "reboot" + uuid.NewString()[:8], Email: uuid.NewString() + "@example.com", Role: role, IsActive: true, PasswordHash: &hashStr}
		if err := store.NewUsersStore(d).Create(ctx, user); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID) })
		res, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"`+user.Username+`","password":"`+password+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.Token == "" {
			t.Fatalf("login as %s: status %d, err %v", role, res.StatusCode, err)
		}
		return body.Token
	}
	reboot := func(token string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/patching/hosts/"+hostID+"/reboot", nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	agent, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/agents/ws", http.Header{"X-API-ID": {hostID}, "X-API-KEY": {hostID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	requests := make(chan struct{}, 4)
	go func() {
		for {
			var msg map[string]any
			if err := agent.ReadJSON(&msg); err != nil {
				return
			}
			if msg["type"] == "reboot_host" {
				requests <- struct{}{}
				_ = agent.WriteJSON(map[string]any{"type": "reboot_result", "request_id": msg["request_id"], "status": "started"})
			}
		}
	}()

	if code, body := reboot(""); code != http.StatusUnauthorized {
		t.Fatalf("without a login: %d %s, want 401", code, body)
	}
	if code, body := reboot(login("readonly")); code != http.StatusForbidden {
		t.Fatalf("as readonly: %d %s, want 403", code, body)
	}
	if len(requests) != 0 {
		t.Fatal("the agent was asked to reboot without permission")
	}
	if code, body := reboot(login("superadmin")); code != http.StatusOK || !strings.Contains(body, `"status":"started"`) {
		t.Fatalf("as superadmin: %d %s, want 200 started", code, body)
	}
	if len(requests) != 1 {
		t.Fatalf("reboot requests sent to the agent = %d, want 1", len(requests))
	}
}
