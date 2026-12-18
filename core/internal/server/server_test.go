package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestNewID(t *testing.T) {
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 36 || strings.Count(id, "-") != 4 {
		t.Fatalf("newID() = %q, want UUID format", id)
	}
}

func TestSplitQueryList(t *testing.T) {
	got := splitQueryList("marble, granite,,quartzite ")
	want := []string{"marble", "granite", "quartzite"}
	if len(got) != len(want) {
		t.Fatalf("splitQueryList() = %#v, want %#v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("splitQueryList() = %#v, want %#v", got, want)
		}
	}
}

func TestIssueToken(t *testing.T) {
	api := &API{cfg: Config{JWTSecret: []byte("0123456789abcdef0123456789abcdef"), TokenTTL: time.Hour}}
	encoded, err := api.issueToken(user{ID: "user-123", Role: "user"})
	if err != nil {
		t.Fatal(err)
	}
	claims := &tokenClaims{}
	token, err := jwt.ParseWithClaims(encoded, claims, func(token *jwt.Token) (any, error) {
		return api.cfg.JWTSecret, nil
	}, jwt.WithIssuer("stone-market"), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		t.Fatalf("issued token did not verify: %v", err)
	}
	if claims.Subject != "user-123" || claims.Role != "user" {
		t.Fatalf("claims = %#v, want expected subject and role", claims)
	}
}

func TestCORSPreflight(t *testing.T) {
	api := New(Config{
		UploadDir:      t.TempDir(),
		AllowedOrigins: []string{"http://localhost:5173"},
	}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodOptions, "/api/v1/listings", nil)
	request.Header.Set("Origin", "http://localhost:5173")
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("allow origin = %q", got)
	}
}
